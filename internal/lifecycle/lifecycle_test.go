package lifecycle

import (
	"testing"

	"godesktop/internal/model"
	"godesktop/internal/window"
)

// TestStateCarriesFullscreenStateSet 锁定“全屏前后必须保存的状态集合”
// 能随退出状态一起落盘：窗口快照（含 MonitorID）、显示器拓扑、
// 全屏往返记录（含 Before.MonitorID 与 FullscreenMonitor）。
func TestStateCarriesFullscreenStateSet(t *testing.T) {
	mon := window.NewMonitor("mon-primary", model.Rect{X: 0, Y: 0, W: 1920, H: 1080}, 40, window.TaskbarBottom, true)
	recs := []window.FullscreenRecord{{
		Seq: 1,
		Before: window.Placement{
			WindowID:      "main",
			MonitorID:     "mon-primary",
			Bounds:        model.Rect{X: 100, Y: 100, W: 800, H: 600},
			WinState:      model.WindowStateNormal,
			Z:             0,
			MonitorBounds: mon.Bounds,
			MonitorWork:   mon.WorkArea,
			LayoutFP:      window.NewLayout(mon).Fingerprint(),
		},
		FullscreenMonitor: "mon-primary",
		FullscreenBounds:  mon.Bounds,
		Mode:              window.FullscreenExclusive,
	}}

	lm := New()
	state := State{
		Windows:    []model.Window{{ID: "main", Visible: true, Bounds: mon.Bounds, MonitorID: "mon-primary", WinState: model.WindowStateFullscreen}},
		Monitors:   []model.Monitor{mon},
		Fullscreen: recs,
		LastMsg:    "exit",
	}
	if !lm.Save(state) {
		t.Fatal("落盘应成功")
	}
	got, ok := lm.Latest()
	if !ok {
		t.Fatal("应能取到最近状态")
	}
	if len(got.Monitors) != 1 || got.Monitors[0].ID != "mon-primary" {
		t.Fatalf("显示器拓扑未保存：%+v", got.Monitors)
	}
	if len(got.Fullscreen) != 1 {
		t.Fatalf("全屏记录未保存：%+v", got.Fullscreen)
	}
	r := got.Fullscreen[0]
	if r.Before.MonitorID == "" || r.FullscreenMonitor == "" || r.Before.Bounds.W == 0 {
		t.Fatalf("状态集合关键字段缺失：%+v", r)
	}
	if r.Before.Bounds != (model.Rect{X: 100, Y: 100, W: 800, H: 600}) {
		t.Fatalf("全屏前矩形保存错误：%+v", r.Before.Bounds)
	}
}

// TestDrainRejectsSave 既有排空语义不受新字段影响。
func TestDrainRejectsSave(t *testing.T) {
	lm := New()
	if !lm.BeginDrain() {
		t.Fatal("首次进入排空应成功")
	}
	if lm.Save(State{LastMsg: "late"}) {
		t.Fatal("排空后应拒绝落盘")
	}
}
