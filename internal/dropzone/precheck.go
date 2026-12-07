// 投放预检：大小与文件头必须在读取全量之前判定。
//
// 判定顺序（每一步都只读极少量字节，绝不把整文件读入内存）：
//  1. stat 大小闸门：只取元数据，内容读取 0 字节；
//  2. 信任扩展名命中则跳过文件头读取；
//  3. 文件头窗口 [0, DefaultHeadBytes) 判容器魔数；
//  4. MPEG-TS 仅单字节弱签名，按需在 [tsSyncOffset, tsSyncOffset+1) 补读二次同步字节；
//  5. 全程受一帧预算约束，超时返回 StatusDeferred，界面先切进度态。
package dropzone

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"godesktop/internal/model"
)

// DefaultFrameBudget 是一帧预算：60Hz 帧长约 16.7ms，取 16ms 留调度余量；
// 120Hz 屏可收紧到 8ms。
const DefaultFrameBudget = 16 * time.Millisecond

// DefaultHeadBytes 是文件头探测窗口 [0,32)，覆盖所有已登记容器魔数，
// 其中最远的锚点是 RIFF 族在偏移 8 处的 4 字节标记。
const DefaultHeadBytes = 32

// DefaultMaxSize 是投放大小上限：2 GiB。
const DefaultMaxSize int64 = 2 << 30

// tsSyncOffset 是 MPEG-TS 第二个同步字节的位置；仅首字节命中 0x47 时按需补读。
const tsSyncOffset = 188

// streamChunk 是流式预检每次读取的块大小。
const streamChunk = 4 << 10

// Status 是单文件预检状态。
type Status int

const (
	// StatusReject 表示大小或文件头不通过，直接拒绝。
	StatusReject Status = iota
	// StatusAccept 表示预检通过。
	StatusAccept
	// StatusDeferred 表示超出一帧预算，界面应先切到进度态，由后台回收结论。
	StatusDeferred
)

// Result 是一次预检结果。BytesRead 只统计内容字节，stat 元数据不计。
type Result struct {
	Path        string
	Status      Status
	Reason      string
	Container   string
	Size        int64
	BytesRead   int64
	HeadSkipped bool
	Elapsed     time.Duration
}

// Options 是预检器参数，零值字段回落到 Default* 常量。
type Options struct {
	MaxSize     int64
	HeadBytes   int
	FrameBudget time.Duration
	// TrustedExt 是已信任扩展名（含点，小写），命中后只做 stat 大小闸门，不读文件头。
	TrustedExt []string
}

// PreChecker 是无状态的投放预检器，可并发复用。
type PreChecker struct {
	maxSize     int64
	headBytes   int
	frameBudget time.Duration
	trusted     map[string]bool
}

// NewPreChecker 建预检器，参数非法时包装 model.ErrBadOption。
func NewPreChecker(opts Options) (*PreChecker, error) {
	if opts.MaxSize == 0 {
		opts.MaxSize = DefaultMaxSize
	}
	if opts.HeadBytes == 0 {
		opts.HeadBytes = DefaultHeadBytes
	}
	if opts.FrameBudget == 0 {
		opts.FrameBudget = DefaultFrameBudget
	}
	if opts.MaxSize <= 0 || opts.HeadBytes <= 0 || opts.FrameBudget <= 0 {
		return nil, fmt.Errorf("%w: 预检参数必须为正数", model.ErrBadOption)
	}
	c := &PreChecker{
		maxSize:     opts.MaxSize,
		headBytes:   opts.HeadBytes,
		frameBudget: opts.FrameBudget,
		trusted:     map[string]bool{},
	}
	for _, ext := range opts.TrustedExt {
		c.trusted[normExt(ext)] = true
	}
	return c, nil
}

// FrameBudget 回报当前一帧预算。
func (c *PreChecker) FrameBudget() time.Duration { return c.frameBudget }

