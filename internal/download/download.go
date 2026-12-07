// Package download 做安装包断点续传：按分片校验、分片对齐安装包块、识别包被替换。
//
// 只记偏移的续传不知道已落盘的哪些字节真的校验过，续传后安装包按块校验失败，
// 只能整包重下。这里把「已校验分片」作为唯一可跳过单位，并且分片边界与安装包
// 块边界对齐，保证块不被边界切碎；续传前还要比对长度与整包摘要，防止目标包
// 被替换后用旧数据拼出坏包。
package download

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"

	"godesktop/internal/model"
)

// ErrPackageReplaced 表示续传目标与发起下载时的安装包不是同一个。
var ErrPackageReplaced = errors.New("安装包已被替换")

const (
	// DefaultBlock 是安装包内部块大小，安装器按块校验。
	DefaultBlock = 4096
	// DefaultChunk 是默认续传分片，256KiB 是默认块 4KiB 的整数倍。
	DefaultChunk = 256 << 10
)

// Chunk 是分片在包内的位置，End 不含。
type Chunk struct {
	Index      int
	Start, End int64
}

// Progress 是一次校验快照。VerifiedBytes 才是续传能跳过的字节；
// 已校验分片覆盖的字节若被块边界切碎，多出来的部分记在 BoundaryLostBytes。
type Progress struct {
	TotalBytes         int64
	Chunks             int
	VerifiedChunks     int
	VerifiedBytes      int64
	VerifiedChunkBytes int64
	BoundaryLostBytes  int64
	RedownloadBytes    int64
	RedownloadChunks   int
	Aligned            bool
	Blocks             int
	VerifiedBlocks     int
}

// Ratio 返回已校验字节占总字节的比例，也就是续传可跳过的比例。
func (p Progress) Ratio() float64 {
	if p.TotalBytes <= 0 {
		return 0
	}
	return float64(p.VerifiedBytes) / float64(p.TotalBytes)
}

// RedownloadRatio 返回必须重下的字节占比。
func (p Progress) RedownloadRatio() float64 {
	if p.TotalBytes <= 0 {
		return 1
	}
	return float64(p.RedownloadBytes) / float64(p.TotalBytes)
}

// Plan 是一版续传协议的工作量。
type Plan struct {
	RedownloadBytes  int64
	RedownloadChunks int
	// ChunkVerifyCalls 是逐分片到达时校验的次数。
	ChunkVerifyCalls int
	// WholeVerifyPasses 是整包摘要校验次数：分片协议拼装后校验一次；
	// 只记偏移的协议在续传拼出坏包后读完整包判失败，整包重下后再校验一次。
	WholeVerifyPasses int
}

// Comparison 把只记偏移与记分片两版并排比。
type Comparison struct {
	Chunked    Plan
	OffsetOnly Plan
	// SavedBytes 是只记偏移版本多下的字节，SavedRatio 是它占整包的比例。
	SavedBytes       int64
	SavedRatio       float64
	WholeVerifySaved int
	ChunkSize        int
	BlockSize        int
	Aligned          bool
	TotalBytes       int64
	Chunks           int
	VerifiedBytes    int64
}

// Session 是一次安装包下载，持有分片网格与已校验分片。
type Session struct {
	version  string
	size     int64
	sha      string
	chunk    int
	block    int
	verified []bool
	offline  Progress
}

// NewSession 建会话。size 是安装包总字节，sha 是整包摘要，chunk 是分片大小。
func NewSession(version string, size int64, sha string, chunk int) (*Session, error) {
	if version == "" {
		return nil, fmt.Errorf("%w: 版本为空", model.ErrBadOption)
	}
	if size <= 0 {
		return nil, fmt.Errorf("%w: 包大小非法", model.ErrBadOption)
	}
	if chunk <= 0 {
		return nil, fmt.Errorf("%w: 分片大小非法", model.ErrBadOption)
	}
	s := &Session{version: version, size: size, sha: sha, chunk: chunk, block: DefaultBlock}
	s.verified = make([]bool, s.ChunkCount())
	return s, nil
}

// Version 返回包版本。
func (s *Session) Version() string { return s.version }

// Size 返回包总字节。
func (s *Session) Size() int64 { return s.size }

