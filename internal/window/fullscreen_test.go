package window

import (
	"testing"

	"godesktop/internal/model"
)

// dualLayout 是测试用双屏拓扑：主屏 1080p 带 40px 底任务栏，
// 右屏 1080p 同样带任务栏。
func dualLayout() []model.Monitor {
	return BenchLayouts()[0].Monitors
}

// TestEnterExitFullscreenRestoresSameMonitorAndRect 验证核心修复：
// 全屏前保存的状态同时包含显示器编号与矩形，退出按同一块屏逐值还原。
func TestEnterExitFullscreenRestoresSameMonitorAndRect(t *testing.T) {
	m := NewWithLayout(dualLayout()...)
	pre := model.Rect{X: 2200, Y: 120, W: 800, H: 600} // 完全位于 mon-right 工作区
	m.wins["w"] = &model.Window{ID: "w", Visible: true, Z: 0, Bounds: pre,
		MonitorID: "mon-right", WinState: model.WindowStateNormal}
	m.order = []string{"w"}

	rec, err := m.EnterFullscreen("w", "mon-right", FullscreenExclusive)
	if err != nil {
		t.Fatalf("进入全屏失败：%v", err)
	}
	if rec.Before.MonitorID != "mon-right" {
		t.Fatalf("全屏前必须保存归属屏编号，实为 %q", rec.Before.MonitorID)
	}
	if rec.FullscreenMonitor != "mon-right" {
		t.Fatalf("必须记清全屏所在屏，实为 %q", rec.FullscreenMonitor)
	}
	if rec.Before.Bounds != pre {
		t.Fatalf("必须保存全屏前矩形，实为 %+v", rec.Before.Bounds)
	}
	wantFS := model.Rect{X: 1920, Y: 0, W: 1920, H: 1080}
	if got := m.wins["w"].Bounds; got != wantFS {
		t.Fatalf("独占全屏应铺到整屏 Bounds，实为 %+v", got)
	}
	if _, ok := m.FullscreenRecord("w"); !ok {
		t.Fatal("全屏期间应能取到往返记录")
	}

	out, err := m.ExitFullscreen("w")
	if err != nil {
		t.Fatalf("退出全屏失败：%v", err)
	}
	if !out.OwnershipOK || out.TargetMonitorID != "mon-right" {
		t.Fatalf("应还原到同一块屏 mon-right，实为 %+v", out)
	}
	if !out.RectRestored || out.Bounds != pre {
		t.Fatalf("应逐值还原全屏前矩形 %+v，实为 %+v（%+v）", pre, out.Bounds, out)
	}
	if out.AdjustedToWork {
		t.Fatal("合法放置不应触发工作区修正")
	}
	if out.TaskbarOccluded || out.TaskbarOverlapArea != 0 {
		t.Fatalf("还原后不应遮挡任务栏，实为 %+v", out)
	}
	if got := m.wins["w"].Bounds; got != pre {
		t.Fatalf("窗口写回矩形应为 %+v，实为 %+v", pre, got)
	}
	if m.wins["w"].MonitorID != "mon-right" || m.wins["w"].WinState != model.WindowStateNormal {
		t.Fatalf("窗口归属/状态应写回，实为 monitor=%q state=%q", m.wins["w"].MonitorID, m.wins["w"].WinState)
	}
	if _, ok := m.FullscreenRecord("w"); ok {
		t.Fatal("退出后往返记录应清除")
	}
}

// TestFullscreenOnOtherMonitorKeepsHomeOwnership 验证多屏场景下
// “全屏目标屏”和“全屏前归属屏”是两个都要保存的编号，退出按归属屏还原。
func TestFullscreenOnOtherMonitorKeepsHomeOwnership(t *testing.T) {
	m := NewWithLayout(dualLayout()...)
	pre := model.Rect{X: 120, Y: 120, W: 900, H: 640} // 主屏工作区内
	m.wins["w"] = &model.Window{ID: "w", Visible: true, Z: 0, Bounds: pre,
		MonitorID: "mon-primary", WinState: model.WindowStateNormal}
	m.order = []string{"w"}

	rec, err := m.EnterFullscreen("w", "mon-right", FullscreenExclusive)
	if err != nil {
		t.Fatal(err)
	}
	if rec.Before.MonitorID != "mon-primary" || rec.FullscreenMonitor != "mon-right" {
		t.Fatalf("两条屏幕编号都要保存：before=%q fs=%q", rec.Before.MonitorID, rec.FullscreenMonitor)
	}
	out, err := m.ExitFullscreen("w")
	if err != nil {
		t.Fatal(err)
	}
	if out.TargetMonitorID != "mon-primary" || !out.OwnershipOK || out.Bounds != pre {
		t.Fatalf("退出必须回到全屏前归属主屏与原矩形，实为 %+v", out)
	}
}

