package window

import (
	"errors"
	"fmt"

	"godesktop/internal/model"
)

// ErrAlreadyFullscreen 表示窗口已在全屏往返记录中。
var ErrAlreadyFullscreen = errors.New("窗口已处于全屏")

// Placement 是“进入全屏之前”单个窗口必须保存的状态集合。
//
// 事故根因是旧实现只落了 Bounds（矩形数值），没有 MonitorID（屏幕归属）。
// 矩形坐标是相对虚拟桌面原点的绝对数，离开所属显示器就失去解释基准，
// 所以屏幕归属与矩形是两个必须同时保存、同时还原的正交维度。
type Placement struct {
	WindowID string `json:"windowId"`
	// MonitorID 窗口全屏前归属显示器的稳定编号（最关键字段，旧版缺失）。
	MonitorID string `json:"monitorId"`
	// Bounds 全屏前的窗口矩形（虚拟桌面坐标），即旧版唯一保存的东西。
	Bounds model.Rect `json:"bounds"`
	// WinState 全屏前的布局状态（normal/maximized），退出后按此恢复语义。
	WinState string `json:"winState"`
	// Z 与 Focused 保存全屏前的栈序/焦点，供“切换键回来”后恢复层级。
	Z       int  `json:"z"`
	Focused bool `json:"focused"`
	// MonitorBounds / MonitorWork 是保存那一刻所属屏的整屏与工作区几何，
	// 让落盘状态自描述；配合 LayoutFP 可在恢复时识别改分辨率/改任务栏。
	MonitorBounds model.Rect `json:"monitorBounds"`
	MonitorWork   model.Rect `json:"monitorWorkArea"`
	// LayoutFP 保存时的多屏拓扑指纹。
	LayoutFP string `json:"layoutFingerprint"`
}

// FullscreenRecord 是一次完整“全屏 -> 切换 -> 退出回来”往返的状态集合。
// 除全屏前 Placement 外，还要记清全屏实际落在哪块屏（多屏场景下
// 全屏目标屏与窗口归属屏理论上可能不同）以及施加的全屏矩形与模式。
type FullscreenRecord struct {
	Seq               int        `json:"seq"`
	Before            Placement  `json:"before"`
	FullscreenMonitor string     `json:"fullscreenMonitorId"`
	FullscreenBounds  model.Rect `json:"fullscreenBounds"`
	Mode              string     `json:"mode"`
}

// RestoreOutcome 是一次退出全屏还原的结果，同时携带两套独立判据的结论：
// 归属/矩形判据看 OwnershipOK/RectRestored；任务栏判据看 TaskbarOccluded。
type RestoreOutcome struct {
	WindowID string `json:"windowId"`
	// 归属与矩形（第一套判据）
	SavedMonitorID  string     `json:"savedMonitorId"`
	TargetMonitorID string     `json:"targetMonitorId"`
	Bounds          model.Rect `json:"bounds"`
	MonitorFound    bool       `json:"monitorFound"`   // 保存的编号屏当前拓扑中是否存在
	LayoutChanged   bool       `json:"layoutChanged"`  // 同编号屏几何是否已变
	FellBack        bool       `json:"fellBack"`       // 原屏丢失，显式回退到别的屏
	OwnershipOK     bool       `json:"ownershipOk"`    // 还原屏 == 保存屏
	RectRestored    bool       `json:"rectRestored"`   // 最终矩形与保存的 Pre.Bounds 逐值相等
	AdjustedToWork  bool       `json:"adjustedToWork"` // 是否为进入工作区做过夹取
	// 任务栏遮挡（第二套判据，独立调用 TaskbarOcclusion 得到）
	TaskbarOccluded    bool       `json:"taskbarOccluded"`
	TaskbarOverlap     model.Rect `json:"taskbarOverlap"`
	TaskbarOverlapArea int        `json:"taskbarOverlapArea"`
}

// SetLayout 替换当前显示器拓扑（启动枚举、热插拔、分辨率/缩放变化时调用）。
func (m *Manager) SetLayout(ms []model.Monitor) *Layout {
	m.layout = NewLayout(ms...)
	if p, ok := m.layout.Primary(); ok && (m.screen.W == 0 || m.screen.H == 0) {
		m.screen = p.Bounds
	}
	return m.layout
}

// Layout 返回当前多屏拓扑（New 也会带一个单屏默认布局，永不返回 nil）。
func (m *Manager) Layout() *Layout { return m.layout }

