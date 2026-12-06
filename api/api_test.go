package api

import (
	"testing"
	"time"

	"godesktop/internal/activate"
)

func TestWindowClampAndFocus(t *testing.T) {
	a := New(DefaultOptions())
	a.Windows.Open(Window{ID: "a", Bounds: Rect{X: -100, Y: -100, W: 400, H: 300}})
	w := a.Windows.Snapshot()[0]
	if w.Bounds.X < 0 || w.Bounds.Y < 0 {
		t.Fatalf("越界窗口应被夹回：%v", w.Bounds)
	}
	a.Windows.Open(Window{ID: "b", Bounds: Rect{X: 10, Y: 10, W: 100, H: 100}})
	if a.Windows.Top() != "b" {
		t.Fatalf("后开的应在顶层，实为 %s", a.Windows.Top())
	}
	if _, err := a.Windows.Focus("a"); err != nil {
		t.Fatal(err)
	}
	if a.Windows.Top() != "a" {
		t.Fatal("聚焦后应到顶层")
	}
}

func TestIPCTimeout(t *testing.T) {
	a := New(Options{IPCTimeoutMS: 5, ScreenW: 800, ScreenH: 600, MaxTrail: 3})
	_ = a.IPC.Register("slow", func(string) (string, error) { time.Sleep(30 * time.Millisecond); return "x", nil })
	if _, err := a.IPC.Call("slow", ""); err == nil {
		t.Fatal("应超时")
	}
}

func TestTrayRule(t *testing.T) {
	m := NewTray([]TrayItem{{ID: "a", Enabled: true}, {ID: "b", Enabled: true}})
	m.Rule(func(it TrayItem) bool { return it.ID != "b" })
	if m.Enabled() != 1 {
		t.Fatalf("应只剩一个可点，实为 %d", m.Enabled())
	}
}

func TestPlanRollback(t *testing.T) {
	p := Plan{Version: "2.0", Percent: 20}
	if got := DecideUpdate(1, 5, &p); got != "expand" {
		t.Fatalf("低失败率应扩张，实为 %s", got)
	}
	if got := DecideUpdate(12, 5, &p); got != "rollback" {
		t.Fatalf("高失败率应回滚，实为 %s", got)
	}
	if !p.RolledOut {
		t.Fatal("回滚后标记未置位")
	}
}

// openMain 在应用窗口栈里放好主窗口。
func openMain(t *testing.T, a *App) {
	t.Helper()
	a.Windows.Open(Window{ID: MainWindowID, Title: "主页", Bounds: Rect{X: 100, Y: 100, W: 800, H: 600}})
}

func TestBalloonDoubleClickActivatesOnceAndLogsID(t *testing.T) {
	a := New(DefaultOptions())
	openMain(t, a)

	b := a.PublishBalloon("更新提醒", "新版本已就绪")
	ev1, res1, ran1 := a.ClickBalloon(b.ID)
	ev2, _, ran2 := a.ClickBalloon(b.ID)

	if !ran1 || !ev1.First {
		t.Fatal("同气泡首次点击应执行激活链")
	}
	if ran2 || ev2.First {
		t.Fatal("同一条气泡连点两次只能激活一次")
	}
	if !res1.BroughtFront {
		t.Fatalf("完整激活链应把主窗口前置：%+v", res1)
	}
	if got := a.Activator.Count(); got != 1 {
		t.Fatalf("激活链应只执行 1 次，实为 %d", got)
	}
	log := a.Balloons.Clicks()
	if len(log) != 2 {
		t.Fatalf("两次点击都应记录来源气泡编号，日志 %d 条", len(log))
	}
	for _, ev := range log {
		if ev.BalloonID != b.ID {
			t.Fatalf("来源气泡编号记录错误：%+v", ev)
		}
	}
	runs := a.ActivationLog()
	if len(runs) != 1 || runs[0].Source != (ActivationSource{Kind: SourceBalloon, ID: b.ID}) {
		t.Fatalf("激活审计应带来源气泡编号：%+v", runs)
	}
}

func TestTwoBalloonsEachActivate(t *testing.T) {
	a := New(DefaultOptions())
	openMain(t, a)

	b1 := a.PublishBalloon("气泡一", "")
	b2 := a.PublishBalloon("气泡二", "")
	if _, _, ok := a.ClickBalloon(b1.ID); !ok {
		t.Fatal("气泡一应激活")
	}
	if _, _, ok := a.ClickBalloon(b2.ID); !ok {
		t.Fatal("气泡二应激活")
	}
	if a.Activator.Count() != 2 {
		t.Fatalf("不同气泡应各激活一次，链执行次数=%d", a.Activator.Count())
	}
	srcs := a.ActivationLog()
	if srcs[0].Source.ID != b1.ID || srcs[1].Source.ID != b2.ID {
		t.Fatalf("来源顺序不对：%+v", srcs)
	}
}