// ChunkSize 返回分片大小。
func (s *Session) ChunkSize() int { return s.chunk }

// BlockSize 返回安装包块大小。
func (s *Session) BlockSize() int { return s.block }

// Aligned 报告分片大小是否整除安装包块大小。
func (s *Session) Aligned() bool { return s.chunk%s.block == 0 }

// ChunkCount 返回分片总数，最后一片可以短于 chunk。
func (s *Session) ChunkCount() int {
	return int((s.size + int64(s.chunk) - 1) / int64(s.chunk))
}

// Chunks 返回按索引升序的分片网格。
func (s *Session) Chunks() []Chunk {
	n := s.ChunkCount()
	out := make([]Chunk, 0, n)
	for i := 0; i < n; i++ {
		out = append(out, s.chunkAt(i))
	}
	return out
}

func (s *Session) chunkAt(i int) Chunk {
	start := int64(i) * int64(s.chunk)
	end := start + int64(s.chunk)
	if end > s.size {
		end = s.size
	}
	return Chunk{Index: i, Start: start, End: end}
}

// MarkVerified 记录一个已通过校验的分片。分片必须与网格完全一致。
func (s *Session) MarkVerified(c Chunk) error {
	if c.Index < 0 || c.Index >= s.ChunkCount() {
		return fmt.Errorf("%w: 分片下标 %d 越界", model.ErrBadOption, c.Index)
	}
	want := s.chunkAt(c.Index)
	if c.Start != want.Start || c.End != want.End {
		return fmt.Errorf("%w: 分片 %d 应为 [%d,%d)，收到 [%d,%d)",
			model.ErrBadOption, c.Index, want.Start, want.End, c.Start, c.End)
	}
	s.verified[c.Index] = true
	return nil
}

// VerifiedChunk 报告某个分片是否已校验。
func (s *Session) VerifiedChunk(index int) bool {
	if index < 0 || index >= len(s.verified) {
		return false
	}
	return s.verified[index]
}

// Offline 记录断网点并返回当时的进度，之后只有这里的结果可信。
func (s *Session) Offline() Progress {
	s.offline = s.Progress()
	return s.offline
}

// OfflineProgress 返回断网点快照，未断网时为零值。
func (s *Session) OfflineProgress() Progress { return s.offline }

// SetChunkSize 重划分片网格。只有被新分片完整覆盖的旧校验数据才保留：
// 换粗网格会丢掉跨边界的一半，换细网格则全部保留。
func (s *Session) SetChunkSize(chunk int) error {
	if chunk <= 0 {
		return fmt.Errorf("%w: 分片大小非法", model.ErrBadOption)
	}
	ranges := s.verifiedRanges()
	s.chunk = chunk
	s.verified = make([]bool, s.ChunkCount())
	j := 0
	for i := range s.verified {
		c := s.chunkAt(i)
		s.verified[i] = coveredFrom(&j, c.Start, c.End, ranges)
	}
	return nil
}

type interval struct{ start, end int64 }

func (s *Session) verifiedRanges() []interval {
	out := make([]interval, 0, len(s.verified))
	for i, c := range s.Chunks() {
		if s.verified[i] {
			out = append(out, interval{c.Start, c.End})
		}
	}
	return out
}

// coveredFrom 判断 [start,end) 是否被已校验区间完整覆盖。idx 只会前进，
// 供按块顺序扫描时复用。
func coveredFrom(idx *int, start, end int64, ranges []interval) bool {
	for *idx < len(ranges) && ranges[*idx].end <= start {
		*idx++
	}
	pos := start
	for i := *idx; i < len(ranges); i++ {
		r := ranges[i]
		if r.start > pos {
			return false
		}
		if r.end > pos {
			pos = r.end
		}
		if pos >= end {
			return true
		}
	}
	return pos >= end
}