// anchor 是容器魔数的一个锚点：offset 处必须出现 pattern。
type anchor struct {
	offset  int
	pattern []byte
}

// signature 描述一种容器；weak 表示单锚点误判率高，需要额外确认。
type signature struct {
	name    string
	weak    bool
	anchors []anchor
}

// 魔数登记：全部锚点都落在 [0,12) 内，故 32 字节窗口一次覆盖。
var videoSignatures = []signature{
	// MP4/MOV/3GP 族：偏移 4 处为 "ftyp"，品牌名在偏移 8。
	{name: "mp4", anchors: []anchor{{4, []byte("ftyp")}}},
	// Matroska / WebM：EBML 头。
	{name: "matroska", anchors: []anchor{{0, []byte{0x1A, 0x45, 0xDF, 0xA3}}}},
	// AVI：RIFF 封装，偏移 8 处为 "AVI "。
	{name: "avi", anchors: []anchor{{0, []byte("RIFF")}, {8, []byte("AVI ")}}},
	// 旧版 QuickTime：顶层 atom 直接是 moov/mdat。
	{name: "quicktime", anchors: []anchor{{4, []byte("moov")}}},
	{name: "quicktime", anchors: []anchor{{4, []byte("mdat")}}},
	// FLV。
	{name: "flv", anchors: []anchor{{0, []byte("FLV")}}},
	// MPEG-PS。
	{name: "mpeg-ps", anchors: []anchor{{0, []byte{0x00, 0x00, 0x01, 0xBA}}}},
	// MPEG-TS：0x47 单字节误判率 1/256，标记为弱签名，要求 188 字节处二次确认。
	{name: "mpeg-ts", weak: true, anchors: []anchor{{0, []byte{0x47}}}},
	// ASF/WMV：OLE 复合文档 GUID，与旧 Office 文档共用，靠扩展名侧策略分流。
	{name: "asf", anchors: []anchor{{0, []byte{
		0xD0, 0xCF, 0x11, 0xE0, 0xA1, 0xB1, 0x1A, 0xE1,
	}}}},
}

// probe 在头部窗口内匹配容器；ts2 为 tsSyncOffset 处读到的确认字节，nil 表示拿不到。
func probe(data []byte, ts2 *byte) (string, bool) {
	for _, sig := range videoSignatures {
		matched := true
		for _, a := range sig.anchors {
			// HeadAllowed 自带长度不足即拒的语义，复用现有实现。
			if len(data) <= a.offset || !HeadAllowed(data[a.offset:], a.pattern) {
				matched = false
				break
			}
		}
		if !matched {
			continue
		}
		if sig.weak {
			if ts2 == nil || *ts2 != 0x47 {
				continue
			}
		}
		return sig.name, true
	}
	return "", false
}

// Check 在一帧预算内给出文件预检结论；超时返回 StatusDeferred，
// 后台读取仍会自行结束（读取量有硬上限，不会长期占用），窗口不假死。
func (c *PreChecker) Check(path string) Result {
	done := make(chan Result, 1)
	go func() { done <- c.checkFile(path) }()
	timer := time.NewTimer(c.frameBudget)
	defer timer.Stop()
	select {
	case res := <-done:
		return res
	case <-timer.C:
		return Result{
			Path:    path,
			Status:  StatusDeferred,
			Reason:  "预检超出一帧预算，先切换到进度态",
			Elapsed: c.frameBudget,
		}
	}
}

// CheckAsync 在后台执行预检并回传结论，CancelFunc 用于放弃等待（不中止已限量的读盘）。
// 进度态界面可借此回收最终结论。
func (c *PreChecker) CheckAsync(path string) (<-chan Result, context.CancelFunc) {
	ctx, cancel := context.WithCancel(context.Background())
	ch := make(chan Result, 1)
	go func() {
		select {
		case ch <- c.checkFile(path):
		case <-ctx.Done():
		}
	}()
	return ch, cancel
}

