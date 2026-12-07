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

func TestResumeByVerifiedChunks(t *testing.T) {
	s, err := NewDownload("2.1.0", 1_000_000, "sha256:demo", 100_000)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 7; i++ {
		if err := s.MarkVerified(s.Chunks()[i]); err != nil {
			t.Fatal(err)
		}
	}
	s.Offline()
	c := s.Compare()
	if c.OffsetOnly.RedownloadBytes != 1_000_000 || c.Chunked.RedownloadChunks != 3 {
		t.Fatalf("两版工作量不对：%+v", c)
	}
	if c.SavedRatio < 0.69 || c.SavedRatio > 0.70 {
		t.Fatalf("省下比例应约七成，实为 %.3f", c.SavedRatio)
	}
	if c.Chunked.WholeVerifyPasses != 1 || c.OffsetOnly.WholeVerifyPasses != 2 {
		t.Fatalf("整包校验次数不对：%+v", c)
	}
	if c.Chunked.ChunkVerifyCalls != 3 {
		t.Fatalf("逐片校验次数不对：%d", c.Chunked.ChunkVerifyCalls)
	}
	for _, ch := range s.RedownloadChunks() {
		if s.VerifiedChunk(ch.Index) {
			t.Fatalf("分片 %d 已校验却进了重下集合", ch.Index)
		}
	}
}
