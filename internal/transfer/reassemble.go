package transfer

import (
	"sort"
	"sync"
)

// Meter 是协议侧存活字节的高水位记账器（只统计分片缓冲，不含 Go runtime）。
// 它让“内存峰值差”可以被精确核对，而不是只靠进程 RSS 猜测。
type Meter struct {
	mu   sync.Mutex
	live uint64
	peak uint64
}

// Acquire 登记 n 字节存活。
func (m *Meter) Acquire(n uint64) {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.live += n
	if m.live > m.peak {
		m.peak = m.live
	}
}

// Release 释放 n 字节。
func (m *Meter) Release(n uint64) {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if n > m.live {
		m.live = 0
		return
	}
	m.live -= n
}

// Live 返回当前存活字节。
func (m *Meter) Live() uint64 {
	if m == nil {
		return 0
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.live
}

// Peak 返回历史高水位。
func (m *Meter) Peak() uint64 {
	if m == nil {
		return 0
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.peak
}

// Reassembler 按片号缓存乱序到达的分片，齐片后按偏移拼接。
//
// 一个 Reassembler 对应一次传输（一个 TransferID）。头部里的
// ChunkSize/TotalBytes/TotalChunks 在首帧确定后逐帧校验，防止
// 发送方阈值变化或串流导致按错的片号布局缓存。
type Reassembler struct {
	mu sync.Mutex

	id          uint64
	total       uint64
	chunkSize   uint32
	totalChunks uint32

	parts map[uint32][]byte
	meter *Meter

	cachedBytes uint64
	assembled   bool
}

// NewReassembler 建一个接收会话。参数应来自首帧头部。
func NewReassembler(transferID uint64, totalBytes uint64, chunkSize, totalChunks uint32, meter *Meter) (*Reassembler, error) {
	if chunkSize == 0 {
		return nil, ErrBadFrame
	}
	if want := ChunkCount(totalBytes, chunkSize); want != totalChunks {
		return nil, ErrHeaderMismatch
	}
	return &Reassembler{
		id:          transferID,
		total:       totalBytes,
		chunkSize:   chunkSize,
		totalChunks: totalChunks,
		parts:       make(map[uint32][]byte, totalChunks),
		meter:       meter,
	}, nil
}

// ID 返回传输编号。
func (r *Reassembler) ID() uint64 { return r.id }

// Add 处理一个数据帧：校验头部一致性与片长，按 Index 拷贝入表。
// 重复片内容相同则幂等忽略；内容不同报 ErrHeaderMismatch。
func (r *Reassembler) Add(f *Frame) error {
	if f == nil {
		return ErrBadFrame
	}
	r.mu.Lock()
	defer r.mu.Unlock()

	if f.Type != FrameData {
		return ErrBadFrame
	}
	if f.TransferID != r.id || f.TotalBytes != r.total ||
		f.ChunkSize != r.chunkSize || f.TotalChunks != r.totalChunks {
		return ErrHeaderMismatch
	}
	if f.Index >= r.totalChunks {
		return ErrIndexRange
	}
	wantLen := ChunkLength(r.total, r.chunkSize, f.Index)
	if len(f.Payload) != wantLen {
		return ErrBadFrame
	}

	if existing, ok := r.parts[f.Index]; ok {
		if string(existing) != string(f.Payload) {
			return ErrHeaderMismatch
		}
		return nil // 重复且一致（重发/重复投递）
	}

	// 拷贝一份归重组表所有：入站帧缓冲可被传输层复用，
	// 且 CRC 已在 Decode 阶段校验过。
	part := make([]byte, len(f.Payload))
	copy(part, f.Payload)
	r.parts[f.Index] = part
	r.cachedBytes += uint64(len(part))
	r.meter.Acquire(uint64(len(part)))
	return nil
}

// Has 报告某片是否已收到。
func (r *Reassembler) Has(index uint32) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	_, ok := r.parts[index]
	return ok
}

// ReceivedCount 返回已缓存片数。
func (r *Reassembler) ReceivedCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.parts)
}

// CachedBytes 返回当前缓存的净荷字节总数。
func (r *Reassembler) CachedBytes() uint64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.cachedBytes
}

// Missing 返回尚未收到的片号，按升序排列。
func (r *Reassembler) Missing() []uint32 {
	r.mu.Lock()
	defer r.mu.Unlock()
	capMissing := int(r.totalChunks) - len(r.parts)
	missing := make([]uint32, 0, capMissing)
	for i := uint32(0); i < r.totalChunks; i++ {
		if _, ok := r.parts[i]; !ok {
			missing = append(missing, i)
		}
	}
	sort.Slice(missing, func(i, j int) bool { return missing[i] < missing[j] })
	return missing
}

// Complete 报告所有片是否到齐。
func (r *Reassembler) Complete() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return uint32(len(r.parts)) == r.totalChunks
}

// Assemble 按片号偏移把缓存拼成完整净荷。未齐返回 ErrIncomplete。
// 拼接瞬间缓存（S）与输出（S）共存，Meter 会记到 2S 高水位。
func (r *Reassembler) Assemble() ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if uint32(len(r.parts)) != r.totalChunks {
		return nil, ErrIncomplete
	}
	out := make([]byte, r.total)
	r.meter.Acquire(r.total)
	for i := uint32(0); i < r.totalChunks; i++ {
		part := r.parts[i]
		off := uint64(i) * uint64(r.chunkSize)
		copy(out[off:], part)
	}
	r.assembled = true
	return out, nil
}

// Close 释放缓存并从记账器扣除，会话结束时调用。
func (r *Reassembler) Close() {
	r.mu.Lock()
	defer r.mu.Unlock()
	for idx, part := range r.parts {
		r.meter.Release(uint64(len(part)))
		delete(r.parts, idx)
	}
	r.cachedBytes = 0
}
