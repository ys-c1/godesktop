package window

import (
	"fmt"
	"hash/fnv"
	"sort"
	"strconv"

	"godesktop/internal/model"
)

// TaskbarEdge 表示任务栏贴在显示器的哪条边。
type TaskbarEdge int

const (
	TaskbarBottom TaskbarEdge = iota
	TaskbarTop
	TaskbarLeft
	TaskbarRight
)

// FullscreenMode 区分两种全屏语义，决定全屏矩形取 Bounds 还是 WorkArea。
const (
	// FullscreenExclusive 独占式全屏：覆盖整块屏（含任务栏保留带）。
	FullscreenExclusive = "exclusive"
	// FullscreenBorderless 无边框最大化：只占工作区，不遮任务栏。
	FullscreenBorderless = "borderless"
)

// NewMonitor 构造一块带任务栏保留带的显示器。
//
// bounds 是整块屏幕在虚拟桌面坐标下的矩形；thickness 是任务栏厚度（像素）；
// edge 指定任务栏贴边。thickness<=0 或不合理时退化为“无任务栏”，
// 此时 WorkArea==Bounds、Taskbar 为空。
func NewMonitor(id string, bounds model.Rect, thickness int, edge TaskbarEdge, primary bool) model.Monitor {
	m := model.Monitor{ID: id, Bounds: bounds, Primary: primary}
	if thickness <= 0 || thickness >= bounds.W || thickness >= bounds.H {
		m.WorkArea = bounds
		return m
	}
	switch edge {
	case TaskbarTop:
		m.Taskbar = model.Rect{X: bounds.X, Y: bounds.Y, W: bounds.W, H: thickness}
		m.WorkArea = model.Rect{X: bounds.X, Y: bounds.Y + thickness, W: bounds.W, H: bounds.H - thickness}
	case TaskbarLeft:
		m.Taskbar = model.Rect{X: bounds.X, Y: bounds.Y, W: thickness, H: bounds.H}
		m.WorkArea = model.Rect{X: bounds.X + thickness, Y: bounds.Y, W: bounds.W - thickness, H: bounds.H}
	case TaskbarRight:
		m.Taskbar = model.Rect{X: bounds.X + bounds.W - thickness, Y: bounds.Y, W: thickness, H: bounds.H}
		m.WorkArea = model.Rect{X: bounds.X, Y: bounds.Y, W: bounds.W - thickness, H: bounds.H}
	default: // TaskbarBottom（零值）与未知边都按底部任务栏处理
		m.Taskbar = model.Rect{X: bounds.X, Y: bounds.Y + bounds.H - thickness, W: bounds.W, H: thickness}
		m.WorkArea = model.Rect{X: bounds.X, Y: bounds.Y, W: bounds.W, H: bounds.H - thickness}
	}
	return m
}

// Layout 是当前多显示器拓扑：稳定编号 -> 显示器几何。
// 虚拟桌面中各屏 Bounds 两两不交（允许相邻）。
type Layout struct {
	monitors []model.Monitor
	byID     map[string]model.Monitor
}

// NewLayout 按给定显示器建拓扑，重复 ID 以后者覆盖前者。
func NewLayout(ms ...model.Monitor) *Layout {
	l := &Layout{monitors: append([]model.Monitor(nil), ms...), byID: map[string]model.Monitor{}}
	for _, m := range ms {
		l.byID[m.ID] = m
	}
	return l
}

// All 返回拓扑内全部显示器（副本）。
func (l *Layout) All() []model.Monitor {
	if l == nil {
		return nil
	}
	return append([]model.Monitor(nil), l.monitors...)
}

// Get 按稳定编号取显示器。
func (l *Layout) Get(id string) (model.Monitor, bool) {
	if l == nil || id == "" {
		return model.Monitor{}, false
	}
	m, ok := l.byID[id]
	return m, ok
}

