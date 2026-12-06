package api

import (
	"testing"
	"time"

	"godesktop/internal/redraw"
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

func TestThemeEventDrivesTitleBarRedraw(t *testing.T) {
	var calls []string
	surf := redraw.FuncSurface(func(id string) int {
		calls = append(calls, id)
		return 1
	})
	opt := DefaultOptions()
	opt.TitleBar = surf
	a := New(opt)

	// 集合内：系统主题切换，主循环统一触发全量强制重绘。
	redrew, err := a.OnThemeEvent("windows", "WM_THEMECHANGED", "light")
	if err != nil || !redrew {
		t.Fatalf("主题事件必须触发重绘：redrew=%v err=%v", redrew, err)
	}
	// 同签名重复广播被去重。
	redrew, _ = a.OnThemeEvent("windows", "wm_settingchange/theme", "light")
	if redrew {
		t.Fatal("同签名事件应去重")
	}
	// 集合外：拖动窗口的 WM_MOVE 不得触发重绘，残影不能靠它清。
	redrew, _ = a.OnThemeEvent("windows", "WM_MOVE", "")
	if redrew {
		t.Fatal("窗口移动是集合外事件，不应触发重绘")
	}
	// 未知消息归一化为 EvUnknown，同样跳过。
	if redrew, _ = a.OnThemeEvent("windows", "WM_UNKNOWN", ""); redrew {
		t.Fatal("未知消息不应触发重绘")
	}
	// 主循环的统一强制入口绕过去重。
	if n := a.ForceRedraw("main"); n != 1 {
		t.Fatalf("强制入口应下发到自绘层，返回 %d", n)
	}
	if len(calls) != 2 || calls[0] != "" || calls[1] != "main" {
		t.Fatalf("重绘调用明细不对：%v", calls)
	}
}

func TestAppWithoutTitleBarSkipsRedraw(t *testing.T) {
	a := New(DefaultOptions())
	if a.Redraw != nil {
		t.Fatal("未注入自绘层时不应建控制器")
	}
	redrew, err := a.OnThemeEvent("linux", "xdg_appearance/color-scheme", "dark")
	if err != nil || redrew || a.ForceRedraw("") != 0 {
		t.Fatal("未接管自绘层时应全部安全跳过")
	}
}
