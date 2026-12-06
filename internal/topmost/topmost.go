// Package topmost 管窗口置顶与全屏互斥：前台进入全屏时临时让位，退出后自动恢复。
//
// 置顶窗口在独占全屏下会挡住游戏，因此进入全屏时必须按前台状态临时取消置顶；
// 退出全屏后按原置顶集合自动恢复，不需要用户再点一次。
// 独占全屏（ExclusiveFullscreen）与无边框窗口化（BorderlessFullscreen）行为不同，统计分开记账。
package topmost

import (
	"sort"

	"godesktop/internal/model"
)

// Mode 是前台窗口的呈现方式。
type Mode int

const (
	// Windowed 普通窗口化，不与置顶互斥，不触发让位。
	Windowed Mode = iota
	// BorderlessFullscreen 无边框全屏，窗口仍在桌面合成器里，偶发遮挡。
	BorderlessFullscreen
	// ExclusiveFullscreen 独占全屏，显示模式被接管，置顶窗口必让位。
	ExclusiveFullscreen
)

// IsFullscreen 报告该模式是否属于全屏（需要让位）。
func (m Mode) IsFullscreen() bool {
	return m == BorderlessFullscreen || m == ExclusiveFullscreen
}

// String 返回模式的中文名，用于报告与日志。
func (m Mode) String() string {
	switch m {
	case ExclusiveFullscreen:
		return "独占全屏"
	case BorderlessFullscreen:
		return "无边框全屏"
	default:
		return "普通窗口化"
	}
}

// Finder 按编号取窗口，由窗口栈实现，避免与 window 包形成循环依赖。
type Finder interface {
	Get(id string) (model.Window, bool)
}

// ModeStats 是一种呈现方式的累计统计。
type ModeStats struct {
	Entries          int     // 进入全屏次数
	Yielded          int     // 实际触发让位的次数
	YieldedWindows   int     // 累计让位窗口数
	RecoveredWindows int     // 成功恢复置顶的窗口数
	RecoverFailures  int     // 恢复置顶失败次数
	MaxOcclusion     float64 // 让位前观测到的最大遮挡占比
}

// Manager 管置顶集合、全屏让位与恢复。
type Manager struct {
	finder Finder

	// sticky 是用户显式置顶的窗口集合，让位期间也保留，作为恢复依据。
	sticky map[string]bool
	// yielded 是当前因全屏而被临时取消置顶的窗口集合。
	yielded map[string]bool

	active bool
	mode   Mode

	stats map[Mode]*ModeStats
}

// New 建置顶管理器，finder 用于让位/恢复时核对窗口是否仍存在且可见。
func New(finder Finder) (*Manager, error) {
	if finder == nil {
		return nil, model.ErrBadOption
	}
	return &Manager{
		finder:  finder,
		sticky:  map[string]bool{},
		yielded: map[string]bool{},
		stats: map[Mode]*ModeStats{
			Windowed:             {},
			BorderlessFullscreen: {},
			ExclusiveFullscreen:  {},
		},
	}, nil
}

// Pin 显式置顶一个窗口。
func (m *Manager) Pin(id string) {
	m.sticky[id] = true
}

// Unpin 取消置顶；若该窗口正在让位，同步清掉待恢复标记。
func (m *Manager) Unpin(id string) {
	delete(m.sticky, id)
	delete(m.yielded, id)
}

