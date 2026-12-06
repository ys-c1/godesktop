// Package window 管理窗口栈、焦点与布局恢复。
package window

import (
	"sort"

	"godesktop/internal/model"
)

// Manager 管一组窗口。
type Manager struct {
	screens []model.Rect // 从主屏到副屏
	active  int          // 当前焦点所在屏，-1 表示无
	wins    map[string]*model.Window
	order   []string // 从底到顶
}

// New 建单屏窗口管理器，screen 是可用屏幕区域。
func New(screen model.Rect) *Manager {
	return NewScreens(screen)
}

// NewScreens 建多屏窗口管理器。screens 的第一块是主屏；为空时按单屏零矩形处理。
func NewScreens(screens ...model.Rect) *Manager {
	cp := make([]model.Rect, 0, len(screens))
	for _, s := range screens {
		if s.W <= 0 || s.H <= 0 {
			continue
		}
		cp = append(cp, s)
	}
	if len(cp) == 0 {
		cp = []model.Rect{{}}
	}
	return &Manager{screens: cp, active: 0, wins: map[string]*model.Window{}}
}

// Primary 返回主屏区域。
func (m *Manager) Primary() model.Rect { return m.screens[0] }

// ActiveScreen 返回当前焦点所在屏及其下标，无屏时 ok 为 false。
func (m *Manager) ActiveScreen() (model.Rect, int, bool) {
	if m.active < 0 || m.active >= len(m.screens) {
		return model.Rect{}, -1, false
	}
	return m.screens[m.active], m.active, true
}

// screenIndexFor 选与 r 重叠面积最大的屏。没有重叠时 ok 为 false，
// 说明窗口原本所在的屏在恢复时已不存在。
func (m *Manager) screenIndexFor(r model.Rect) (int, bool) {
	best, bestArea := -1, 0
	for i, s := range m.screens {
		if area := overlap(r, s); area > bestArea {
			best, bestArea = i, area
		}
	}
	return best, bestArea > 0
}

// nearestScreen 返回离 r 中心最近的一块屏，用于窗口所在屏消失后的兜底。
func (m *Manager) nearestScreen(r model.Rect) model.Rect {
	near, nearDist := m.screens[0], -1
	cx, cy := r.X+r.W/2, r.Y+r.H/2
	for _, s := range m.screens {
		sx, sy := s.X+s.W/2, s.Y+s.H/2
		dx, dy := cx-sx, cy-sy
		d := dx*dx + dy*dy
		if nearDist < 0 || d < nearDist {
			near, nearDist = s, d
		}
	}
	return near
}

func overlap(a, b model.Rect) int {
	x1 := max(a.X, b.X)
	y1 := max(a.Y, b.Y)
	x2 := min(a.X+a.W, b.X+b.W)
	y2 := min(a.Y+a.H, b.Y+b.H)
	if x2 <= x1 || y2 <= y1 {
		return 0
	}
	return (x2 - x1) * (y2 - y1)
}

// Clamp 把窗口矩形夹回它所在的屏内，保证至少露出标题栏。
// 窗口跨屏时以重叠面积最大的屏为准；所在屏已不存在时移到最近的屏。
func (m *Manager) Clamp(r model.Rect) model.Rect {
	idx, ok := m.screenIndexFor(r)
	var s model.Rect
	if ok {
		s = m.screens[idx]
	} else {
		s = m.nearestScreen(r)
	}
	return clampTo(r, s)
}

func clampTo(r, s model.Rect) model.Rect {
	const titleBar = 24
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
	if r.Y+titleBar > s.Y+s.H {
		r.Y = s.Y + s.H - titleBar
	}
	return r
}

// Open 打开或更新窗口，并置顶。
func (m *Manager) Open(w model.Window) model.Window {
	w.Bounds = m.Clamp(w.Bounds)
	w.Visible = true
	m.activate(w.Bounds)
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

// activate 把焦点屏切到与 r 重叠面积最大的屏。
func (m *Manager) activate(r model.Rect) {
	if idx, ok := m.screenIndexFor(r); ok {
		m.active = idx
	}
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
	w, ok := m.wins[id]
	if !ok {
		return "", model.ErrNotFound
	}
	m.raise(id)
	m.activate(w.Bounds)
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

// Restore 用快照恢复窗口栈，越界窗口会被夹回所在屏。
// 回放不依赖快照的传入顺序：内部按 Z 升序批量入栈，避免逐条置顶造成的整体反转。
// 返回恢复的窗口数。
func (m *Manager) Restore(snap []model.Window) int {
	n, _ := m.RestoreWithFocus(snap)
	return n
}

// RestoreWithFocus 同 Restore，并返回最终应聚焦的窗口编号。
// 焦点给原顶层（Z 最大的可见窗口）；该窗口不在原屏时会驱动焦点屏切换，
// 调用方用 ActiveScreen 取实际聚焦的屏。快照为空时返回空串。
func (m *Manager) RestoreWithFocus(snap []model.Window) (int, string) {
	// 只收可见且有编号的窗口，并按 Z 升序排定，忽略传入顺序。
	valid := make([]model.Window, 0, len(snap))
	for _, w := range snap {
		if w.Visible && w.ID != "" {
			valid = append(valid, w)
		}
	}
	sort.SliceStable(valid, func(i, j int) bool { return valid[i].Z < valid[j].Z })
	// 同一编号重复出现时保留 Z 最大的那条，避免栈里出现两个相同 ID。
	last := map[string]int{}
	dedup := make([]model.Window, 0, len(valid))
	for _, w := range valid {
		if i, ok := last[w.ID]; ok {
			dedup[i] = w
			continue
		}
		last[w.ID] = len(dedup)
		dedup = append(dedup, w)
	}
	valid = dedup

	// 批量入栈，不经过 Open，因而不触发逐条 raise。
	for _, w := range valid {
		c := w
		c.Bounds = m.Clamp(c.Bounds)
		if _, ok := m.wins[c.ID]; !ok {
			m.order = append(m.order, c.ID)
		}
		m.wins[c.ID] = &c
	}
	for i, id := range m.order {
		m.wins[id].Z = i
	}

	focus := ""
	if len(valid) > 0 {
		focus = valid[len(valid)-1].ID
		if w, ok := m.wins[focus]; ok {
			m.activate(w.Bounds)
		}
	}
	return len(valid), focus
}