// checkFile 是阻塞版实现，读取量硬上限为 headBytes+1 字节。
func (c *PreChecker) checkFile(path string) Result {
	start := time.Now()
	res := Result{Path: path}

	fi, err := os.Stat(path)
	if err != nil {
		return c.reject(res, "无法读取文件信息", start)
	}
	if fi.IsDir() {
		return c.reject(res, "投放目标是目录", start)
	}
	res.Size = fi.Size()
	if msg, ok := c.sizeGate(res.Size); !ok {
		res.Reason = msg
		res.Elapsed = time.Since(start)
		return res
	}

	if c.trusted[normExt(filepath.Ext(path))] {
		res.Status = StatusAccept
		res.HeadSkipped = true
		res.Elapsed = time.Since(start)
		return res
	}

	f, err := os.Open(path)
	if err != nil {
		return c.reject(res, "无法打开文件", start)
	}
	defer f.Close()

	head, err := io.ReadAll(io.LimitReader(f, int64(c.headBytes)))
	if err != nil {
		return c.reject(res, "文件头读取失败", start)
	}
	res.BytesRead = int64(len(head))

	// TS 候选且文件足够长时，补读 188 字节处的同步字节，把误判率从 1/256 压到 1/65536。
	var ts2 *byte
	if len(head) > 0 && head[0] == 0x47 && res.Size > tsSyncOffset {
		var b [1]byte
		if _, err := f.ReadAt(b[:], tsSyncOffset); err == nil {
			res.BytesRead++
			ts2 = &b[0]
		}
	}

	name, ok := probe(head, ts2)
	if !ok {
		return c.reject(res, "文件头不是受支持的视频容器", start)
	}
	res.Container = name
	res.Status = StatusAccept
	res.Elapsed = time.Since(start)
	return res
}

// CheckStream 在流式读取中边读边判，适用于拿不到本地路径的上传通道。
//
//   - size>0（大小已知）：先做零字节大小闸门，头部窗口读够即出结论，不等全量；
//   - size<=0（大小未知）：逐 chunk 累计，超限立即中止，到 EOF 才出结论；
//   - 信任扩展名且大小已知时，零内容读取直接放行；
//   - ctx 到期返回 StatusDeferred，阻塞中的 Read 在后台自行结束。
func (c *PreChecker) CheckStream(ctx context.Context, r io.Reader, size int64, ext string) Result {
	start := time.Now()
	res := Result{Size: size}
	knownSize := size > 0

	if knownSize {
		if msg, ok := c.sizeGate(size); !ok {
			res.Reason = msg
			res.Elapsed = time.Since(start)
			return res
		}
	}
	trusted := c.trusted[normExt(ext)]
	if trusted && knownSize {
		res.Status = StatusAccept
		res.HeadSkipped = true
		res.Elapsed = time.Since(start)
		return res
	}

	done := make(chan Result, 1)
	go func() {
		done <- c.streamLoop(r, size, knownSize, trusted, start)
	}()
	select {
	case out := <-done:
		return out
	case <-ctx.Done():
		return Result{
			Size:        size,
			Status:      StatusDeferred,
			Reason:      "流式预检超出一帧预算，先切换到进度态",
			Elapsed:     time.Since(start),
			HeadSkipped: trusted,
		}
	}
}

