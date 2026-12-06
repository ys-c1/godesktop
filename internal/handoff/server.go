package handoff

import (
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Handler 处理一条转交请求并返回回执。
type Handler func(req Request) Receipt

// Server 是主实例侧的 Unix socket 转交服务。
// 每条连接承载一帧 Request 与一帧 Receipt；并发连接各自独立配对，
// 因此多个第二实例同时转交不会互相覆盖（对照共享文件方案的核心优势）。
type Server struct {
	path    string
	ln      net.Listener
	lock    *Lock
	handler Handler

	mu     sync.Mutex
	closed bool
	conns  map[net.Conn]struct{}

	seenMu sync.Mutex
	seen   map[string]Receipt // 请求 ID -> 已发出的回执（重试幂等）
}

// Listen 在指定 socket 路径上监听（不加 flock；测试与自定义部署用）。
// 若路径上有崩溃残留的 socket 文件，先删除再绑定。
func Listen(socketPath string, h Handler) (*Server, error) {
	if h == nil {
		return nil, fmt.Errorf("%w: 处理器为空", ErrBadFrame)
	}
	if err := os.MkdirAll(filepath.Dir(socketPath), 0o700); err != nil {
		return nil, err
	}
	if err := removeStaleSocket(socketPath); err != nil {
		return nil, err
	}
	ln, err := net.Listen("unix", socketPath)
	if err != nil {
		return nil, fmt.Errorf("监听转交通道 %s 失败: %w", socketPath, err)
	}
	_ = os.Chmod(socketPath, 0o600)
	return &Server{
		path:    socketPath,
		ln:      ln,
		handler: h,
		conns:   map[net.Conn]struct{}{},
		seen:    map[string]Receipt{},
	}, nil
}

// AcquirePrimary 是 CLI 主实例入口：先抢 flock 单实例锁，
// 再在 home 目录下监听 handoff.sock。锁被占用时返回包装了 ErrLocked
// 的错误，调用方应转为第二实例走 Send。
func AcquirePrimary(home string, h Handler) (*Server, error) {
	if err := os.MkdirAll(home, 0o700); err != nil {
		return nil, err
	}
	lk, err := AcquireLock(filepath.Join(home, LockName))
	if err != nil {
		return nil, err
	}
	srv, err := Listen(filepath.Join(home, SocketName), h)
	if err != nil {
		_ = lk.Release()
		return nil, err
	}
	srv.lock = lk
	return srv, nil
}

// Addr 返回 socket 路径。
func (s *Server) Addr() string { return s.path }

// Serve 接受连接并逐连接处理，直到 Close。
func (s *Server) Serve() error {
	for {
		c, err := s.ln.Accept()
		if err != nil {
			s.mu.Lock()
			closed := s.closed
			s.mu.Unlock()
			if closed || errors.Is(err, net.ErrClosed) {
				return nil
			}
			return err
		}
		s.track(c)
		go s.handleConn(c)
	}
}

func (s *Server) track(c net.Conn) {
	s.mu.Lock()
	s.conns[c] = struct{}{}
	s.mu.Unlock()
}

func (s *Server) untrack(c net.Conn) {
	s.mu.Lock()
	delete(s.conns, c)
	s.mu.Unlock()
}

// handleConn 处理一条连接：读请求 -> 派发（含幂等去重与 panic 兜底）-> 写回执。
func (s *Server) handleConn(c net.Conn) {
	defer c.Close()
	defer s.untrack(c)

	// 请求帧给 10s 读上限，挡住半开连接长期占用。
	_ = c.SetReadDeadline(time.Now().Add(10 * time.Second))
	var req Request
	if err := readFrame(c, &req); err != nil {
		_ = c.SetWriteDeadline(time.Now().Add(5 * time.Second))
		_ = writeFrame(c, Receipt{
			OK: false, Action: "", At: time.Now(),
			Err: "读取转交请求失败: " + err.Error(),
		})
		return
	}
	_ = c.SetReadDeadline(time.Time{})

	rec := s.dispatch(req)

	_ = c.SetWriteDeadline(time.Now().Add(5 * time.Second))
	if err := writeFrame(c, rec); err != nil {
		// 对端可能已超时断开；回执无法送达，服务端只记录，不影响其它连接。
		_ = err
	}
}

// dispatch 做 ID 幂等去重并隔离处理器 panic。
func (s *Server) dispatch(req Request) (rec Receipt) {
	rec = Receipt{ID: req.ID, Action: req.Action, At: time.Now(), Items: []ItemResult{}}

	if req.ID != "" {
		s.seenMu.Lock()
		if cached, ok := s.seen[req.ID]; ok {
			s.seenMu.Unlock()
			cached.Cached = true
			return cached
		}
		s.seenMu.Unlock()
	}

	func() {
		defer func() {
			if r := recover(); r != nil {
				rec.OK = false
				rec.Err = fmt.Sprintf("主实例处理转交时 panic: %v", r)
			}
		}()
		rec = s.handler(req)
		if rec.ID == "" {
			rec.ID = req.ID
		}
		if rec.At.IsZero() {
			rec.At = time.Now()
		}
		if rec.Items == nil {
			rec.Items = []ItemResult{}
		}
	}()

	if req.ID != "" {
		s.seenMu.Lock()
		if len(s.seen) > 512 {
			s.seen = map[string]Receipt{}
		}
		s.seen[req.ID] = rec
		s.seenMu.Unlock()
	}
	return rec
}

// Close 停止监听、关闭全部活动连接、释放锁并删除 socket 文件。
func (s *Server) Close() error {
	s.mu.Lock()
	s.closed = true
	conns := make([]net.Conn, 0, len(s.conns))
	for c := range s.conns {
		conns = append(conns, c)
	}
	s.conns = map[net.Conn]struct{}{}
	s.mu.Unlock()

	_ = s.ln.Close()
	for _, c := range conns {
		_ = c.Close()
	}
	if s.lock != nil {
		_ = s.lock.Release()
	}
	if s.path != "" {
		_ = os.Remove(s.path)
	}
	return nil
}

// removeStaleSocket 删除残留 socket 路径；普通文件/目录也一并清理同名路径。
func removeStaleSocket(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if info.Mode()&os.ModeSocket != 0 || info.Mode().IsRegular() {
		return os.Remove(path)
	}
	// 目录等异常占用不强行删除。
	return fmt.Errorf("socket 路径被非 socket 文件占用: %s (%v)", path, info.Mode())
}
