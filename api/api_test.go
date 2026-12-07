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

func TestTrayDropSharesMainPipeline(t *testing.T) {
	a := New(DefaultOptions())
	tc := a.NewTrayDrop("tray-main")
	if !tc.Registered() {
		t.Fatal("NewTrayDrop 应完成注册")
	}
	reg := tc.Registration()
	if reg.RulesFingerprint != a.Drop.Rules().Fingerprint() {
		t.Fatal("托盘注册规则指纹必须与 App 共享管线一致")
	}

	ten := []string{
		"img01.png", "img02.jpg", "img03.jpeg", "img04.gif", "img05.webp", "doc01.pdf",
		"setup.exe", "run.bat", "README", "invoice.pdf.exe",
	}
	trayEv := tc.Drop(ten)
	mainRec := a.DropToMain(ten)
	if len(trayEv.Accepted) != len(mainRec.Verdict.Accepted) ||
		len(trayEv.Rejected) != len(mainRec.Verdict.Rejected) {
		t.Fatalf("托盘与主窗口同批判定必须一致：tray %d/%d main %d/%d",
			len(trayEv.Accepted), len(trayEv.Rejected),
			len(mainRec.Verdict.Accepted), len(mainRec.Verdict.Rejected))
	}
	if len(trayEv.Accepted) != 6 || len(trayEv.Rejected) != 4 {
		t.Fatalf("十文件应 6 接 4 拒，实得 %d/%d", len(trayEv.Accepted), len(trayEv.Rejected))
	}
	if len(a.Drop.Records()) != 2 {
		t.Fatalf("托盘与主窗口各一次处理，共享管线应有 2 条记录，实得 %d", len(a.Drop.Records()))
	}
	if tc.Icon().Color != "partial" {
		t.Fatalf("混合批次图标应为 partial 琥珀，实得 %s", tc.Icon().Color)
	}
}
