// Package window 管理窗口栈、焦点与布局恢复。
package window

import (
	"sort"

	"godesktop/internal/model"
)

// Manager 管一组窗口。
type Manager struct {
	screen model.Rect
	layout *Layout
	wins   map[string]*model.Window
	order  []string // 从底到顶

	// 全屏往返记录：窗口 ID -> 记录，fsOrder 保留进入顺序。
	fs      map[string]*FullscreenRecord
	fsOrder []string
	fsSeq   int
}

// New 建窗口管理器，screen 是默认（单屏）可用屏幕区域。
// 多屏拓扑用 SetLayout / NewWithLayout 提供。
func New(screen model.Rect) *Manager {
	return &Manager{
		screen: screen,
		layout: NewLayout(NewMonitor("primary", screen, 0, TaskbarBottom, true)),
		wins:   map[string]*model.Window{},
		fs:     map[string]*FullscreenRecord{},
	}
}

// NewWithLayout 用完整多屏拓扑建管理器，旧的单屏 Clamp 基准取主屏 Bounds。
func NewWithLayout(ms ...model.Monitor) *Manager {
	m := New(model.Rect{})
	m.SetLayout(ms)
	if p, ok := m.layout.Primary(); ok {
		m.screen = p.Bounds
	}
	return m
}

// Clamp 把窗口矩形夹回屏幕内，保证至少露出标题栏。
func (m *Manager) Clamp(r model.Rect) model.Rect {
	const titleBar = 24
	if r.W > m.screen.W {
		r.W = m.screen.W
	}
	if r.H > m.screen.H {
		r.H = m.screen.H
	}
	if r.X < m.screen.X {
		r.X = m.screen.X
	}
	if r.X+r.W > m.screen.X+m.screen.W {
		r.X = m.screen.X + m.screen.W - r.W
	}
	if r.Y < m.screen.Y {
		r.Y = m.screen.Y
	}
	if r.Y+titleBar > m.screen.Y+m.screen.H {
		r.Y = m.screen.Y + m.screen.H - titleBar
	}
	return r
}

// Open 打开或更新窗口，并置顶。
// 窗口带稳定 MonitorID 且拓扑中存在时，按【所属屏工作区】夹取；
// 否则走旧的单屏 Clamp（保证既有单屏行为不变）。
func (m *Manager) Open(w model.Window) model.Window {
	if mon, ok := m.layout.Get(w.MonitorID); ok && w.MonitorID != "" {
		w.Bounds = clampInto(w.Bounds, mon.WorkArea)
	} else {
		w.Bounds = m.Clamp(w.Bounds)
	}
	w.Visible = true
	if w.WinState == "" {
		w.WinState = model.WindowStateNormal
	}
	if old, ok := m.wins[w.ID]; ok {
		old.Title = w.Title
		old.Kind = w.Kind
		old.Bounds = w.Bounds
		old.MonitorID = w.MonitorID
		if w.WinState != "" {
			old.WinState = w.WinState
		}
		m.raise(w.ID)
		return *old
	}
	w.Z = len(m.order)
	m.wins[w.ID] = &w
	m.order = append(m.order, w.ID)
	return w
}

func (m *Manager) raise(id string) {
	out := m.order[:0]
	for _, v := range m.order {
		if v != id {
			out = append(out, v)
		}
	}
	m.order = append(out, id)
	for i, v := range m.order {
		m.wins[v].Z = i
	}
}

// Focus 把窗口置顶并返回它的编号。
func (m *Manager) Focus(id string) (string, error) {
	if _, ok := m.wins[id]; !ok {
		return "", model.ErrNotFound
	}
	m.raise(id)
	return id, nil
}

// Close 关闭窗口并从栈中移除。
func (m *Manager) Close(id string) error {
	if _, ok := m.wins[id]; !ok {
		return model.ErrNotFound
	}
	delete(m.wins, id)
	out := m.order[:0]
	for _, v := range m.order {
		if v != id {
			out = append(out, v)
		}
	}
	m.order = out
	for i, v := range m.order {
		m.wins[v].Z = i
	}
	return nil
}

// Top 返回当前最上层窗口，空栈返回空串。
func (m *Manager) Top() string {
	if len(m.order) == 0 {
		return ""
	}
	return m.order[len(m.order)-1]
}

// Snapshot 返回按 Z 升序的窗口快照，用于退出时落盘。
func (m *Manager) Snapshot() []model.Window {
	out := make([]model.Window, 0, len(m.order))
	for _, id := range m.order {
		out = append(out, *m.wins[id])
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Z < out[j].Z })
	return out
}

// Restore 用快照恢复窗口栈。
// 快照窗口带 MonitorID 且该屏仍在拓扑中时，按所属屏工作区夹回
// （屏幕归属与矩形一起还原）；无编号的旧快照走旧的单屏 Clamp。
// 越界窗口会被夹回可显示区域。
func (m *Manager) Restore(snap []model.Window) int {
	restored := 0
	for _, w := range snap {
		if !w.Visible {
			continue
		}
		if mon, ok := m.layout.Get(w.MonitorID); ok && w.MonitorID != "" {
			w.Bounds = clampInto(w.Bounds, mon.WorkArea)
		} else {
			w.Bounds = m.Clamp(w.Bounds)
		}
		if w.WinState == "" {
			w.WinState = model.WindowStateNormal
		}
		c := w
		m.wins[w.ID] = &c
		m.order = append(m.order, w.ID)
		restored++
	}
	for i, v := range m.order {
		m.wins[v].Z = i
	}
	return restored
}
