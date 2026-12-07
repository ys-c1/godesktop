// Package lifecycle 管单实例、退出排空与状态落盘。
package lifecycle

import (
	"errors"
	"sync"

	"godesktop/internal/model"
)

// State 是退出时要落盘的状态。
type State struct {
	Windows []model.Window
	LastMsg string
}

// 单实例尝试的结论。
const (
	// StartOK 表示本进程成为唯一实例，应继续启动界面。
	StartOK = iota
	// StartAlreadyRunning 表示已有存活实例；应激活它的窗口后退出，不要干等。
	StartAlreadyRunning
	// StartFailed 表示抢锁失败且没有可诊断的持有者（残留文件不可读）。
	StartFailed
)

// StartResult 描述一次启动尝试。
type StartResult struct {
	Verdict int
	Holder  *Holder
	Err     error
}

// Manager 管进程生命周期。
//
// 单实例锁是文件锁（FileLock）：带持有者标识、进程启动时间与心跳，
// 崩溃后内核释放 flock，新进程可立即接管；没有存活检测的平台退回 TTL。
// 老的进程内计数器只在锁文件不可用（例如只读临时目录）时兜底。
type Manager struct {
	mu        sync.Mutex
	instances int
	draining  bool
	store     []State

	lock *FileLock
}

// New 建管理器。
func New() *Manager { return &Manager{} }

// NewWithLock 建带文件锁的管理器。opt.Path 为空时用 DefaultLockPath。
func NewWithLock(opt LockOptions) *Manager {
	if opt.Path == "" {
		opt.Path = DefaultLockPath()
	}
	return &Manager{lock: NewFileLock(opt)}
}

// TryStart 尝试成为唯一实例。
//   - 抢到：StartOK，调用方继续启动界面；
//   - 持有者存活：StartAlreadyRunning，调用方激活它并退出——不等待界面；
//   - 持有者已死或 pid 复用：立即接管，不受 TTL 影响；
//   - 残留文件不可读且无法加锁：StartFailed，提示手工清理。
func (m *Manager) TryStart() StartResult {
	if m.lock == nil {
		if m.tryCounter() {
			return StartResult{Verdict: StartOK}
		}
		return StartResult{Verdict: StartAlreadyRunning}
	}
	ok, h, err := m.lock.AcquireWait()
	if ok {
		m.mu.Lock()
		m.instances = 1
		m.mu.Unlock()
		return StartResult{Verdict: StartOK}
	}
	switch {
	case errors.Is(err, ErrLockHeld):
		return StartResult{Verdict: StartAlreadyRunning, Holder: h, Err: err}
	case errors.Is(err, ErrLockUnreadable), errors.Is(err, ErrLockStale):
		return StartResult{Verdict: StartFailed, Holder: h, Err: err}
	default:
		return StartResult{Verdict: StartFailed, Holder: h, Err: err}
	}
}

// Acquire 抢单实例锁，已存在实例时返回 false。
// 保留此方法以兼容旧调用；生产启动路径用 TryStart，能得到"是谁占着"。
func (m *Manager) Acquire() bool {
	if m.lock != nil {
		return m.TryStart().Verdict == StartOK
	}
	return m.tryCounter()
}

func (m *Manager) tryCounter() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.instances > 0 {
		return false
	}
	m.instances = 1
	return true
}

// Release 释放实例锁。
func (m *Manager) Release() error {
	m.mu.Lock()
	m.instances = 0
	l := m.lock
	m.mu.Unlock()
	if l != nil {
		return l.Release()
	}
	return nil
}

// LockLost 报告持有期间锁文件被替换（已不是唯一实例）。
func (m *Manager) LockLost() bool {
	m.mu.Lock()
	l := m.lock
	m.mu.Unlock()
	return l != nil && l.Lost()
}

// BeginDrain 进入退出流程，拒绝新的落盘请求。
func (m *Manager) BeginDrain() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.draining {
		return false
	}
	m.draining = true
	return true
}

// Save 落盘一次状态，退出流程中拒绝写入。
func (m *Manager) Save(s State) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.draining {
		return false
	}
	m.store = append(m.store, s)
	if len(m.store) > 3 {
		m.store = m.store[len(m.store)-3:]
	}
	return true
}

// Latest 取最近一次状态。
func (m *Manager) Latest() (State, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.store) == 0 {
		return State{}, false
	}
	return m.store[len(m.store)-1], true
}
