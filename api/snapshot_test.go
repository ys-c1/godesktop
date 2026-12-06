package api

import (
	"strings"
	"testing"
	"time"
)

func TestRecoverLegacySnapshotViaApp(t *testing.T) {
	a := New(DefaultOptions())
	legacy := []byte(`[{"id":"main","title":"主页","visible":true,"x":120,"y":80,"w":800,"h":600}]`)
	res := a.RecoverLayout(legacy, time.Now())
	if res.UsedDefault {
		t.Fatalf("合法旧快照应迁移恢复，不应回默认: %s", res.Reason)
	}
	if res.Restore.Restored != 1 {
		t.Fatalf("应恢复 1 个窗口: %+v", res.Restore)
	}
	w := a.Windows.Snapshot()[0]
	if w.Bounds != (Rect{X: 120, Y: 80, W: 800, H: 600}) {
		t.Fatalf("旧坐标迁移错误: %+v", w.Bounds)
	}
}

func TestRecoverCorruptSnapshotFallsBackToDefault(t *testing.T) {
	a := New(DefaultOptions())
	// 先打开一个会被清空的窗口，确认恢复入口会重置栈。
	a.Windows.Open(Window{ID: "stale", Bounds: Rect{X: 1, Y: 1, W: 100, H: 100}})
	bad := []byte(`{"version":1,"windows":[{"id":"bad","visible":true,"bounds":{"x":10,"y":10,"w":0,"h":100}}]}`)
	res := a.RecoverLayout(bad, time.Now())
	if !res.UsedDefault {
		t.Fatal("损坏快照应整体丢弃并回默认布局")
	}
	if !strings.Contains(res.Reason, "快照校验未通过") {
		t.Fatalf("回退原因应来自校验错误，实为 %q", res.Reason)
	}
	snap := a.Windows.Snapshot()
	if len(snap) != 1 || snap[0].ID != "main" {
		t.Fatalf("应只剩默认主页窗口，实为 %+v", snap)
	}
	b := snap[0].Bounds
	if b.X < 0 || b.Y < 0 || b.X+b.W > 1920 || b.Y+b.H > 1080 {
		t.Fatalf("默认布局越界: %+v", b)
	}
	if a.Windows.Top() != "main" {
		t.Fatalf("默认窗口应在顶层，实为 %s", a.Windows.Top())
	}
}

func TestRecoverUnplugClampsToCurrentScreen(t *testing.T) {
	// 应用按拔线后的单屏 1280x720 启动；快照是双屏时代保存的。
	a := New(Options{ScreenW: 1280, ScreenH: 720, MaxHistoryRecords: 10, MaxRecordAge: 24 * time.Hour})
	big := `{"version":1,"saved_at":"2026-12-01T00:00:00Z","screen":{"x":0,"y":0,"w":3840,"h":1080},
	"windows":[{"id":"ext","title":"外接屏","visible":true,"z":0,"bounds":{"x":2600,"y":120,"w":800,"h":600}}]}`
	res := a.RecoverLayout([]byte(big), time.Now())
	if res.UsedDefault {
		t.Fatalf("合法拓扑快照应恢复并夹屏，不应回默认: %s", res.Reason)
	}
	for _, w := range a.Windows.Snapshot() {
		b := w.Bounds
		if b.X < 0 || b.Y < 0 || b.X+b.W > 1280 || b.Y+b.H > 720 {
			t.Fatalf("拔线恢复后仍越界: %s %+v", w.ID, b)
		}
	}
}

func TestHistoryRestoreExcludesThreeYearOldWindows(t *testing.T) {
	now := time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC)
	a := New(Options{ScreenW: 1920, ScreenH: 1080, MaxHistoryRecords: 100, MaxRecordAge: 365 * 24 * time.Hour})
	a.History.Upsert(Window{ID: "recent", Visible: true, Bounds: Rect{X: 10, Y: 10, W: 100, H: 100}}, now.Add(-10*24*time.Hour))
	a.History.Upsert(Window{ID: "years-old", Visible: true, Bounds: Rect{X: 20, Y: 20, W: 100, H: 100}}, now.Add(-3*365*24*time.Hour))

	rep := a.RestoreHistory(now)
	if rep.Restored != 1 {
		t.Fatalf("三年前的记录不应恢复，报告 %+v", rep)
	}
	if a.Windows.Top() != "recent" {
		t.Fatalf("应只恢复 recent，栈顶 %s", a.Windows.Top())
	}
}

func TestRememberLayoutFeedsHistoryCap(t *testing.T) {
	a := New(Options{ScreenW: 1920, ScreenH: 1080, MaxHistoryRecords: 2, MaxRecordAge: 365 * 24 * time.Hour})
	a.Windows.Open(Window{ID: "a", Bounds: Rect{X: 1, Y: 1, W: 100, H: 100}})
	a.Windows.Open(Window{ID: "b", Bounds: Rect{X: 2, Y: 2, W: 100, H: 100}})
	if n := a.RememberLayout(time.Now()); n != 2 {
		t.Fatalf("应记录 2 个窗口，实为 %d", n)
	}
	// 同 ID 重复记住不新增；Prune 后条数受 MaxRecords 约束。
	a.RememberLayout(time.Now())
	if got := a.PruneHistory(time.Now()); got != 2 {
		t.Fatalf("历史库应有 2 条，裁剪后 %d", got)
	}
}
