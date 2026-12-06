// Package window 管理窗口栈、焦点与布局恢复。
package window

import (
	"sort"

	"godesktop/internal/model"
)

// titleBar 是夹屏时至少要露出的标题栏高度（像素）。
const titleBar = 24

// Manager 管一组窗口。
type Manager struct {
	screen model.Rect
	wins   map[string]*model.Window
	order  []string // 从底到顶
}

// New 建窗口管理器，screen 是当前可用屏幕区域。
func New(screen model.Rect) *Manager {
	return &Manager{screen: screen, wins: map[string]*model.Window{}}
}

// Screen 返回当前屏幕区域。
func (m *Manager) Screen() model.Rect { return m.screen }

// SetScreen 更新当前屏幕区域，用于运行时显示器拓扑变化（如拔掉外接屏）。
func (m *Manager) SetScreen(screen model.Rect) { m.screen = screen }

// Reset 清空窗口栈。恢复流程开始前调用，避免新快照与旧栈叠加。
func (m *Manager) Reset() {
	m.wins = map[string]*model.Window{}
	m.order = nil
}

// Clamp 把窗口矩形夹回屏幕内，保证至少露出标题栏。
// 用于交互打开/移动：允许窗口大部分移出屏幕，只要标题栏仍可点到。
func (m *Manager) Clamp(r model.Rect) model.Rect { return Clamp(r, m.screen) }

// Clamp 按“至少露出标题栏”规则把矩形夹回 screen。
func Clamp(r, screen model.Rect) model.Rect {
	if r.W > screen.W {
		r.W = screen.W
	}
	if r.H > screen.H {
		r.H = screen.H
	}
	if r.X < screen.X {
		r.X = screen.X
	}
	if r.X+r.W > screen.X+screen.W {
		r.X = screen.X + screen.W - r.W
	}
	if r.Y < screen.Y {
		r.Y = screen.Y
	}
	if r.Y+titleBar > screen.Y+screen.H {
		r.Y = screen.Y + screen.H - titleBar
	}
	return r
}

// ClampRestore 是恢复路径上的二次夹屏：把整个窗口完整夹进“当前”屏幕。
// 快照坐标来自保存时的显示器拓扑；外接屏被拔掉后，旧坐标可能落在已不存在的
// 屏幕上，只保证标题栏可见仍会让窗口主体越界，因此恢复时按完整包含夹取。
// 窗口比屏幕大时先把尺寸缩到屏幕大小。
func ClampRestore(r, screen model.Rect) model.Rect {
	if r.W > screen.W {
		r.W = screen.W
	}
	if r.H > screen.H {
		r.H = screen.H
	}
	if r.X < screen.X {
		r.X = screen.X
	}
	if r.Y < screen.Y {
		r.Y = screen.Y
	}
	if r.X+r.W > screen.X+screen.W {
		r.X = screen.X + screen.W - r.W
	}
	if r.Y+r.H > screen.Y+screen.H {
		r.Y = screen.Y + screen.H - r.H
	}
	// 极小屏幕兜底：完整包含放不下时，至少保住标题栏。
	if r.Y+titleBar > screen.Y+screen.H {
		r.Y = screen.Y + screen.H - titleBar
		if r.Y < screen.Y {
			r.Y = screen.Y
		}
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

// Restore 用快照恢复窗口栈。恢复路径对每个窗口按当前屏幕做完整夹屏（二次夹屏），
// 旧拓扑（如已拔掉的外接屏）上的坐标不会再越界。同 ID 记录按更新处理，不重复入栈。
func (m *Manager) Restore(snap []model.Window) int {
	restored := 0
	for _, w := range snap {
		if !w.Visible {
			continue
		}
		w.Bounds = ClampRestore(w.Bounds, m.screen)
		if old, ok := m.wins[w.ID]; ok {
			old.Title = w.Title
			old.Kind = w.Kind
			old.Bounds = w.Bounds
			old.Visible = true
			m.raise(w.ID)
		} else {
			c := w
			c.Z = len(m.order)
			m.wins[w.ID] = &c
			m.order = append(m.order, w.ID)
		}
		restored++
	}
	for i, v := range m.order {
		m.wins[v].Z = i
	}
	return restored
}