// EnterFullscreen 保存全屏前状态并把窗口切到指定显示器全屏。
//
// fsMonitorID 为空时，按窗口当前记录的 MonitorID / 矩形归属解析所在屏；
// mode 取 FullscreenExclusive（默认，覆盖任务栏）或 FullscreenBorderless
// （占工作区）。同一窗口重复进入是幂等的：已存在往返记录时直接返回旧记录，
// 绝不能用全屏矩形覆盖“全屏前”状态。
func (m *Manager) EnterFullscreen(id, fsMonitorID, mode string) (*FullscreenRecord, error) {
	w, ok := m.wins[id]
	if !ok {
		return nil, model.ErrNotFound
	}
	if rec, ok := m.fs[id]; ok {
		return rec, nil
	}
	if mode == "" {
		mode = FullscreenExclusive
	}

	home, homeID := m.resolveHomeMonitor(w)

	target := home
	targetID := homeID
	if fsMonitorID != "" {
		t, ok := m.layout.Get(fsMonitorID)
		if !ok {
			return nil, fmt.Errorf("%w: 全屏目标显示器 %q 不存在", model.ErrNotFound, fsMonitorID)
		}
		target = t
		targetID = t.ID
	}

	var fsBounds model.Rect
	switch mode {
	case FullscreenExclusive:
		fsBounds = target.Bounds
	case FullscreenBorderless:
		fsBounds = target.WorkArea
	default:
		return nil, fmt.Errorf("%w: 未知全屏模式 %q", model.ErrBadOption, mode)
	}

	m.fsSeq++
	rec := &FullscreenRecord{
		Seq: m.fsSeq,
		Before: Placement{
			WindowID:      id,
			MonitorID:     homeID,
			Bounds:        w.Bounds,
			WinState:      orDefault(w.WinState, model.WindowStateNormal),
			Z:             w.Z,
			Focused:       m.Top() == id,
			MonitorBounds: home.Bounds,
			MonitorWork:   home.WorkArea,
			LayoutFP:      m.layout.Fingerprint(),
		},
		FullscreenMonitor: targetID,
		FullscreenBounds:  fsBounds,
		Mode:              mode,
	}
	m.fs[id] = rec
	m.fsOrder = append(m.fsOrder, id)

	w.WinState = model.WindowStateFullscreen
	w.MonitorID = targetID
	w.Bounds = fsBounds
	return rec, nil
}

// ExitFullscreen 按记录把窗口还原到【同一块屏】与原矩形，
// 然后单独做一次任务栏遮挡判定并返回两套结论。
func (m *Manager) ExitFullscreen(id string) (RestoreOutcome, error) {
	rec, ok := m.fs[id]
	if !ok {
		return RestoreOutcome{}, model.ErrNotFound
	}
	out := m.restoreRecord(rec)

	if w, ok := m.wins[id]; ok {
		w.Bounds = out.Bounds
		w.MonitorID = out.TargetMonitorID
		w.WinState = orDefault(rec.Before.WinState, model.WindowStateNormal)
	}
	m.deleteRecord(id)
	return out, nil
}

// ExitAllFullscreen 按记录顺序还原全部全屏窗口。
func (m *Manager) ExitAllFullscreen() []RestoreOutcome {
	ids := append([]string(nil), m.fsOrder...)
	outs := make([]RestoreOutcome, 0, len(ids))
	for _, id := range ids {
		if _, ok := m.fs[id]; !ok {
			continue
		}
		out, err := m.ExitFullscreen(id)
		if err == nil {
			outs = append(outs, out)
		}
	}
	return outs
}

// FullscreenRecord 返回某窗口的往返记录（用于落盘/审计）。
func (m *Manager) FullscreenRecord(id string) (*FullscreenRecord, bool) {
	rec, ok := m.fs[id]
	return rec, ok
}

// FullscreenRecords 返回全部未完成的往返记录（按进入顺序）。
func (m *Manager) FullscreenRecords() []FullscreenRecord {
	out := make([]FullscreenRecord, 0, len(m.fsOrder))
	for _, id := range m.fsOrder {
		if rec, ok := m.fs[id]; ok {
			out = append(out, *rec)
		}
	}
	return out
}

