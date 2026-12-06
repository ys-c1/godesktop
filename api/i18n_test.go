package api

import (
	"reflect"
	"testing"

	"godesktop/internal/menu"
)

// buildEvidenceApp 使用 api 包的标准演示接线（与 cmd/godesktop 同源）。
func buildEvidenceApp() *App {
	return NewShowcaseApp(DefaultOptions())
}

func newEvidenceApp(t *testing.T) *App {
	t.Helper()
	return buildEvidenceApp()
}

// surfaceStale 统计四类菜单/标题面在“当前语言期望值”下的旧文案条数。
func surfaceStale(a *App) map[string]int {
	counts := map[string]int{}
	counts[PointMenuBar] = menu.Census(a.Menus, a.Lang.T).Stale

	trayStale := 0
	for _, it := range a.Tray.Items() {
		if it.Key != "" && it.Label != a.Lang.T(it.Key) {
			trayStale++
		}
	}
	counts[PointTray] = trayStale

	titleStale := 0
	for _, w := range a.Windows.Snapshot() {
		if w.TitleKey != "" && w.Title != a.Lang.T(w.TitleKey) {
			titleStale++
		}
	}
	counts[PointWindowTitle] = titleStale

	wmStale := 0
	for _, t := range a.winMenus {
		wmStale += menu.Census(t, a.Lang.T).Stale
	}
	counts[PointWindowMenu] = wmStale
	return counts
}

// TestCanonicalPointSetIsComplete 完整刷新点集合触发后，四类面全部为新语言，
// 且本次切换只拉目标语言分包。
func TestCanonicalPointSetIsComplete(t *testing.T) {
	a := newEvidenceApp(t)
	if ids := CanonicalPointIDs(); len(ids) != 4 {
		t.Fatalf("标准刷新点集合应为 4 个，实为 %v", ids)
	}
	rep, err := a.SwitchLanguage(LangEN)
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Points) != 4 {
		t.Fatalf("应得到 4 个刷新点报告，实为 %d", len(rep.Points))
	}
	for _, pr := range rep.Points {
		if pr.Affected == 0 {
			t.Errorf("刷新点 %s 影响条数为 0，接线可能是空跑", pr.ID)
		}
	}
	if len(rep.PackFetches) != 1 || rep.PackFetches[0] != LangEN {
		t.Fatalf("切语言应只增量拉 en 分包，实际拉取=%v", rep.PackFetches)
	}
	counts := surfaceStale(a)
	for id, n := range counts {
		if n != 0 {
			t.Fatalf("完整刷新后类别 %s 仍有 %d 条旧文案：%v", id, n, counts)
		}
	}
	if got := a.Menus.Find("file.recent.projects").Label; got != "Recent Projects" {
		t.Fatalf("二级菜单应刷新，实为 %q", got)
	}
	if w, _ := a.Windows.Get("main"); w.Title != "Home" {
		t.Fatalf("主窗口标题应重新取为 Home，实为 %q", w.Title)
	}
	if w, _ := a.Windows.Get("splash"); w.Title != "godesktop" {
		t.Fatalf("无 TitleKey 的字面标题窗口不应被改写，实为 %q", w.Title)
	}
	var trayLabel string
	for _, it := range a.Tray.Items() {
		if it.ID == "tray-show" {
			trayLabel = it.Label
		}
	}
	if trayLabel != "Show Main Window" {
		t.Fatalf("托盘项应刷新为英文，实为 %q", trayLabel)
	}
	if got := a.WindowMenu("main").Find("ctx.main.copyid").Label; got != "Copy Window ID" {
		t.Fatalf("窗口菜单应刷新，实为 %q", got)
	}
}

// TestOmitEachRefreshPointLeavesOneMenuClassOld 遗漏矩阵：
// 对标准集合中的每一个刷新点，用“少这一个点”的协调器切语言，
// 断言恰好对应类别停在旧语言，其余类别全部刷新 —— 证明集合中每个点都必要。
func TestOmitEachRefreshPointLeavesOneMenuClassOld(t *testing.T) {
	for _, omitted := range CanonicalPointIDs() {
		t.Run("omit="+omitted, func(t *testing.T) {
			a := newEvidenceApp(t)
			pts := a.Switcher.Points()
			idx := -1
			for i, p := range pts {
				if p.ID == omitted {
					idx = i
				}
			}
			if idx < 0 {
				t.Fatalf("刷新点 %s 未在协调器注册：%v", omitted, pointIDs(pts))
			}
			sub := append(append([]RefreshPoint(nil), pts[:idx]...), pts[idx+1:]...)
			sw := NewLangSwitcher(a.Lang, sub...)

			rep, err := sw.Switch(LangEN)
			if err != nil {
				t.Fatal(err)
			}
			if len(rep.Points) != len(pts)-1 {
				t.Fatalf("应触发 %d 个点，报告实为 %d", len(pts)-1, len(rep.Points))
			}

			counts := surfaceStale(a)
			if counts[omitted] == 0 {
				t.Fatalf("漏掉刷新点 %s 后，对应类别竟无旧文案（该点可能多余）：%v", omitted, counts)
			}
			for id, n := range counts {
				if id == omitted {
					continue
				}
				if n != 0 {
					t.Fatalf("漏掉 %s 不应波及类别 %s（仍有 %d 条旧文案）；全量计数=%v", omitted, id, n, counts)
				}
			}
			t.Logf("漏掉 %-14s → 停旧条数 %2d；其余三类均已刷新", omitted, counts[omitted])
		})
	}
}

