// Package transfer 给桌面 IPC 通道补上分片传输：
//
//   - 每个分片帧使用定长二进制头，片大小 ChunkSize 写在头部，
//     接收端据此建立按片号索引的缓存；
//   - 接收端按 Index 乱序缓存、齐片后按偏移拼接；
//   - 缺片时接收端发 NACK（携带缺失片号列表），发送端按号重发；
//   - plan.go 给出分片阈值的可行区间推导与两端点核对数据。
//
// 帧字节可以直接放进 ipc.Router 的 string 载荷（Go string 保留任意字节），
// 因此本包不依赖具体传输实现，Link / CallFunc 两种驱动都在本包内提供。
package transfer

import (
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"

	"godesktop/internal/model"
)

// 协议常量。头部全部小端，固定 48 字节：
//
//	 0..3   魔数 "GCH1"
//	 4      版本      5 类型     6 标志     7 保留
//	 8..15  TransferID
//	16..23  TotalBytes（整包字节数）
//	24..27  ChunkSize（片大小，接收端按它建立片号缓存）
//	28..31  Index（片号，从 0 开始）
//	32..35  TotalChunks（总分片数）
//	36..39  PayloadLen
//	40..43  载荷 CRC32（IEEE）
//	44..47  头部 CRC32（IEEE，覆盖 0..43）
const (
	// Magic 是帧头魔数 "GCH1"（Go Chunk Header v1）。
	Magic0 byte = 'G'
	Magic1 byte = 'C'
	Magic2 byte = 'H'
	Magic3 byte = '1'

	// ProtocolVersion 是当前协议版本。
	ProtocolVersion byte = 1

	// HeaderSize 是定长头部长度（不含载荷）。
	HeaderSize = 48

	// FrameData 是分片数据帧。
	FrameData byte = 1
	// FrameNACK 是缺片请求帧，载荷为 []uint32 缺失片号。
	FrameNACK byte = 2
	// FrameACK 是确认帧；FlagComplete 置位表示整包重组完成。
	FrameACK byte = 3
	// FrameStatus 是发送方在首轮刷完后的缺片对账查询；
	// 接收端回 NACK（仍有缺片）或带 FlagComplete 的 ACK（已齐）。
	FrameStatus byte = 4

	// FlagRetransmit 标记该数据帧为重发帧。
	FlagRetransmit byte = 1 << 0
	// FlagComplete 标记 ACK 对应的整包已齐片并拼接完成。
	FlagComplete byte = 1 << 1
)

// 协议级错误。
var (
	ErrBadFrame       = errors.New("分片帧格式非法")
	ErrChecksum       = errors.New("分片载荷 CRC 校验失败")
	ErrIndexRange     = errors.New("分片号越界")
	ErrHeaderMismatch = errors.New("分片头部会话参数不一致")
	ErrIncomplete     = errors.New("分片尚未收齐，不能拼接")
)

// Frame 是一帧分片协议消息。
//
// 头部字段中 ChunkSize 是分片阈值（字节），TotalChunks 是总分片数，
// Index 是本片片号（从 0 开始）。接收端必须先读 ChunkSize/TotalChunks
// 才能按片号分配缓存与计算末片长度。
type Frame struct {
	Version     byte
	Type        byte
	Flags       byte
	TransferID  uint64
	TotalBytes  uint64
	ChunkSize   uint32
	Index       uint32
	TotalChunks uint32
	PayloadLen  uint32
	CRC         uint32
	Payload     []byte
}

// ChunkCount 由总字节数与片大小计算总分片数（向上取整）。
func ChunkCount(totalBytes uint64, chunkSize uint32) uint32 {
	if chunkSize == 0 {
		return 0
	}
	return uint32((totalBytes + uint64(chunkSize) - 1) / uint64(chunkSize))
}

// ChunkLength 返回第 index 片的净荷长度（末片可能短于 ChunkSize）。
func ChunkLength(totalBytes uint64, chunkSize uint32, index uint32) int {
	start := uint64(index) * uint64(chunkSize)
	if start >= totalBytes {
		return 0
	}
	end := start + uint64(chunkSize)
	if end > totalBytes {
		end = totalBytes
	}
	return int(end - start)
}

