package api

import (
	"os"
	"path/filepath"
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

func TestImportFilesNoResidualTemps(t *testing.T) {
	src := t.TempDir()
	var paths []string
	for _, name := range []string{"a.bin", "b.bin"} {
		p := filepath.Join(src, name)
		if err := os.WriteFile(p, []byte("hello"), 0o644); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, p)
	}
	a := New(DefaultOptions())
	dst := t.TempDir()
	res, prog := a.ImportFiles(dst, paths)
	if len(res.Imported) != 2 || len(res.Failed) != 0 {
		t.Fatalf("应全部入库：%+v", res)
	}
	if prog.Percent() != 100 || prog.Message() != "" {
		t.Fatalf("进度应到 100%% 且无提示：pct=%d msg=%q", prog.Percent(), prog.Message())
	}
	if n, err := ResidualTempFiles(dst); err != nil || n != 0 {
		t.Fatalf("不应残留临时文件：%d（%v）", n, err)
	}
}

func TestImportFilesKeepsOriginalPathOnFailure(t *testing.T) {
	a := New(DefaultOptions())
	dst := t.TempDir()
	missing := filepath.Join(t.TempDir(), "gone.bin")
	res, prog := a.ImportFiles(dst, []string{missing})
	if len(res.Failed) != 1 {
		t.Fatalf("应记录失败：%+v", res)
	}
	if res.Failed[0].Path != missing {
		t.Fatalf("失败须保留原始路径，实为 %q", res.Failed[0].Path)
	}
	if got := RetryFiles(res); len(got) != 0 {
		t.Fatalf("路径不存在不属于句柄失效，不应自动重试：%v", got)
	}
	if prog.Message() == "" {
		t.Fatal("窗口侧应有失败提示")
	}
	if prog.Percent() != 0 {
		t.Fatalf("失败文件没有可计入字节，进度应停在原处：%d", prog.Percent())
	}
}