// TestWindowTitleRefetchedOnce 明确验证“切换语言不需要重启进程，
// 但窗口标题要重新取一次”：同一窗口管理器、同一窗口 ID，标题被重取。
func TestWindowTitleRefetchedOnce(t *testing.T) {
	a := newEvidenceApp(t)
	mgr := a.Windows
	before, _ := a.Windows.Get("prefs")
	if before.Title != "设置" || before.TitleKey != "title.prefs" {
		t.Fatalf("切换前设置窗口标题应为中文缓存，实为 %q key=%q", before.Title, before.TitleKey)
	}
	if _, err := a.SwitchLanguage(LangEN); err != nil {
		t.Fatal(err)
	}
	after, err := a.Windows.Get("prefs")
	if err != nil {
		t.Fatal(err)
	}
	if a.Windows != mgr {
		t.Fatal("切语言不得重建窗口管理器（不重启进程）")
	}
	if after.Title != "Settings" {
		t.Fatalf("标题应重新取一次为 Settings，实为 %q", after.Title)
	}
}

// TestSwitchInProcessPreservesRuntimeState 进程内切换保留运行时状态：
// 窗口栈、IPC 通道都还在。
func TestSwitchInProcessPreservesRuntimeState(t *testing.T) {
	a := newEvidenceApp(t)
	if err := a.IPC.Register("ping", func(p string) (string, error) {
		return "pong:" + p, nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.SwitchLanguage(LangEN); err != nil {
		t.Fatal(err)
	}
	out, err := a.IPC.Call("ping", "x")
	if err != nil || out != "pong:x" {
		t.Fatalf("切换后 IPC 通道应仍可用：out=%q err=%v", out, err)
	}
	snap := a.Windows.Snapshot()
	ids := make([]string, 0, len(snap))
	for _, w := range snap {
		ids = append(ids, w.ID)
	}
	if !reflect.DeepEqual(ids, []string{"main", "prefs", "logs", "splash"}) {
		t.Fatalf("窗口栈应完整保留，实为 %v", ids)
	}
}

// TestRebuildWindowGranularity 单窗口重建只影响该窗口的标题与菜单，
// 且重建计数按窗口累计。
func TestRebuildWindowGranularity(t *testing.T) {
	a := newEvidenceApp(t)
	if err := a.Lang.Switch(LangEN); err != nil { // 只换资源语言，不跑全局刷新点
		t.Fatal(err)
	}
	n, err := a.RebuildWindow("main")
	if err != nil {
		t.Fatal(err)
	}
	if n != 4 { // 1 个标题 + 3 个窗口菜单节点
		t.Fatalf("重建 main 应重解析 4 条文案，实为 %d", n)
	}
	if w, _ := a.Windows.Get("main"); w.Title != "Home" {
		t.Fatalf("main 标题应英文化，实为 %q", w.Title)
	}
	if got := a.WindowMenu("main").Find("ctx.main.refresh").Label; got != "Refresh" {
		t.Fatalf("main 菜单应英文化，实为 %q", got)
	}
	if w, _ := a.Windows.Get("prefs"); w.Title != "设置" {
		t.Fatalf("未重建的 prefs 标题应仍是中文，实为 %q", w.Title)
	}
	if got := a.WindowMenu("prefs").Find("ctx.prefs.reset").Label; got != "恢复默认设置" {
		t.Fatalf("未重建的 prefs 菜单应仍是中文，实为 %q", got)
	}
	if a.RebuildCount("main") != 1 || a.RebuildCount("prefs") != 0 {
		t.Fatalf("重建计数不对：main=%d prefs=%d", a.RebuildCount("main"), a.RebuildCount("prefs"))
	}
	if _, err := a.RebuildWindow("main"); err != nil {
		t.Fatal(err)
	}
	if a.RebuildCount("main") != 2 {
		t.Fatalf("重复重建应累计计数，main=%d", a.RebuildCount("main"))
	}
}

// TestRebuildAffectedSkipsUnaffectedWindow 一次“按窗口重建”只触碰语言相关窗口，
// 纯字面标题的 splash 不重建。
func TestRebuildAffectedSkipsUnaffectedWindow(t *testing.T) {
	a := newEvidenceApp(t)
	ids := a.RebuildAffected()
	if !reflect.DeepEqual(ids, []string{"main", "prefs", "logs"}) {
		t.Fatalf("受影响窗口应为 main/prefs/logs，实为 %v", ids)
	}
	if a.RebuildCount("splash") != 0 {
		t.Fatalf("无语言资源的 splash 不应被重建，计数=%d", a.RebuildCount("splash"))
	}
	for _, id := range ids {
		if a.RebuildCount(id) != 1 {
			t.Fatalf("窗口 %s 应重建一次，计数=%d", id, a.RebuildCount(id))
		}
	}
}

// TestIncrementalPackFetchAtAppLevel App 级断言：New 已加载 zh 包，
// 切换 en 的拉取增量恰好是 [en-US] 一包。
func TestIncrementalPackFetchAtAppLevel(t *testing.T) {
	a := newEvidenceApp(t)
	before := len(a.Lang.Store().FetchLog())
	if _, err := a.SwitchLanguage(LangEN); err != nil {
		t.Fatal(err)
	}
	delta := a.Lang.Store().FetchLog()[before:]
	if !reflect.DeepEqual(delta, []Lang{LangEN}) {
		t.Fatalf("切语言增量拉取应为 [en-US]，实为 %v", delta)
	}
}

func pointIDs(pts []RefreshPoint) []string {
	out := make([]string, 0, len(pts))
	for _, p := range pts {
		out = append(out, p.ID)
	}
	return out
}