func TestMenuItemAndBalloonShareSameActivationPath(t *testing.T) {
	a := New(DefaultOptions())
	openMain(t, a)
	menu := NewTray([]TrayItem{
		{ID: "open", Label: "打开主窗口", Enabled: true},
		{ID: "exit", Label: "退出", Enabled: true},
	})
	menu.Rule(func(it TrayItem) bool { return it.ID != "exit" })

	// 菜单项"打开"走激活路径。
	res, ok := a.ClickMenuItem(menu, "open")
	if !ok || !res.BroughtFront {
		t.Fatalf("菜单项应触发完整激活并前置：ok=%v res=%+v", ok, res)
	}
	if a.Windows.Top() != MainWindowID {
		t.Fatal("菜单激活后 Z 序栈顶应为主窗口")
	}

	// 气泡点击走的必须是同一个 ActivateMain。
	b := a.PublishBalloon("托盘气泡", "")
	if _, res, ok := a.ClickBalloon(b.ID); !ok || !res.BroughtFront {
		t.Fatalf("气泡应走同一激活链：ok=%v res=%+v", ok, res)
	}

	runs := a.ActivationLog()
	if len(runs) != 2 {
		t.Fatalf("菜单与气泡各一次，应有 2 条审计，实为 %d", len(runs))
	}
	if runs[0].Source != (ActivationSource{Kind: SourceMenu, ID: "open"}) {
		t.Fatalf("第一条应来自菜单：%+v", runs[0].Source)
	}
	if runs[1].Source != (ActivationSource{Kind: SourceBalloon, ID: b.ID}) {
		t.Fatalf("第二条应来自气泡编号：%+v", runs[1].Source)
	}
	// 再点同气泡不增加链执行；菜单仍可再次激活（菜单不受气泡去重闸门限制）。
	if _, _, ok := a.ClickBalloon(b.ID); ok {
		t.Fatal("重复气泡点击不应再走链")
	}
	if _, ok := a.ClickMenuItem(menu, "open"); !ok {
		t.Fatal("菜单项应可重复触发同一激活路径")
	}
	if a.Activator.Count() != 3 {
		t.Fatalf("链执行次数应为 3（菜单×2 + 气泡×1），实为 %d", a.Activator.Count())
	}
}

func TestDisabledOrUnknownMenuItemDoesNotActivate(t *testing.T) {
	a := New(DefaultOptions())
	openMain(t, a)
	menu := NewTray([]TrayItem{{ID: "open", Enabled: true}, {ID: "exit", Enabled: true}})
	menu.Rule(func(it TrayItem) bool { return it.ID == "open" })

	if _, ok := a.ClickMenuItem(menu, "exit"); ok {
		t.Fatal("被启用规则禁用的菜单项不得激活")
	}
	if _, ok := a.ClickMenuItem(menu, "missing"); ok {
		t.Fatal("未知菜单项不得激活")
	}
	if _, ok := a.ClickMenuItem(nil, "open"); ok {
		t.Fatal("空菜单不得激活")
	}
	if a.Activator.Count() != 0 {
		t.Fatalf("不应有任何激活链执行，实为 %d", a.Activator.Count())
	}
}

// denyingOS 模拟窗口管理器拒绝前台，用于验证 App 层把链结果如实透出。
type denyingOS struct {
	foreground string
	flashes    int
}

var _ activate.OSPort = (*denyingOS)(nil)

func (o *denyingOS) Activate(string) error { return nil } // 请求发出但不授予
func (o *denyingOS) Foreground() string    { return o.foreground }
func (o *denyingOS) Flash(string)          { o.flashes++ }

func TestBalloonActivationDeniedReportedWithFlash(t *testing.T) {
	a := NewWithOS(DefaultOptions(), &denyingOS{foreground: "other"})
	openMain(t, a)
	b := a.PublishBalloon("x", "")
	_, res, ok := a.ClickBalloon(b.ID)
	if !ok {
		t.Fatal("首次气泡点击应进入链")
	}
	if res.BroughtFront {
		t.Fatal("WM 拒绝时不应报告前置成功")
	}
	if !res.Flashed {
		t.Fatal("核对失败应触发闪烁兜底")
	}
}