// Encode 把帧编码为线上字节：48 字节定长头 + 载荷。
// 载荷 CRC 由本函数计算并写入头部。
func Encode(f *Frame) ([]byte, error) {
	if f == nil {
		return nil, fmt.Errorf("%w: 空帧", ErrBadFrame)
	}
	if f.ChunkSize == 0 {
		return nil, fmt.Errorf("%w: 片大小为 0", ErrBadFrame)
	}
	if f.TotalChunks == 0 && f.TotalBytes > 0 {
		f.TotalChunks = ChunkCount(f.TotalBytes, f.ChunkSize)
	}
	if f.Type == FrameData {
		if f.Index >= f.TotalChunks {
			return nil, fmt.Errorf("%w: index=%d total=%d", ErrIndexRange, f.Index, f.TotalChunks)
		}
		want := ChunkLength(f.TotalBytes, f.ChunkSize, f.Index)
		if len(f.Payload) != want {
			return nil, fmt.Errorf("%w: 片 %d 载荷长 %d 应为 %d", ErrBadFrame, f.Index, len(f.Payload), want)
		}
	}
	if len(f.Payload) > 0xFFFFFFFF {
		return nil, fmt.Errorf("%w: 载荷过大", ErrBadFrame)
	}

	buf := make([]byte, HeaderSize+len(f.Payload))
	buf[0], buf[1], buf[2], buf[3] = Magic0, Magic1, Magic2, Magic3
	buf[4] = ProtocolVersion
	buf[5] = f.Type
	buf[6] = f.Flags
	// buf[7] 保留
	binary.LittleEndian.PutUint64(buf[8:16], f.TransferID)
	binary.LittleEndian.PutUint64(buf[16:24], f.TotalBytes)
	binary.LittleEndian.PutUint32(buf[24:28], f.ChunkSize) // 片大小入头
	binary.LittleEndian.PutUint32(buf[28:32], f.Index)
	binary.LittleEndian.PutUint32(buf[32:36], f.TotalChunks)
	binary.LittleEndian.PutUint32(buf[36:40], uint32(len(f.Payload)))
	crc := crc32.ChecksumIEEE(f.Payload)
	binary.LittleEndian.PutUint32(buf[40:44], crc)
	// 头部 CRC 覆盖前 44 字节（含载荷 CRC 字段），写入保留尾。
	headerCRC := crc32.ChecksumIEEE(buf[:44])
	binary.LittleEndian.PutUint32(buf[44:48], headerCRC)
	copy(buf[HeaderSize:], f.Payload)
	return buf, nil
}

// Decode 解析一帧线上字节并校验魔数、版本、长度与载荷 CRC。
// 返回的 Frame.Payload 引用入参字节，调用方如需长期持有应自行拷贝。
func Decode(b []byte) (*Frame, error) {
	if len(b) < HeaderSize {
		return nil, fmt.Errorf("%w: 长度 %d < 头 %d", ErrBadFrame, len(b), HeaderSize)
	}
	if b[0] != Magic0 || b[1] != Magic1 || b[2] != Magic2 || b[3] != Magic3 {
		return nil, fmt.Errorf("%w: 魔数不匹配", ErrBadFrame)
	}
	if b[4] != ProtocolVersion {
		return nil, fmt.Errorf("%w: 不支持的版本 %d", ErrBadFrame, b[4])
	}
	plen := binary.LittleEndian.Uint32(b[36:40])
	if uint64(HeaderSize)+uint64(plen) != uint64(len(b)) {
		return nil, fmt.Errorf("%w: 声明载荷 %d 与实际 %d 不符", ErrBadFrame, plen, len(b)-HeaderSize)
	}
	payload := b[HeaderSize:]
	wantHeaderCRC := binary.LittleEndian.Uint32(b[44:48])
	if got := crc32.ChecksumIEEE(b[:44]); got != wantHeaderCRC {
		return nil, fmt.Errorf("%w: 头部 CRC 不匹配 期望=%08x 实算=%08x", ErrChecksum, wantHeaderCRC, got)
	}
	wantCRC := binary.LittleEndian.Uint32(b[40:44])
	if got := crc32.ChecksumIEEE(payload); got != wantCRC {
		return nil, fmt.Errorf("%w: 载荷 CRC 头部=%08x 实算=%08x", ErrChecksum, wantCRC, got)
	}
	f := &Frame{
		Version:     b[4],
		Type:        b[5],
		Flags:       b[6],
		TransferID:  binary.LittleEndian.Uint64(b[8:16]),
		TotalBytes:  binary.LittleEndian.Uint64(b[16:24]),
		ChunkSize:   binary.LittleEndian.Uint32(b[24:28]),
		Index:       binary.LittleEndian.Uint32(b[28:32]),
		TotalChunks: binary.LittleEndian.Uint32(b[32:36]),
		PayloadLen:  plen,
		CRC:         wantCRC,
		Payload:     payload,
	}
	if f.ChunkSize == 0 {
		return nil, fmt.Errorf("%w: 头部片大小为 0", ErrBadFrame)
	}
	return f, nil
}

