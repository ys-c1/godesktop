// Package window 管理窗口栈、焦点与布局恢复。
package window

import (
	"sort"

	"godesktop/internal/model"
)

// ScreenQuerier 实时查询系统屏幕列表。实现方必须每次现查系统，
// 不得缓存——热插拔后屏幕编号和几何都会变。
type ScreenQuerier interface {
	Screens() []model.Screen
}

// staticScreens 把单块固定屏幕包装成查询器，供无多屏信息的调用方使用。
type staticScreens struct{ list []model.Screen }

func (s staticScreens) Screens() []model.Screen { return s.list }

// Manager 管一组窗口。
type Manager struct {
	screen  model.Rect // 主工作区，供 Clamp 兼容旧行为
	screens ScreenQuerier
	wins    map[string]*model.Window
	order   []string // 从底到顶
}

// New 建窗口管理器，screen 是可用屏幕区域。
func New(screen model.Rect) *Manager {
	return &Manager{
		screen:  screen,
		screens: staticScreens{[]model.Screen{{ID: "primary", Bounds: screen, Primary: true}}},
		wins:    map[string]*model.Window{},
	}
}

// NewWithScreens 建窗口管理器，屏幕信息每次实时向 q 查询。
func NewWithScreens(q ScreenQuerier) *Manager {
	m := &Manager{screens: q, wins: map[string]*model.Window{}}
	if list := q.Screens(); len(list) > 0 {
		m.screen = list[0].Bounds
	}
	return m
}

