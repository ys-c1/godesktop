// Package lifecycle 管单实例、退出排空与状态落盘。
package lifecycle

import (
	"sync"

	"godesktop/internal/model"
	"godesktop/internal/window"
)

// State 是退出时要落盘的状态。
//
// Windows 是窗口栈快照（含每窗 MonitorID）；Monitors 是本次会话的
// 显示器拓扑；Fullscreen 是尚未退出的全屏往返记录——三者合起来就是
// 全屏前后必须保存的状态集合，缺 MonitorID/Fullscreen 记录就会复现
// “恢复跑到别的屏、遮住任务栏”的事故。
type State struct {
	Windows    []model.Window
	Monitors   []model.Monitor
	Fullscreen []window.FullscreenRecord
	LastMsg    string
}

// Manager 管进程生命周期。
type Manager struct {
	mu        sync.Mutex
	instances int
	draining  bool
	store     []State
}

// New 建管理器。
func New() *Manager { return &Manager{} }

// Acquire 抢单实例锁，已存在实例时返回 false。
func (m *Manager) Acquire() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.instances > 0 {
		return false
	}
	m.instances = 1
	return true
}

// Release 释放实例锁。
func (m *Manager) Release() {
	m.mu.Lock()
	m.instances = 0
	m.mu.Unlock()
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