// Progress 按安装包块逐个判断：只有覆盖该块的全部分片都校验过，整块才可跳过；
// 否则块内已下字节一律重下，这就是不对齐时边界处仍要重下的原因。
func (s *Session) Progress() Progress {
	ranges := s.verifiedRanges()
	p := Progress{
		TotalBytes:     s.size,
		Chunks:         len(s.verified),
		Aligned:        s.Aligned(),
		Blocks:         int((s.size + int64(s.block) - 1) / int64(s.block)),
		VerifiedChunks: len(ranges),
	}
	for _, r := range ranges {
		p.VerifiedChunkBytes += r.end - r.start
	}
	j := 0
	for off := int64(0); off < s.size; off += int64(s.block) {
		end := off + int64(s.block)
		if end > s.size {
			end = s.size
		}
		if coveredFrom(&j, off, end, ranges) {
			p.VerifiedBytes += end - off
			p.VerifiedBlocks++
			continue
		}
		p.RedownloadBytes += end - off
	}
	p.BoundaryLostBytes = p.VerifiedChunkBytes - p.VerifiedBytes
	p.RedownloadChunks = p.Chunks - p.VerifiedChunks
	return p
}

// RedownloadChunks 返回续传必须重下的分片，已校验的不在其中。
func (s *Session) RedownloadChunks() []Chunk {
	out := make([]Chunk, 0, s.ChunkCount())
	for i := 0; i < s.ChunkCount(); i++ {
		if !s.verified[i] {
			out = append(out, s.chunkAt(i))
		}
	}
	return out
}

// ChunkedPlan 是记分片协议的续传工作量：已校验分片跳过，其余重下并逐片校验，
// 拼装完成后整包摘要校验一次。
func (s *Session) ChunkedPlan() Plan {
	p := s.Progress()
	return Plan{
		RedownloadBytes:   p.RedownloadBytes,
		RedownloadChunks:  p.RedownloadChunks,
		ChunkVerifyCalls:  p.RedownloadChunks,
		WholeVerifyPasses: 1,
	}
}

// OffsetOnlyPlan 是只记偏移协议的续传工作量：续传拼出的包在分片校验时失败，
// 安装包只能整包重下；失败那次与重下后各读一遍整包摘要。
func (s *Session) OffsetOnlyPlan() Plan {
	return Plan{
		RedownloadBytes:   s.size,
		RedownloadChunks:  s.ChunkCount(),
		ChunkVerifyCalls:  0,
		WholeVerifyPasses: 2,
	}
}

// Compare 把两版并排比，给出多下的字节与比例，以及校验次数差额。
func (s *Session) Compare() Comparison {
	p := s.Progress()
	chunked := s.ChunkedPlan()
	offset := s.OffsetOnlyPlan()
	return Comparison{
		Chunked:          chunked,
		OffsetOnly:       offset,
		SavedBytes:       offset.RedownloadBytes - chunked.RedownloadBytes,
		SavedRatio:       float64(offset.RedownloadBytes-chunked.RedownloadBytes) / float64(s.size),
		WholeVerifySaved: (offset.WholeVerifyPasses - chunked.WholeVerifyPasses) * s.wholeHashCalls(),
		ChunkSize:        s.chunk,
		BlockSize:        s.block,
		Aligned:          s.Aligned(),
		TotalBytes:       s.size,
		Chunks:           p.Chunks,
		VerifiedBytes:    p.VerifiedBytes,
	}
}

// wholeHashCalls 是整包摘要需要多少次哈希读调用（4MiB 一读）。
func (s *Session) wholeHashCalls() int {
	const read = 4 << 20
	if s.size <= 0 {
		return 0
	}
	return int((s.size + read - 1) / read)
}

// CheckIdentity 在续传前核对包长度与摘要，不一致说明包被替换，不能续。
func (s *Session) CheckIdentity(size int64, sha string) error {
	if s.size != size || s.sha != sha {
		return fmt.Errorf("%w: 期望 %d 字节/%s，实际 %d 字节/%s",
			ErrPackageReplaced, s.size, s.sha, size, sha)
	}
	return nil
}

// VerifyWhole 读完整包做一次摘要校验，返回字节数与摘要，供调用方比对 s.sha。
func (s *Session) VerifyWhole(r io.Reader) (int64, string, error) {
	h := sha256.New()
	n, err := io.Copy(h, r)
	if err != nil {
		return n, "", err
	}
	return n, fmt.Sprintf("%x", h.Sum(nil)), nil
}

// DigestMatches 判断整包读出的长度与摘要是否与发起下载时一致。
func (s *Session) DigestMatches(size int64, sha string) bool {
	return s.size == size && s.sha == sha
}