// LoadFullscreenRecords 从落盘状态恢复往返记录（进程重启后与窗口快照配合使用）。
// 已存在的同 ID 记录不覆盖。
func (m *Manager) LoadFullscreenRecords(recs []FullscreenRecord) {
	for i := range recs {
		rec := recs[i]
		if _, exists := m.fs[rec.Before.WindowID]; exists {
			continue
		}
		m.fs[rec.Before.WindowID] = &rec
		m.fsOrder = append(m.fsOrder, rec.Before.WindowID)
		if rec.Seq > m.fsSeq {
			m.fsSeq = rec.Seq
		}
	}
}

// restoreRecord 实现核心还原策略，不修改 Manager 窗口状态（由调用方写回）。
func (m *Manager) restoreRecord(rec *FullscreenRecord) RestoreOutcome {
	pre := rec.Before
	out := RestoreOutcome{
		WindowID:       pre.WindowID,
		SavedMonitorID: pre.MonitorID,
		Bounds:         pre.Bounds,
	}

	mon, found := m.layout.Get(pre.MonitorID)
	out.MonitorFound = found

	var target model.Monitor
	switch {
	case found:
		target = mon
		out.TargetMonitorID = mon.ID
		out.OwnershipOK = true // 只要编号屏还在，就还原到同一块屏
		if mon.Bounds != pre.MonitorBounds || mon.WorkArea != pre.MonitorWork {
			out.LayoutChanged = true
		}
	default:
		// 原屏已热插拔消失：唯一允许的跨屏移动在这里显式发生，
		// 优先主屏，否则选与保存屏几何中心最近的屏。
		target = m.fallbackMonitor(pre)
		out.TargetMonitorID = target.ID
		out.FellBack = true
		out.OwnershipOK = false
	}

	r := pre.Bounds
	switch {
	case out.FellBack:
		// 原屏丢失、换到另一块屏：坐标基准变了，一律夹入目标工作区。
		r = clampInto(r, target.WorkArea)
		out.AdjustedToWork = true
	case !withinRect(r, target.WorkArea):
		// 同编号屏（几何可能已变）但保存矩形越出目标工作区：
		// 夹取修正并标记；若矩形仍落在新工作区内（如分辨率变大），
		// 则逐值还原，只保留 LayoutChanged 标记。
		r = clampInto(r, target.WorkArea)
		out.AdjustedToWork = true
	}
	out.Bounds = r
	out.RectRestored = r == pre.Bounds

	// 第二套判据：任务栏遮挡，独立判定一次。
	ov, occluded, area := TaskbarOcclusion(r, target)
	out.TaskbarOverlap = ov
	out.TaskbarOccluded = occluded
	out.TaskbarOverlapArea = area
	return out
}

// resolveHomeMonitor 确定窗口全屏前归属屏：优先窗口自带稳定编号，
// 其次按矩形在当前拓扑中归属，最后回退主屏。
func (m *Manager) resolveHomeMonitor(w *model.Window) (model.Monitor, string) {
	if w.MonitorID != "" {
		if mon, ok := m.layout.Get(w.MonitorID); ok {
			return mon, mon.ID
		}
	}
	if mon, ok := m.layout.MonitorOfRect(w.Bounds); ok {
		return mon, mon.ID
	}
	if p, ok := m.layout.Primary(); ok {
		return p, p.ID
	}
	return model.Monitor{ID: "primary", Bounds: m.screen, WorkArea: m.screen}, "primary"
}

// fallbackMonitor 在保存的编号屏不存在时选择替代屏：主屏优先，
// 否则取与保存几何中心距离最近的屏。
func (m *Manager) fallbackMonitor(pre Placement) model.Monitor {
	if p, ok := m.layout.Primary(); ok && p.ID != pre.MonitorID {
		return p
	}
	savedCX, savedCY := centerOf(pre.MonitorBounds)
	best, bestDist := model.Monitor{}, -1<<30
	for _, mon := range m.layout.All() {
		cx, cy := centerOf(mon.Bounds)
		d := (cx-savedCX)*(cx-savedCX) + (cy-savedCY)*(cy-savedCY)
		if bestDist < 0 || d < bestDist {
			bestDist, best = d, mon
		}
	}
	if best.ID == "" {
		return model.Monitor{ID: "primary", Bounds: m.screen, WorkArea: m.screen}
	}
	return best
}

func (m *Manager) deleteRecord(id string) {
	delete(m.fs, id)
	out := m.fsOrder[:0]
	for _, v := range m.fsOrder {
		if v != id {
			out = append(out, v)
		}
	}
	m.fsOrder = out
}

func orDefault(s, def string) string {
	if s == "" {
		return def
	}
	return s
}