// EncodeNACK 构造缺片请求帧；missing 为需要重发的片号列表。
func EncodeNACK(transferID uint64, totalBytes uint64, chunkSize uint32, totalChunks uint32, missing []uint32) ([]byte, error) {
	payload := make([]byte, 4*len(missing))
	for i, idx := range missing {
		binary.LittleEndian.PutUint32(payload[4*i:4*i+4], idx)
	}
	return Encode(&Frame{
		Type:        FrameNACK,
		TransferID:  transferID,
		TotalBytes:  totalBytes,
		ChunkSize:   chunkSize,
		TotalChunks: totalChunks,
		Payload:     payload,
	})
}

// DecodeNACK 解析 NACK 帧，返回传输编号与缺失片号列表。
func DecodeNACK(b []byte) (uint64, []uint32, error) {
	f, err := Decode(b)
	if err != nil {
		return 0, nil, err
	}
	if f.Type != FrameNACK {
		return 0, nil, fmt.Errorf("%w: 期望 NACK 实为类型 %d", ErrBadFrame, f.Type)
	}
	if len(f.Payload)%4 != 0 {
		return 0, nil, fmt.Errorf("%w: NACK 片号载荷长度 %d 不是 4 的倍数", ErrBadFrame, len(f.Payload))
	}
	missing := make([]uint32, len(f.Payload)/4)
	for i := range missing {
		missing[i] = binary.LittleEndian.Uint32(f.Payload[4*i : 4*i+4])
		if missing[i] >= f.TotalChunks {
			return 0, nil, fmt.Errorf("%w: NACK 片号 %d 越界", ErrIndexRange, missing[i])
		}
	}
	return f.TransferID, missing, nil
}

// EncodeACK 构造确认帧；complete 为真时置 FlagComplete，表示整包重组完成。
func EncodeACK(transferID uint64, totalBytes uint64, chunkSize uint32, totalChunks, index uint32, complete bool) ([]byte, error) {
	var flags byte
	if complete {
		flags |= FlagComplete
	}
	return Encode(&Frame{
		Type:        FrameACK,
		Flags:       flags,
		TransferID:  transferID,
		TotalBytes:  totalBytes,
		ChunkSize:   chunkSize,
		TotalChunks: totalChunks,
		Index:       index,
	})
}

// EncodeStatus 构造缺片对账查询帧（无载荷）。
func EncodeStatus(transferID uint64, totalBytes uint64, chunkSize uint32, totalChunks uint32) ([]byte, error) {
	return Encode(&Frame{
		Type:        FrameStatus,
		TransferID:  transferID,
		TotalBytes:  totalBytes,
		ChunkSize:   chunkSize,
		TotalChunks: totalChunks,
	})
}

// ValidateConfig 校验分片配置。
func ValidateConfig(cfg Config) error {
	if cfg.ChunkSize <= 0 {
		return fmt.Errorf("%w: ChunkSize 必须为正", model.ErrBadOption)
	}
	if cfg.MaxRounds < 1 {
		return fmt.Errorf("%w: MaxRounds 至少为 1", model.ErrBadOption)
	}
	return nil
}
