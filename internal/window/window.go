// Package window 管理窗口栈、焦点与布局恢复。
package window

import (
	"sort"

	"godesktop/internal/model"
)

const (
	titleBar = 24 // 标题栏高度
	minGrabW = 48 // 标题栏水平至少露出这么多像素才够拖动
	minGrabH = 12 // 标题栏垂直至少露出这么多像素才够拖动
)

// Manager 管一组窗口。
type Manager struct {
	screen  model.Rect   // 主屏，兜底摆放用
	screens []model.Rect // 当前拓扑中的全部屏幕，screens[0] 为主屏
	wins    map[string]*model.Window
	order   []string // 从底到顶
}

// New 建窗口管理器，screen 是主屏可用区域。
func New(screen model.Rect) *Manager {
	return &Manager{
		screen:  screen,
		screens: []model.Rect{screen},
		wins:    map[string]*model.Window{},
	}
}

// Clamp 把窗口矩形严格夹回主屏内，保证至少露出标题栏。
// 打开新窗口与恢复快照应改用 place；Clamp 保留给确需落到主屏的调用方。
func (m *Manager) Clamp(r model.Rect) model.Rect {
	return clampTo(r, m.screen)
}

// SetScreens 在显示拓扑变更（如拔掉外接屏）后调用，screens[0] 为主屏。
// 只把因拓扑变化而变得不可达的窗口移回可见区；仍然可达的窗口保持
// 用户摆放的原始坐标，不会被反复夹屏覆盖。返回被移动的窗口数。
func (m *Manager) SetScreens(screens []model.Rect) int {
	if len(screens) == 0 {
		return 0
	}
	m.screens = append([]model.Rect(nil), screens...)
	m.screen = m.screens[0]

	moved := 0
	for _, id := range m.order {
		w := m.wins[id]
		if !w.Visible {
			continue
		}
		if nb := m.place(w.Bounds); nb != w.Bounds {
			w.Bounds = nb
			moved++
		}
	}
	return moved
}

// place 返回窗口应落的矩形：仍然可达就原样保留，否则移回可见区。
func (m *Manager) place(r model.Rect) model.Rect {
	if reachable(r, m.screens) {
		return r
	}
	return clampTo(r, m.target(r))
}

// target 选与窗口重叠面积最大的屏幕，都不重叠时回主屏。
func (m *Manager) target(r model.Rect) model.Rect {
	best := 0
	s := m.screen
	for _, c := range m.screens {
		if a := overlapLen(r.X, r.W, c.X, c.W) * overlapLen(r.Y, r.H, c.Y, c.H); a > best {
			best, s = a, c
		}
	}
	return s
}

// Open 打开或更新窗口，并置顶。已在另一块屏上的窗口保持原位。
func (m *Manager) Open(w model.Window) model.Window {
	w.Bounds = m.place(w.Bounds)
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

// Restore 用快照恢复窗口栈，不可达的窗口会被移回可见区。
func (m *Manager) Restore(snap []model.Window) int {
	restored := 0
	for _, w := range snap {
		if !w.Visible {
			continue
		}
		w.Bounds = m.place(w.Bounds)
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

// reachable 判断窗口是否还有足够露头区域可被抓住：任意屏幕上的
// 重叠区域需同时达到标题栏的抓取宽高下限。
func reachable(r model.Rect, screens []model.Rect) bool {
	barH := r.H
	if barH > titleBar {
		barH = titleBar
	}
	for _, s := range screens {
		if overlapLen(r.X, r.W, s.X, s.W) >= minGrabW &&
			overlapLen(r.Y, barH, s.Y, s.H) >= minGrabH {
			return true
		}
	}
	return false
}

// clampTo 把窗口夹回一块屏幕，保证标题栏顶边与抓取宽度可见。
func clampTo(r model.Rect, s model.Rect) model.Rect {
	if r.W > s.W {
		r.W = s.W
	}
	if r.H > s.H {
		r.H = s.H
	}
	if r.X < s.X {
		r.X = s.X
	}
	if r.X+r.W > s.X+s.W {
		r.X = s.X + s.W - r.W
	}
	if r.Y < s.Y {
		r.Y = s.Y
	}
	barH := r.H
	if barH > titleBar {
		barH = titleBar
	}
	if r.Y+barH > s.Y+s.H {
		r.Y = s.Y + s.H - barH
	}
	return r
}

// overlapLen 返回一维区间 [a, a+la) 与 [b, b+lb) 的重叠长度。
func overlapLen(a, la, b, lb int) int {
	lo, hi := a, a+la
	if b > lo {
		lo = b
	}
	if b+lb < hi {
		hi = b + lb
	}
	if hi <= lo {
		return 0
	}
	return hi - lo
}