// streamLoop 是读取主体，分两个阶段：
// 阶段一限量读取头部窗口 [0, headBytes)，TS 候选补读到 [188,189)；
// 已知大小到此即可定论，未知大小才进入阶段二逐块累计做大小闸门。
func (c *PreChecker) streamLoop(r io.Reader, size int64, knownSize, trusted bool, start time.Time) Result {
	res := Result{Size: size, HeadSkipped: trusted}

	// 阶段一：头部窗口 [0, headBytes)，一次限量读取，绝不超窗。
	head := make([]byte, c.headBytes)
	hn, err := io.ReadFull(r, head)
	head = head[:hn]
	total := int64(hn)
	if total > c.maxSize {
		return c.streamReject(res, total,
			fmt.Sprintf("流式读取超出大小上限 %d，已中止", c.maxSize), start)
	}
	streamEnded := err == io.EOF || err == io.ErrUnexpectedEOF
	if err != nil && !streamEnded {
		return c.streamReject(res, total, "流式读取失败: "+err.Error(), start)
	}

	// TS 弱签名：补读到 [188,189) 拿二次确认字节，把误判率从 1/256 压到 1/65536。
	var ts2 byte
	haveTS2 := false
	if len(head) > 0 && head[0] == 0x47 && (!knownSize || size > tsSyncOffset) && total <= tsSyncOffset {
		rest := make([]byte, tsSyncOffset+1-total)
		rn, e := io.ReadFull(r, rest)
		total += int64(rn)
		if total > c.maxSize {
			return c.streamReject(res, total,
				fmt.Sprintf("流式读取超出大小上限 %d，已中止", c.maxSize), start)
		}
		if rn == len(rest) {
			ts2 = rest[len(rest)-1]
			haveTS2 = true
		}
		if e == io.EOF || e == io.ErrUnexpectedEOF {
			streamEnded = true
		} else if e != nil {
			return c.streamReject(res, total, "流式读取失败: "+e.Error(), start)
		}
	}

	// 已知大小：头部窗口读够即定论，窗口之后的内容一个字节都不碰。
	if knownSize {
		return c.headVerdict(res, head, total, ts2, haveTS2, trusted, start)
	}

	// 未知大小：只能逐块累计，直到 EOF 或越过上限。
	tmp := make([]byte, streamChunk)
	for !streamEnded {
		n, e := r.Read(tmp)
		if n > 0 {
			total += int64(n)
			if total > c.maxSize {
				return c.streamReject(res, total,
					fmt.Sprintf("流式读取超出大小上限 %d，已中止", c.maxSize), start)
			}
		}
		if e == io.EOF {
			break
		}
		if e != nil {
			return c.streamReject(res, total, "流式读取失败: "+e.Error(), start)
		}
	}
	return c.headVerdict(res, head, total, ts2, haveTS2, trusted, start)
}

// headVerdict 汇总头部窗口判定结论。
func (c *PreChecker) headVerdict(res Result, head []byte, total int64, ts2 byte, haveTS2, trusted bool, start time.Time) Result {
	res.BytesRead = total
	if total == 0 {
		res.Reason = "空文件"
		res.Elapsed = time.Since(start)
		return res
	}
	if trusted {
		// 大小未知的信任路径：已逐块确认不超限，跳过头部判定。
		res.Status = StatusAccept
		res.Elapsed = time.Since(start)
		return res
	}
	var confirm *byte
	if haveTS2 {
		confirm = &ts2
	}
	name, ok := probe(head, confirm)
	if !ok {
		res.Reason = "文件头不是受支持的视频容器"
		res.Elapsed = time.Since(start)
		return res
	}
	res.Container = name
	res.Status = StatusAccept
	res.Elapsed = time.Since(start)
	return res
}

func (c *PreChecker) streamReject(res Result, read int64, reason string, start time.Time) Result {
	res.BytesRead = read
	res.Reason = reason
	res.Elapsed = time.Since(start)
	return res
}

// sizeGate 是零内容字节的大小闸门，返回拒绝原因。
func (c *PreChecker) sizeGate(size int64) (string, bool) {
	if size == 0 {
		return "空文件", false
	}
	if size > c.maxSize {
		return fmt.Sprintf("文件 %d 字节超出上限 %d", size, c.maxSize), false
	}
	return "", true
}

func (c *PreChecker) reject(res Result, reason string, start time.Time) Result {
	res.Status = StatusReject
	res.Reason = reason
	res.Elapsed = time.Since(start)
	return res
}

func normExt(ext string) string {
	return strings.ToLower(strings.TrimSpace(ext))
}
