// Package lifecycle 管单实例、退出排空与状态落盘。
//
// 退出顺序不变式：最后一次落盘必须先于排空位生效（happens-before）。
// 见 Shutdown。排空期写入策略（拒绝 / 阻塞 / 入队）尚未评审，当前实现为拒绝。
package lifecycle

import (
	"errors"
	"sync"

	"godesktop/internal/model"
)

// ErrDraining 表示已进入退出排空，本次写入未被接受。
var ErrDraining = errors.New("退出排空中，拒绝写入")

// State 是退出时要落盘的状态。
type State struct {
	Windows []model.Window
	LastMsg string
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
//
// 注意：调用方不得在最终 Save 之前先调用本方法，否则最后一次状态会被拒绝、
// 造成数据丢失。正常退出应使用 Shutdown，由它保证先落盘后排空。
func (m *Manager) BeginDrain() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.draining {
		return false
	}
	m.draining = true
	return true
}

// Shutdown 执行退出序列：先落盘 final，再置排空位，两步在同一把锁内完成，
// 因此不可能出现“排空位已生效而 final 尚未落盘”的窗口。返回 final 的落盘结果。
// 重复调用时 final 不再写入，直接返回 ErrDraining。
func (m *Manager) Shutdown(final State) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.draining {
		return ErrDraining
	}
	m.store = append(m.store, final)
	if len(m.store) > 3 {
		m.store = m.store[len(m.store)-3:]
	}
	m.draining = true
	return nil
}

// Save 落盘一次状态，退出流程中拒绝写入并返回 ErrDraining。
func (m *Manager) Save(s State) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.draining {
		return ErrDraining
	}
	m.store = append(m.store, s)
	if len(m.store) > 3 {
		m.store = m.store[len(m.store)-3:]
	}
	return nil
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
