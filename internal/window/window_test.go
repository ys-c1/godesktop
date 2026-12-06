package window

import (
	"testing"

	"godesktop/internal/model"
	"godesktop/internal/shell"
)

func openMgr(t *testing.T) *Manager {
	t.Helper()
	return New(model.Rect{X: 0, Y: 0, W: 1920, H: 1080})
}

// 最小化路径：窗口留在栈里、仍然隐藏，外壳登记位一律不动。
func TestHideOnlyHides(t *testing.T) {
	m := openMgr(t)
	m.Open(model.Window{ID: "main", Bounds: model.Rect{X: 10, Y: 10, W: 800, H: 600}})
	if err := m.Hide("main"); err != nil {
		t.Fatal(err)
	}
	w := m.wins["main"]
	if w.Visible {
		t.Fatal("最小化后不应可见")
	}
	if res := m.shell.Residue("main"); len(res) != 2 || res[0] != shell.FTabRegistered || res[1] != shell.FAppWindow {
		t.Fatalf("最小化后应只隐藏，任务栏登记位必须保留，实为 %v", res)
	}
}

// 关闭路径：位清空、条目删除、窗口出栈。
func TestCloseLeavesNoResidue(t *testing.T) {
	m := openMgr(t)
	m.Open(model.Window{ID: "main", Bounds: model.Rect{X: 10, Y: 10, W: 800, H: 600}})
	m.shell.Update("main", func(s *shell.State) { s.TrayIcon = true; s.AUMID = "app" })
	if err := m.Close("main"); err != nil {
		t.Fatal(err)
	}
	if m.shell.Has("main") {
		t.Fatal("关闭后外壳登记应删除")
	}
	if len(m.Snapshot()) != 0 {
		t.Fatal("关闭后窗口应出栈")
	}
}

// 关闭再重开：不应带着旧残留起来。
func TestReopenAfterCloseIsClean(t *testing.T) {
	m := openMgr(t)
	m.Open(model.Window{ID: "main"})
	m.shell.Update("main", func(s *shell.State) { s.TrayIcon = true })
	m.Close("main")
	m.Open(model.Window{ID: "main"})
	s, _ := m.shell.Get("main")
	if s.TrayIcon {
		t.Fatalf("重开后不应继承旧托盘图标位，实为 %+v", s)
	}
}

// 重启复现：最小化隐藏的窗口保存进快照，恢复后仍隐藏且不占任务栏；
// 已关闭的窗口不在快照里，重启后无法复现残留。
func TestRestartKeepsHiddenHidden(t *testing.T) {
	m := openMgr(t)
	m.Open(model.Window{ID: "a"})
	m.Open(model.Window{ID: "b"})
	m.Hide("b")
	m.Close("a")
	snap := m.Snapshot()

	m2 := openMgr(t)
	if got := m2.Restore(snap); got != 1 {
		t.Fatalf("应只恢复 1 个窗口，实为 %d", got)
	}
	if m2.shell.Has("a") {
		t.Fatal("已关闭的窗口不应在重启后复现")
	}
	s, ok := m2.shell.Get("b")
	if !ok {
		t.Fatal("最小化的窗口应恢复")
	}
	if s.Visible || s.TabRegistered {
		t.Fatalf("恢复出来的最小化窗口应仍隐藏且不占任务栏，实为 %+v", s)
	}
}

// 隐藏后再打开：任务栏登记要补回来。
func TestShowReRegisters(t *testing.T) {
	m := openMgr(t)
	m.Open(model.Window{ID: "a"})
	m.Hide("a")
	m.Open(model.Window{ID: "a"})
	s, _ := m.shell.Get("a")
	if !s.Visible || !s.TabRegistered {
		t.Fatalf("再次打开应恢复可见与任务栏登记，实为 %+v", s)
	}
	if !m.wins["a"].Visible {
		t.Fatal("再次打开后窗口模型也应可见，否则快照会把它当成隐藏")
	}
}
