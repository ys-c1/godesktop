// Package window 管理窗口栈、焦点与布局恢复。
package window

import (
	"sort"

	"godesktop/internal/model"
)

// Manager 管一组窗口。
type Manager struct {
	screen model.Rect
	wins   map[string]*model.Window
	order  []string // 从底到顶
}

// New 建窗口管理器，screen 是可用屏幕区域。
func New(screen model.Rect) *Manager {
	return &Manager{screen: screen, wins: map[string]*model.Window{}}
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
func (m *Manager) Open(w model.Window) model.Window {
	w.Bounds = m.Clamp(w.Bounds)
	w.Visible = true
	if old, ok := m.wins[w.ID]; ok {
		old.Title = w.Title
		old.Kind = w.Kind
		old.Bounds = w.Bounds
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

// Show 只把窗口标记为可见（取消隐藏/最小化的模型层表达），
// 不改变 Z 序、不请求系统前台——"只显示"与"显示并激活"的差别就在这里。
func (m *Manager) Show(id string) error {
	w, ok := m.wins[id]
	if !ok {
		return model.ErrNotFound
	}
	w.Visible = true
	return nil
}

// Visible 报告窗口当前是否可见。
func (m *Manager) Visible(id string) (bool, error) {
	w, ok := m.wins[id]
	if !ok {
		return false, model.ErrNotFound
	}
	return w.Visible, nil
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

// Restore 用快照恢复窗口栈，越界窗口会被夹回屏幕。
func (m *Manager) Restore(snap []model.Window) int {
	restored := 0
	for _, w := range snap {
		if !w.Visible {
			continue
		}
		w.Bounds = m.Clamp(w.Bounds)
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