// Sticky 返回用户置顶集合的快照，顺序稳定，便于测试与报告。
func (m *Manager) Sticky() []string {
	out := make([]string, 0, len(m.sticky))
	for id := range m.sticky {
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}

// MustYield 列出在给定前台模式下必须让位的窗口集合。
// 只有全屏模式才与置顶互斥；普通窗口化返回空集。
// 窗口已关闭或不可见的不纳入，顺序稳定。
func (m *Manager) MustYield(mode Mode) []string {
	if !mode.IsFullscreen() {
		return nil
	}
	out := make([]string, 0, len(m.sticky))
	for id := range m.sticky {
		if m.live(id) {
			out = append(out, id)
		}
	}
	sort.Strings(out)
	return out
}

// OnForeground 按前台呈现方式处理一次前台变化。
// 进入全屏：记录让位前遮挡占比，对必须让位的窗口临时取消置顶。
// 普通窗口化：与置顶不互斥，不动置顶集合。
// 全屏中重复上报同一模式视为幂等，不重复计数。
func (m *Manager) OnForeground(mode Mode, foreground model.Rect) error {
	if mode < Windowed || mode > ExclusiveFullscreen {
		return model.ErrBadOption
	}
	st := m.stats[mode]

	if mode == Windowed {
		return nil
	}

	if m.active && m.mode == mode {
		return nil // 幂等：同一全屏会话的重复上报
	}

	need := m.MustYield(mode)
	bounds := make([]model.Rect, 0, len(need))
	for _, id := range need {
		if w, ok := m.finder.Get(id); ok {
			bounds = append(bounds, w.Bounds)
		}
	}
	if occ := Occlusion(foreground, bounds); occ > st.MaxOcclusion {
		st.MaxOcclusion = occ
	}

	st.Entries++
	if len(need) > 0 {
		st.Yielded++
		st.YieldedWindows += len(need)
	}
	for _, id := range need {
		m.yielded[id] = true
	}
	m.active = true
	m.mode = mode
	return nil
}

// OnExit 退出全屏，把仍在置顶集合里、且窗口仍存在可见的窗口自动恢复置顶。
// 恢复失败（窗口已关闭或不可见）计入失败次数，不让用户再点一次。
// 未处于全屏时调用返回 false。
func (m *Manager) OnExit() bool {
	if !m.active {
		return false
	}
	st := m.stats[m.mode]
	for id := range m.yielded {
		if m.sticky[id] && m.live(id) {
			st.RecoveredWindows++
		} else {
			st.RecoverFailures++
		}
		delete(m.yielded, id)
	}
	m.active = false
	m.mode = Windowed
	return true
}

// EffectiveTopmost 报告窗口当前是否生效置顶：用户置顶且未在让位中。
func (m *Manager) EffectiveTopmost(id string) bool {
	return m.sticky[id] && !m.yielded[id]
}

// Yielded 返回当前正在让位的窗口集合快照，顺序稳定。
func (m *Manager) Yielded() []string {
	out := make([]string, 0, len(m.yielded))
	for id := range m.yielded {
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}

// Active 报告当前是否处于全屏让位会话。
func (m *Manager) Active() bool { return m.active }

// Stats 返回某模式的累计统计副本。
func (m *Manager) Stats(mode Mode) ModeStats {
	return *m.stats[mode]
}

// RestoreFailures 返回所有模式累计的恢复置顶失败次数。
func (m *Manager) RestoreFailures() int {
	n := 0
	for _, st := range m.stats {
		n += st.RecoverFailures
	}
	return n
}

// live 核对窗口仍存在且可见，让位与恢复都以它为准。
func (m *Manager) live(id string) bool {
	w, ok := m.finder.Get(id)
	return ok && w.Visible
}

// intersect 求两个矩形的交叠矩形，不相交时 ok 为 false。
func intersect(a, b model.Rect) (model.Rect, bool) {
	x1 := max(a.X, b.X)
	y1 := max(a.Y, b.Y)
	x2 := min(a.X+a.W, b.X+b.W)
	y2 := min(a.Y+a.H, b.Y+b.H)
	if x2 <= x1 || y2 <= y1 {
		return model.Rect{}, false
	}
	return model.Rect{X: x1, Y: y1, W: x2 - x1, H: y2 - y1}, true
}

// Occlusion 计算 windows 各矩形在 target 上的交并面积占 target 面积的比例。
// 用坐标压缩求并集，多个窗口重叠部分只计一次；target 面积为 0 时返回 0。
func Occlusion(target model.Rect, windows []model.Rect) float64 {
	targetArea := target.W * target.H
	if targetArea <= 0 {
		return 0
	}
	xs := map[int]bool{target.X: true, target.X + target.W: true}
	ys := map[int]bool{target.Y: true, target.Y + target.H: true}
	clipped := make([]model.Rect, 0, len(windows))
	for _, w := range windows {
		r, ok := intersect(target, w)
		if !ok {
			continue
		}
		clipped = append(clipped, r)
		xs[r.X] = true
		xs[r.X+r.W] = true
		ys[r.Y] = true
		ys[r.Y+r.H] = true
	}
	if len(clipped) == 0 {
		return 0
	}
	xsL := sortedKeys(xs)
	ysL := sortedKeys(ys)
	covered := 0
	for i := 0; i+1 < len(xsL); i++ {
		for j := 0; j+1 < len(ysL); j++ {
			cell := model.Rect{X: xsL[i], Y: ysL[j], W: xsL[i+1] - xsL[i], H: ysL[j+1] - ysL[j]}
			for _, r := range clipped {
				if _, ok := intersect(cell, r); ok {
					covered += cell.W * cell.H
					break
				}
			}
		}
	}
	return float64(covered) / float64(targetArea)
}

func sortedKeys(set map[int]bool) []int {
	out := make([]int, 0, len(set))
	for k := range set {
		out = append(out, k)
	}
	sort.Ints(out)
	return out
}