// Primary 返回主显示器；没有标记时退化为第一块。
func (l *Layout) Primary() (model.Monitor, bool) {
	if l == nil || len(l.monitors) == 0 {
		return model.Monitor{}, false
	}
	for _, m := range l.monitors {
		if m.Primary {
			return m, true
		}
	}
	return l.monitors[0], true
}

// AtPoint 报告坐标点落在哪个显示器内。
func (l *Layout) AtPoint(x, y int) (model.Monitor, bool) {
	if l == nil {
		return model.Monitor{}, false
	}
	for _, m := range l.monitors {
		if containsPoint(m.Bounds, x, y) {
			return m, true
		}
	}
	return model.Monitor{}, false
}

// MonitorOfRect 判定矩形当前归属哪块屏：优先矩形中心所在屏，
// 中心落在屏外（跨屏/被夹飞）时取与 Bounds 交集面积最大的屏。
func (l *Layout) MonitorOfRect(r model.Rect) (model.Monitor, bool) {
	if l == nil || len(l.monitors) == 0 {
		return model.Monitor{}, false
	}
	if cx, cy := centerOf(r); r.W > 0 && r.H > 0 {
		if m, ok := l.AtPoint(cx, cy); ok {
			return m, true
		}
	}
	best := l.monitors[0]
	bestArea := -1
	for _, m := range l.monitors {
		if ov, ok := intersectRect(r, m.Bounds); ok {
			if a := areaRect(ov); a > bestArea {
				bestArea = a
				best = m
			}
		}
	}
	if bestArea < 0 {
		return model.Monitor{}, false
	}
	return best, true
}

// Fingerprint 返回拓扑指纹：编号 + Bounds + WorkArea 的确定性哈希。
// 恢复时用它判断“同一块编号的屏”几何是否已变化（改分辨率/缩放/任务栏）。
func (l *Layout) Fingerprint() string {
	if l == nil {
		return ""
	}
	ids := make([]string, 0, len(l.monitors))
	for _, m := range l.monitors {
		ids = append(ids, m.ID)
	}
	sort.Strings(ids)
	h := fnv.New64a()
	for _, id := range ids {
		m := l.byID[id]
		fmt.Fprintf(h, "%s|%d,%d,%d,%d|%d,%d,%d,%d;",
			m.ID, m.Bounds.X, m.Bounds.Y, m.Bounds.W, m.Bounds.H,
			m.WorkArea.X, m.WorkArea.Y, m.WorkArea.W, m.WorkArea.H)
	}
	return strconv.FormatUint(h.Sum64(), 16)
}

// TaskbarOcclusion 是任务栏遮挡的【独立判定入口】。
//
// 判据与矩形恢复/夹取完全不同：这里只问“窗口矩形与该屏任务栏保留带
// Taskbar 是否有面积大于 0 的交集”。返回交集矩形、是否遮挡、遮挡面积。
//
// 必须在恢复出最终矩形后单独调用一次并单独计数，不能在 Clamp/恢复矩形
// 的过程中顺带推断——归属正确、矩形逐值还原也可能压任务栏，反之亦然。
func TaskbarOcclusion(r model.Rect, m model.Monitor) (overlap model.Rect, occluded bool, area int) {
	if m.Taskbar.W <= 0 || m.Taskbar.H <= 0 {
		return model.Rect{}, false, 0
	}
	ov, ok := intersectRect(r, m.Taskbar)
	if !ok {
		return model.Rect{}, false, 0
	}
	return ov, true, areaRect(ov)
}

// TaskbarOcclusionOnLayout 先把矩形归属到具体屏，再做独立任务栏判定。
func TaskbarOcclusionOnLayout(r model.Rect, l *Layout) (model.Monitor, model.Rect, bool, int) {
	m, ok := l.MonitorOfRect(r)
	if !ok {
		return model.Monitor{}, model.Rect{}, false, 0
	}
	ov, occ, area := TaskbarOcclusion(r, m)
	return m, ov, occ, area
}
