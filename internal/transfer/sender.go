package transfer

import (
	"fmt"

	"godesktop/internal/model"
)

// Config 是分片传输的可调参数。
type Config struct {
	// ChunkSize 是分片阈值 C（字节），必须落在 DeriveRange 划出的区间内。
	ChunkSize int
	// MaxRounds 是 NACK 重发收敛的最大轮数。
	MaxRounds int
}

// DefaultConfig 返回带内推荐配置（256 KiB/片）。
func DefaultConfig() Config {
	return Config{ChunkSize: DefaultChunkSize, MaxRounds: 8}
}

// Chunk 是切分后的一片（Data 是原载荷的子切片，不额外拷贝）。
type Chunk struct {
	Index uint32
	Data  []byte
}

// Split 按 chunkSize 把载荷切成有序分片。
func Split(payload []byte, chunkSize int) ([]Chunk, error) {
	if chunkSize <= 0 {
		return nil, fmt.Errorf("%w: ChunkSize 必须为正", model.ErrBadOption)
	}
	if len(payload) == 0 {
		return []Chunk{}, nil
	}
	n := ChunkCount(uint64(len(payload)), uint32(chunkSize))
	chunks := make([]Chunk, 0, n)
	for i := uint32(0); i < n; i++ {
		start := int(uint64(i) * uint64(chunkSize))
		end := start + chunkSize
		if end > len(payload) {
			end = len(payload)
		}
		chunks = append(chunks, Chunk{Index: i, Data: payload[start:end]})
	}
	return chunks, nil
}

// Sender 持有一次传输的全部分片，负责生成首发帧与重发帧。
type Sender struct {
	id          uint64
	payload     []byte
	chunkSize   uint32
	totalBytes  uint64
	totalChunks uint32
	chunks      []Chunk
}

// NewSender 切分 payload 并建立发送状态。
func NewSender(transferID uint64, payload []byte, chunkSize int) (*Sender, error) {
	if chunkSize <= 0 {
		return nil, fmt.Errorf("%w: ChunkSize 必须为正", model.ErrBadOption)
	}
	chunks, err := Split(payload, chunkSize)
	if err != nil {
		return nil, err
	}
	return &Sender{
		id:          transferID,
		payload:     payload,
		chunkSize:   uint32(chunkSize),
		totalBytes:  uint64(len(payload)),
		totalChunks: uint32(len(chunks)),
		chunks:      chunks,
	}, nil
}

// TransferID 返回传输编号。
func (s *Sender) TransferID() uint64 { return s.id }

// TotalChunks 返回总分片数 N=ceil(S/C)。
func (s *Sender) TotalChunks() uint32 { return s.totalChunks }

// ChunkSize 返回本片大小（写进每帧头部的值）。
func (s *Sender) ChunkSize() uint32 { return s.chunkSize }

// Frame 生成第 index 片的数据帧；retransmit 为真时置重发标记。
func (s *Sender) Frame(index uint32, retransmit bool) ([]byte, error) {
	if index >= s.totalChunks {
		return nil, fmt.Errorf("%w: index=%d total=%d", ErrIndexRange, index, s.totalChunks)
	}
	var flags byte
	if retransmit {
		flags |= FlagRetransmit
	}
	return Encode(&Frame{
		Type:        FrameData,
		Flags:       flags,
		TransferID:  s.id,
		TotalBytes:  s.totalBytes,
		ChunkSize:   s.chunkSize,
		Index:       index,
		TotalChunks: s.totalChunks,
		Payload:     s.chunks[index].Data,
	})
}

// AllFrames 生成首轮全部数据帧（按片号顺序）。
func (s *Sender) AllFrames() ([][]byte, error) {
	out := make([][]byte, 0, s.totalChunks)
	for i := uint32(0); i < s.totalChunks; i++ {
		f, err := s.Frame(i, false)
		if err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, nil
}

// RetransmitFrames 按 NACK 给出的片号生成重发帧；越界片号报错。
func (s *Sender) RetransmitFrames(missing []uint32) ([][]byte, error) {
	out := make([][]byte, 0, len(missing))
	for _, idx := range missing {
		f, err := s.Frame(idx, true)
		if err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, nil
}