// TestTaskbarOcclusionCriterionIndependent 直接锁定任务栏判据：
// 只认“与 Taskbar 保留带有无面积交”，与归属/矩形恢复无关。
func TestTaskbarOcclusionCriterionIndependent(t *testing.T) {
	mon := NewMonitor("p", model.Rect{X: 0, Y: 0, W: 1920, H: 1080}, 40, TaskbarBottom, true)
	if mon.Taskbar != (model.Rect{X: 0, Y: 1040, W: 1920, H: 40}) {
		t.Fatalf("任务栏带构造错误：%+v", mon.Taskbar)
	}

	// 完整盖住任务栏
	if _, occ, area := TaskbarOcclusion(model.Rect{X: 0, Y: 1000, W: 1920, H: 80}, mon); !occ || area != 1920*40 {
		t.Fatalf("应判定遮挡且面积为整带，occ=%v area=%d", occ, area)
	}
	// 只压 24px 标题条（旧 Clamp 把标题栏停在底边的典型产物）
	ov, occ, area := TaskbarOcclusion(model.Rect{X: 100, Y: 1056, W: 400, H: 300}, mon)
	if !occ || area != 400*24 || ov != (model.Rect{X: 100, Y: 1056, W: 400, H: 24}) {
		t.Fatalf("24px 压带应独立判出：ov=%+v occ=%v area=%d", ov, occ, area)
	}
	// 完全在工作区内：不遮挡，即使窗口归属正确、矩形逐值还原
	if _, occ, area := TaskbarOcclusion(model.Rect{X: 100, Y: 100, W: 800, H: 600}, mon); occ || area != 0 {
		t.Fatalf("工作区内窗口不应遮任务栏：occ=%v area=%d", occ, area)
	}
	// 无任务栏信息的屏：判据安全返回 false
	bare := model.Monitor{ID: "bare", Bounds: mon.Bounds, WorkArea: mon.Bounds}
	if _, occ, _ := TaskbarOcclusion(model.Rect{X: 0, Y: 0, W: 1920, H: 1080}, bare); occ {
		t.Fatal("无 Taskbar 矩形时不应误判")
	}
}

// TestOwnershipAndTaskbarMetricsAreDistinct 用规范语料证明两套指标不等价：
// 28 例归属错误中只有 8 例同时遮任务栏；存在“位置错但任务栏不遮”的会话。
func TestOwnershipAndTaskbarMetricsAreDistinct(t *testing.T) {
	rep := RunCanonicalBench()
	var v0, v2 *VariantStats
	for i := range rep.Variants {
		switch rep.Variants[i].Variant {
		case VariantRectOnly:
			v0 = &rep.Variants[i]
		case VariantFullState:
			v2 = &rep.Variants[i]
		}
	}
	if v0 == nil || v2 == nil {
		t.Fatal("基准缺少关键变体")
	}
	if v0.OwnershipErrors != 28 || v0.OwnershipErrorRate != 0.28 {
		t.Fatalf("旧版无编号位置错误应为 28/100=28%%，实为 %d (%.1f%%)", v0.OwnershipErrors, v0.OwnershipErrorRate*100)
	}
	if v0.TaskbarOcclusions != 8 || v0.TaskbarOcclusionRate != 0.08 {
		t.Fatalf("旧版任务栏遮挡（独立判据）应为 8/100=8%%，实为 %d (%.1f%%)", v0.TaskbarOcclusions, v0.TaskbarOcclusionRate*100)
	}
	if v2.OwnershipErrors != 0 || v2.TaskbarOcclusions != 0 || v2.RectMismatches != 0 {
		t.Fatalf("完整状态版应全零，实为 %+v", *v2)
	}

	posErr := 0
	both := 0
	for _, r := range rep.Rows {
		if r.Variant != VariantRectOnly {
			continue
		}
		if r.PositionError {
			posErr++
		}
		if r.PositionError && r.TaskbarOccluded {
			both++
		}
	}
	if posErr != 28 || both != 8 {
		t.Fatalf("行级计数异常：位置错=%d 且遮任务栏=%d", posErr, both)
	}
	if posErr-both == 0 {
		t.Fatal("应存在位置错误但不遮任务栏的用例，证明两判据不可互相替代")
	}
}

// TestMissingPreRectOccludesTaskbar 核对状态缺失消融：
// 没存全屏前矩形时，恢复只能用全屏矩形，必然覆盖任务栏带。
func TestMissingPreRectOccludesTaskbar(t *testing.T) {
	rep := RunCanonicalBench()
	for _, st := range rep.Variants {
		if st.Variant != VariantNoPreRect {
			continue
		}
		if st.RectMismatches != 100 || st.RectMismatchRate != 1 {
			t.Fatalf("缺全屏前矩形时矩形应 100%% 偏差，实为 %+v", st)
		}
		if st.TaskbarOcclusions != 100 || st.TaskbarOcclusionRate != 1 {
			t.Fatalf("全屏矩形必然压任务栏，遮挡率应为 100%%，实为 %d/%d", st.TaskbarOcclusions, st.Cases)
		}
		return
	}
	t.Fatal("缺少 missing_pre_rect 变体")
}

