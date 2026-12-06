package transfer

import (
	"fmt"
	"sync"
)

// CallFunc 是与 internal/ipc.Router.Call 同形的调用函数：
// 一次调用 = 一次请求-响应往返，channel 为通道名，payload 为一帧原始字节
// 转成的 string（Go string 可承载任意字节）。
type CallFunc func(channel, payload string) (string, error)

// IPCServer 是分片接收端，把协议帧挂到字符串 IPC 通道上。
//
// 用法（在 api 层）：
//
//	srv := transfer.NewIPCServer()
//	_ = app.IPC.Register("plugin.chunk", srv.Handle)
//	res, err := transfer.RunOverIPC(app.IPC.Call, "plugin.chunk", id, data, cfg)
//	out, ok := srv.Result(id) // 齐片后取拼接结果
type IPCServer struct {
	mu       sync.Mutex
	sessions map[uint64]*Reassembler
	results  map[uint64][]byte
	meters   map[uint64]*Meter
}

// NewIPCServer 建接收端。
func NewIPCServer() *IPCServer {
	return &IPCServer{
		sessions: map[uint64]*Reassembler{},
		results:  map[uint64][]byte{},
		meters:   map[uint64]*Meter{},
	}
}

// sessionLocked 取或建一个传输会话（调用方持锁）。
func (s *IPCServer) sessionLocked(f *Frame) (*Reassembler, error) {
	r := s.sessions[f.TransferID]
	if r != nil {
		return r, nil
	}
	meter := &Meter{}
	r, err := NewReassembler(f.TransferID, f.TotalBytes, f.ChunkSize, f.TotalChunks, meter)
	if err != nil {
		return nil, err
	}
	s.sessions[f.TransferID] = r
	s.meters[f.TransferID] = meter
	return r, nil
}

// Handle 是可直接注册给 ipc.Router 的处理器：入参一帧，回包一控制帧。
func (s *IPCServer) Handle(req string) (string, error) {
	f, err := Decode([]byte(req))
	if err != nil {
		return "", err
	}

	s.mu.Lock()
	r, err := s.sessionLocked(f)
	s.mu.Unlock()
	if err != nil {
		return "", err
	}

	switch f.Type {
	case FrameData:
		if err := r.Add(f); err != nil {
			return "", err
		}
		if r.Complete() {
			out, aerr := r.Assemble()
			if aerr != nil {
				return "", aerr
			}
			s.mu.Lock()
			s.results[f.TransferID] = out
			s.mu.Unlock()
			ack, err := EncodeACK(f.TransferID, f.TotalBytes, f.ChunkSize, f.TotalChunks, f.Index, true)
			return string(ack), err
		}
		// 逐片确认：回 ACK 并带上本片号；缺片对账由发送方首轮后的 Status 完成。
		ack, err := EncodeACK(f.TransferID, f.TotalBytes, f.ChunkSize, f.TotalChunks, f.Index, false)
		return string(ack), err

	case FrameStatus:
		if r.Complete() {
			out, aerr := r.Assemble()
			if aerr != nil {
				return "", aerr
			}
			s.mu.Lock()
			s.results[f.TransferID] = out
			s.mu.Unlock()
			ack, err := EncodeACK(f.TransferID, f.TotalBytes, f.ChunkSize, f.TotalChunks, f.TotalChunks-1, true)
			return string(ack), err
		}
		missing := r.Missing()
		nack, err := EncodeNACK(f.TransferID, f.TotalBytes, f.ChunkSize, f.TotalChunks, missing)
		return string(nack), err

	default:
		return "", ErrBadFrame
	}
}

// Result 返回某次传输齐片拼接后的完整净荷（未完成返回 false）。
func (s *IPCServer) Result(id uint64) ([]byte, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out, ok := s.results[id]
	return out, ok
}

// Meter 返回某次会话的记账器（核对内存高水位用）。
func (s *IPCServer) Meter(id uint64) *Meter {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.meters[id]
}

// Release 释放一次会话的缓存与结果。
func (s *IPCServer) Release(id uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if r := s.sessions[id]; r != nil {
		r.Close()
		delete(s.sessions, id)
	}
	delete(s.results, id)
	delete(s.meters, id)
}

// IPCResult 是 RunOverIPC 的往返计数。
type IPCResult struct {
	Calls        int // 实际 IPC 调用总数（= 往返次数）
	DataCalls    int // 首轮逐片数据调用
	RetransCalls int // NACK 后重发数据调用
	Polls        int // Status 对账调用
	Complete     bool
}

// RunOverIPC 通过请求-响应通道把 payload 分片发给已注册 IPCServer 的通道。
// 无损有序通道上 Calls 恰好等于 N=ceil(S/C)，即区间核对的往返次数。
func RunOverIPC(call CallFunc, channel string, transferID uint64, payload []byte, cfg Config) (*IPCResult, error) {
	if call == nil || channel == "" {
		return nil, ErrBadFrame
	}
	if err := ValidateConfig(cfg); err != nil {
		return nil, err
	}
	sender, err := NewSender(transferID, payload, cfg.ChunkSize)
	if err != nil {
		return nil, err
	}
	res := &IPCResult{}

	sendData := func(index uint32, retransmit bool) error {
		frame, ferr := sender.Frame(index, retransmit)
		if ferr != nil {
			return ferr
		}
		reply, cerr := call(channel, string(frame))
		res.Calls++
		if cerr != nil {
			return cerr
		}
		rf, derr := Decode([]byte(reply))
		if derr != nil {
			return derr
		}
		if rf.Type == FrameACK && rf.Flags&FlagComplete != 0 {
			res.Complete = true
		}
		return nil
	}

	n := sender.TotalChunks()
	for i := uint32(0); i < n; i++ {
		res.DataCalls++
		if err := sendData(i, false); err != nil {
			return res, err
		}
		if res.Complete {
			return res, nil
		}
	}

	// 首轮后未确认齐片：用 Status/NACK 对账并重发，直到收敛或超轮数。
	for round := 0; round < cfg.MaxRounds; round++ {
		poll, perr := EncodeStatus(transferID, uint64(len(payload)), sender.ChunkSize(), n)
		if perr != nil {
			return res, perr
		}
		reply, err := call(channel, string(poll))
		res.Calls++
		res.Polls++
		if err != nil {
			return res, err
		}
		rf, derr := Decode([]byte(reply))
		if derr != nil {
			return res, derr
		}
		switch rf.Type {
		case FrameACK:
			if rf.Flags&FlagComplete != 0 {
				res.Complete = true
				return res, nil
			}
		case FrameNACK:
			_, missing, nerr := DecodeNACK([]byte(reply))
			if nerr != nil {
				return res, nerr
			}
			if len(missing) == 0 {
				res.Complete = true
				return res, nil
			}
			for _, idx := range missing {
				res.RetransCalls++
				if err := sendData(idx, true); err != nil {
					return res, err
				}
				if res.Complete {
					return res, nil
				}
			}
		default:
			return res, fmt.Errorf("%w: 对账收到意外应答类型 %d", ErrBadFrame, rf.Type)
		}
	}
	return res, ErrIncomplete
}
