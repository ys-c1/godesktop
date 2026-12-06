package transfer

import (
	"sync"
	"sync/atomic"
)

// Link 是单端帧队列抽象：Send 发出一帧，Recv 取出一帧。
// *Queue 是内存实现；IPC 场景由 RunOverIPC 走请求-响应驱动，不经过队列。
type Link interface {
	Send(frame []byte) error
	Recv() ([]byte, bool)
}

// Fault 决定一帧是否被链路丢弃（用于注入丢片）。
type Fault interface {
	Allow(frame []byte) bool
}

// FaultFunc 把函数适配成 Fault。
type FaultFunc func(frame []byte) bool

// Allow 实现 Fault。
func (f FaultFunc) Allow(frame []byte) bool { return f(frame) }

// DropScript 按片号注入“前 k 次出现丢弃”的脚本化丢片。
// 控制帧（NACK/ACK/Status）永不丢弃。
type DropScript struct {
	mu        sync.Mutex
	remaining map[uint32]int
	dropped   int64
}

// NewDropScript 用 index -> 丢弃次数建脚本，例如 {7:1, 42:2}。
func NewDropScript(drops map[uint32]int) *DropScript {
	m := make(map[uint32]int, len(drops))
	for k, v := range drops {
		m[k] = v
	}
	return &DropScript{remaining: m}
}

// Allow 实现 Fault：数据帧命中脚本且仍有丢弃额度时丢弃。
func (d *DropScript) Allow(frame []byte) bool {
	f, err := Decode(frame)
	if err != nil || f.Type != FrameData {
		return true
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.remaining[f.Index] > 0 {
		d.remaining[f.Index]--
		atomic.AddInt64(&d.dropped, 1)
		return false
	}
	return true
}

// Dropped 返回实际丢弃的帧数。
func (d *DropScript) Dropped() int { return int(atomic.LoadInt64(&d.dropped)) }

// Queue 是一条带收件箱的内存链路端点，帧经 peer 队列投递。
type Queue struct {
	mu      sync.Mutex
	inbox   [][]byte
	peer    *Queue
	fault   Fault
	dropped int
}

// NewPair 建一对互连队列；dataFault 挂在 client→server 的数据发送方向，
// 传 nil 表示无损。返回 client（发送方）与 server（接收方）。
func NewPair(dataFault Fault) (client, server *Queue) {
	server = &Queue{}
	client = &Queue{peer: server, fault: dataFault}
	server.peer = client
	return client, server
}

// Send 发送一帧：经故障判定后拷贝入对端收件箱。
func (q *Queue) Send(frame []byte) error {
	if q.fault != nil && !q.fault.Allow(frame) {
		q.mu.Lock()
		q.dropped++
		q.mu.Unlock()
		return nil
	}
	cp := append([]byte(nil), frame...)
	q.peer.mu.Lock()
	q.peer.inbox = append(q.peer.inbox, cp)
	q.peer.mu.Unlock()
	return nil
}

// Recv 取出收件箱最早的一帧。
func (q *Queue) Recv() ([]byte, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.inbox) == 0 {
		return nil, false
	}
	b := q.inbox[0]
	q.inbox = q.inbox[1:]
	return b, true
}

// Dropped 返回本队列故障丢弃的帧数。
func (q *Queue) Dropped() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.dropped
}

// Stats 记录一次 RunLoopback 的协议计数，用于核对往返与重发代价。
type Stats struct {
	// FirstSweepFrames 首轮批量发出的数据帧数（= N）。
	FirstSweepFrames int
	// DataFramesSent 累计数据帧发送数（含重发）。
	DataFramesSent int
	// RetransmitFrames 因 NACK 重发的帧数。
	RetransmitFrames int
	// NACKRounds 接收端发起 NACK、发送端重发的收敛轮数（每轮一个往返）。
	NACKRounds int
	// DrainRounds 驱动循环轮数。
	DrainRounds int
	// DroppedFrames 链路上被故障丢弃的帧数。
	DroppedFrames int
	// Complete 是否最终齐片。
	Complete bool
	// MeterPeak 协议侧记账高水位（字节）。
	MeterPeak uint64
}

// RunLoopback 在内存链路上跑完整协议：
//
//	首轮发送方按序刷出全部数据帧（链路可丢/可由调用方另外制造乱序）；
//	接收端排空收件箱、按片号缓存；未齐则回一个携带全部缺失片号的 NACK；
//	发送方按 NACK 重发；重复直到齐片或超过 maxRounds。
//
// 返回拼接好的净荷、计数与重组器（便于断言 Missing 等状态）。
func RunLoopback(id uint64, payload []byte, chunkSize int, dataFault Fault, maxRounds int) ([]byte, *Stats, *Reassembler, error) {
	sender, err := NewSender(id, payload, chunkSize)
	if err != nil {
		return nil, nil, nil, err
	}
	meter := &Meter{}
	recv, err := NewReassembler(id, uint64(len(payload)), sender.ChunkSize(), sender.TotalChunks(), meter)
	if err != nil {
		return nil, nil, nil, err
	}
	client, server := NewPair(dataFault)

	st := &Stats{}
	frames, err := sender.AllFrames()
	if err != nil {
		return nil, nil, nil, err
	}
	for _, fr := range frames {
		if err := client.Send(fr); err != nil {
			return nil, st, recv, err
		}
		st.FirstSweepFrames++
		st.DataFramesSent++
	}

	for round := 0; round < maxRounds; round++ {
		st.DrainRounds++
		for {
			b, ok := server.Recv()
			if !ok {
				break
			}
			f, derr := Decode(b)
			if derr != nil {
				return nil, st, recv, derr
			}
			if f.Type != FrameData {
				continue
			}
			if err := recv.Add(f); err != nil {
				return nil, st, recv, err
			}
		}

		if recv.Complete() {
			out, aerr := recv.Assemble()
			if aerr != nil {
				return nil, st, recv, aerr
			}
			ack, aerr := EncodeACK(id, uint64(len(payload)), sender.ChunkSize(), sender.TotalChunks(), sender.TotalChunks()-1, true)
			if aerr == nil {
				_ = server.Send(ack)
			}
			st.Complete = true
			st.MeterPeak = meter.Peak()
			st.DroppedFrames = client.Dropped()
			return out, st, recv, nil
		}

		missing := recv.Missing()
		nack, nerr := EncodeNACK(id, uint64(len(payload)), sender.ChunkSize(), sender.TotalChunks(), missing)
		if nerr != nil {
			return nil, st, recv, nerr
		}
		if err := server.Send(nack); err != nil {
			return nil, st, recv, err
		}
		st.NACKRounds++

		nb, ok := client.Recv()
		if !ok {
			return nil, st, recv, ErrBadFrame // NACK 未回到发送方
		}
		nackID, want, nerr := DecodeNACK(nb)
		if nerr != nil {
			return nil, st, recv, nerr
		}
		if nackID != id {
			return nil, st, recv, ErrHeaderMismatch
		}
		reframes, rerr := sender.RetransmitFrames(want)
		if rerr != nil {
			return nil, st, recv, rerr
		}
		for _, rf := range reframes {
			if err := client.Send(rf); err != nil {
				return nil, st, recv, err
			}
			st.DataFramesSent++
			st.RetransmitFrames++
		}
	}

	st.MeterPeak = meter.Peak()
	return nil, st, recv, ErrIncomplete
}