// clampInto 把窗口矩形夹进指定屏幕，保证至少露出标题栏。
func clampInto(r, screen model.Rect) model.Rect {
	const titleBar = 24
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

// Clamp 把窗口矩形夹回屏幕内，保证至少露出标题栏。
func (m *Manager) Clamp(r model.Rect) model.Rect {
	return clampInto(r, m.screen)
}

// clampLive 把窗口矩形夹回它实际所在的屏幕（按中心点判定，取最近的屏），
// 多屏时不能只用主工作区夹，否则副屏窗口会被拽回主屏。
func (m *Manager) clampLive(r model.Rect) model.Rect {
	if scr, ok := m.screenAt(r); ok {
		return clampInto(r, scr.Bounds)
	}
	return m.Clamp(r)
}

// screenAt 返回包含 r 中心点的屏幕；都不包含时返回几何上最近的屏幕。
// 每次都向系统现查，不默认主屏。
func (m *Manager) screenAt(r model.Rect) (model.Screen, bool) {
	list := m.screens.Screens()
	if len(list) == 0 {
		return model.Screen{}, false
	}
	cx, cy := r.X+r.W/2, r.Y+r.H/2
	best, bestD := -1, 0
	for i, s := range list {
		b := s.Bounds
		if cx >= b.X && cx < b.X+b.W && cy >= b.Y && cy < b.Y+b.H {
			return s, true
		}
		dx, dy := 0, 0
		if cx < b.X {
			dx = b.X - cx
		} else if cx >= b.X+b.W {
			dx = cx - b.X - b.W + 1
		}
		if cy < b.Y {
			dy = b.Y - cy
		} else if cy >= b.Y+b.H {
			dy = cy - b.Y - b.H + 1
		}
		if d := dx*dx + dy*dy; best < 0 || d < bestD {
			best, bestD = i, d
		}
	}
	return list[best], true
}

// screenByID 按编号现查屏幕。
func (m *Manager) screenByID(id string) (model.Screen, bool) {
	for _, s := range m.screens.Screens() {
		if s.ID == id {
			return s, true
		}
	}
	return model.Screen{}, false
}

// Snap 把窗口吸附到所在屏并最大化。吸附前的矩形（相对该屏原点）、
// 屏幕编号、状态等完整存入 PreSnap，还原只能依赖这份快照。
func (m *Manager) Snap(id string) error {
	w, ok := m.wins[id]
	if !ok {
		return model.ErrNotFound
	}
	scr, ok := m.screenAt(w.Bounds)
	if !ok {
		return model.ErrNotFound
	}
	if w.PreSnap == nil {
		w.PreSnap = &model.SnapSnapshot{
			Bounds: model.Rect{
				X: w.Bounds.X - scr.Bounds.X,
				Y: w.Bounds.Y - scr.Bounds.Y,
				W: w.Bounds.W,
				H: w.Bounds.H,
			},
			ScreenID:     scr.ID,
			ScreenBounds: scr.Bounds,
			State:        w.State,
			Visible:      w.Visible,
			Z:            w.Z,
		}
	}
	w.Bounds = scr.Bounds
	w.State = model.StateMaximized
	return nil
}

// Unsnap 按吸附前快照还原窗口。屏幕编号实时向系统核对：
// 编号失效（热插拔重编号）时按快照记录的几何匹配，再失效则取
// 几何上最近的屏，任何情况下都不默认主屏。
func (m *Manager) Unsnap(id string) error {
	w, ok := m.wins[id]
	if !ok {
		return model.ErrNotFound
	}
	s := w.PreSnap
	if s == nil {
		return model.ErrNoSnapshot
	}
	base, ok := m.resolveScreen(s)
	if !ok {
		return model.ErrNotFound
	}
	w.Bounds = clampInto(model.Rect{
		X: base.X + s.Bounds.X,
		Y: base.Y + s.Bounds.Y,
		W: s.Bounds.W,
		H: s.Bounds.H,
	}, base)
	w.State = s.State
	w.Visible = s.Visible
	w.PreSnap = nil
	return nil
}

// resolveScreen 把快照里的屏幕编号解析成当前真实的屏幕几何。
func (m *Manager) resolveScreen(s *model.SnapSnapshot) (model.Rect, bool) {
	// 1. 编号现查命中：用该屏当前几何（分辨率和位置可能已变）。
	if scr, ok := m.screenByID(s.ScreenID); ok {
		return scr.Bounds, true
	}
	// 2. 热插拔重编号：按吸附时记录的几何匹配现屏。
	list := m.screens.Screens()
	for _, scr := range list {
		if scr.Bounds == s.ScreenBounds {
			return scr.Bounds, true
		}
	}
	// 3. 屏已拔掉：取离快照全局矩形最近的屏，而不是主屏。
	if len(list) == 0 {
		return model.Rect{}, false
	}
	global := model.Rect{
		X: s.ScreenBounds.X + s.Bounds.X,
		Y: s.ScreenBounds.Y + s.Bounds.Y,
		W: s.Bounds.W,
		H: s.Bounds.H,
	}
	scr, _ := m.screenAt(global)
	return scr.Bounds, true
}

// Open 打开或更新窗口，并置顶。
func (m *Manager) Open(w model.Window) model.Window {
	w.Bounds = m.clampLive(w.Bounds)
	w.Visible = true
	if old, ok := m.wins[w.ID]; ok {
		old.Title = w.Title
		old.Kind = w.Kind
		if old.Bounds != w.Bounds {
			old.PreSnap = nil // 外部改了矩形，旧的吸附前快照作废
		}
		old.Bounds = w.Bounds
		m.raise(w.ID)
		return *old
	}
	if w.State == "" {
		w.State = model.StateNormal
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
		c := *m.wins[id]
		if c.PreSnap != nil {
			s := *c.PreSnap
			c.PreSnap = &s
		}
		out = append(out, c)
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
		w.Bounds = m.clampLive(w.Bounds)
		c := w
		if c.PreSnap != nil {
			s := *c.PreSnap
			c.PreSnap = &s
		}
		m.wins[w.ID] = &c
		m.order = append(m.order, w.ID)
		restored++
	}
	for i, v := range m.order {
		m.wins[v].Z = i
	}
	return restored
}
