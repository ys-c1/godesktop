package api

import (
	"testing"
	"time"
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

func TestGlassWiring(t *testing.T) {
	// 内存存储路径：无 ConfigDir 时服务仍可用，未适配平台安全降级。
	a := New(Options{IPCTimeoutMS: 800, ScreenW: 800, ScreenH: 600, MaxTrail: 3,
		AppVersion: "1.0.0", GlassProbeTimeoutMS: 1000})
	d := a.ResolveGlass()
	if d.Style != GlassStyleSolid {
		t.Fatalf("未适配平台应降级实心底，实为 %s", d.Style)
	}

	// 手动 on 开关可用并即时生效。
	if err := a.SetGlassOverride(GlassOverrideOn); err != nil {
		t.Fatal(err)
	}
	if got := a.ResolveGlass(); got.Style != GlassStyleGlass || !got.Overridden {
		t.Fatalf("手动 on 应强行开启，实为 %+v", got)
	}

	// 落盘路径：带 ConfigDir 时缓存与开关写文件，重建应用后开关仍在。
	dir := t.TempDir()
	a2 := New(Options{IPCTimeoutMS: 800, ScreenW: 800, ScreenH: 600, MaxTrail: 3,
		AppVersion: "1.0.0", ConfigDir: dir, GlassProbeTimeoutMS: 1000})
	if err := a2.SetGlassOverride(GlassOverrideOff); err != nil {
		t.Fatal(err)
	}
	a3 := New(Options{IPCTimeoutMS: 800, ScreenW: 800, ScreenH: 600, MaxTrail: 3,
		AppVersion: "1.0.0", ConfigDir: dir, GlassProbeTimeoutMS: 1000})
	if got := a3.ResolveGlass(); got.Style != GlassStyleSolid || got.Source != "override" {
		t.Fatalf("开关应跨应用实例保留，实为 %+v", got)
	}
}