// TestStressBenchAllPass 锁定丢屏回退/改分辨率/跨屏全屏/脏矩形/borderless 边界。
func TestStressBenchAllPass(t *testing.T) {
	for _, r := range RunStressBench() {
		if !r.Pass {
			t.Errorf("压力用例 %s 未通过：%s（期望：%s）", r.Kind, r.Desc, r.Expected)
		}
	}
}

// TestMonitorDisconnectFallbackExplicit 显式验证原屏消失时的回退路径：
// 不允许继续按不存在的编号算坐标，也不允许静默跳到“当前屏”旧逻辑，
// 必须产生 FellBack 结论并夹入替代屏工作区。
func TestMonitorDisconnectFallbackExplicit(t *testing.T) {
	dual := dualLayout()
	m := newBenchManager(dual)
	pre := model.Rect{X: 2200, Y: 120, W: 800, H: 600}
	m.wins["w"] = &model.Window{ID: "w", Visible: true, Z: 0, Bounds: pre,
		MonitorID: "mon-right", WinState: model.WindowStateNormal}
	m.order = []string{"w"}
	if _, err := m.EnterFullscreen("w", "mon-right", FullscreenExclusive); err != nil {
		t.Fatal(err)
	}
	m.SetLayout([]model.Monitor{dual[0]}) // 副屏拔掉
	out, err := m.ExitFullscreen("w")
	if err != nil {
		t.Fatal(err)
	}
	if out.MonitorFound || !out.FellBack || out.TargetMonitorID != "mon-primary" {
		t.Fatalf("应显式回退主屏：%+v", out)
	}
	if out.OwnershipOK {
		t.Fatal("回退属于跨屏移动，OwnershipOK 必须为 false 以便统计降级")
	}
	if !withinRect(out.Bounds, dual[0].WorkArea) || out.TaskbarOccluded {
		t.Fatalf("回退矩形应在主屏工作区内且不遮任务栏：%+v", out)
	}
}

// TestSnapshotRestoreRoutesByMonitorID 验证落盘快照恢复同样按编号找屏，
// 无编号旧快照保持旧单屏 Clamp 行为。
func TestSnapshotRestoreRoutesByMonitorID(t *testing.T) {
	m := NewWithLayout(dualLayout()...)
	snap := []model.Window{
		{ID: "cross", Visible: true, Bounds: model.Rect{X: 2200, Y: 120, W: 800, H: 600}, MonitorID: "mon-right"},
		{ID: "legacy", Visible: true, Bounds: model.Rect{X: 3000, Y: 2000, W: 400, H: 300}}, // 无编号
	}
	n := m.Restore(snap)
	if n != 2 {
		t.Fatalf("应恢复 2 窗，实为 %d", n)
	}
	cross := m.wins["cross"]
	if cross.MonitorID != "mon-right" || !withinRect(cross.Bounds, BenchLayouts()[0].Monitors[1].WorkArea) {
		t.Fatalf("带编号窗口应按副屏工作区恢复：%+v", cross.Bounds)
	}
	legacy := m.wins["legacy"]
	if legacy.Bounds.X < 0 || legacy.Bounds.Y < 0 {
		t.Fatalf("无编号旧快照应走旧 Clamp 夹回默认屏：%+v", legacy.Bounds)
	}
}

// TestLayoutFingerprintDetectsTopologyChange 指纹应随编号/几何变化。
func TestLayoutFingerprintDetectsTopologyChange(t *testing.T) {
	a := NewLayout(dualLayout()...)
	b := NewLayout(dualLayout()...)
	if a.Fingerprint() != b.Fingerprint() {
		t.Fatal("相同拓扑指纹应稳定")
	}
	changed := NewLayout([]model.Monitor{
		NewMonitor("mon-primary", model.Rect{X: 0, Y: 0, W: 2560, H: 1440}, 48, TaskbarBottom, true),
		BenchLayouts()[0].Monitors[1],
	}...)
	if a.Fingerprint() == changed.Fingerprint() {
		t.Fatal("分辨率变化后指纹必须不同")
	}
	removed := NewLayout(dualLayout()[0])
	if a.Fingerprint() == removed.Fingerprint() {
		t.Fatal("少一块屏后指纹必须不同")
	}
}

// TestEnterFullscreenRejectsUnknownMonitorAndMode 非法目标屏/模式应报错，
// 且不得产生半截记录。
func TestEnterFullscreenRejectsUnknownMonitorAndMode(t *testing.T) {
	m := NewWithLayout(dualLayout()...)
	m.wins["w"] = &model.Window{ID: "w", Visible: true, Bounds: model.Rect{X: 10, Y: 10, W: 100, H: 100}}
	m.order = []string{"w"}
	if _, err := m.EnterFullscreen("w", "mon-nope", FullscreenExclusive); err == nil {
		t.Fatal("未知显示器应返回错误")
	}
	if _, err := m.EnterFullscreen("w", "", "immersive"); err == nil {
		t.Fatal("未知全屏模式应返回错误")
	}
	if _, ok := m.FullscreenRecord("w"); ok {
		t.Fatal("失败的进入不应留下记录")
	}
}
