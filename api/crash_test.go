package api

import (
	"strings"
	"testing"
)

func TestCrashRedactionFacadeEndToEnd(t *testing.T) {
	raw := SampleCrashReport()
	opt := DefaultCrashOptions()
	red, audit := SanitizeCrash(raw, opt)
	census := BuildCrashCensus(raw, red)
	pr := PreviewCrash(raw, red, audit)

	if census.Total != 100 || census.Sensitive != 41 || census.Ratio != 0.41 {
		t.Fatalf("台账数字不对：%+v", census)
	}
	if !pr.OK {
		t.Fatalf("门面预览应通过：%v", pr.BlockReasons)
	}
	if audit.ResidualSensitive != 0 || len(audit.ResidualLeakHits) != 0 {
		t.Fatal("脱敏残留不为零")
	}
	// 门面标题脱敏。
	got := SanitizeWindowTitle("/home/ys/feedback/x/artifacts/shot.png — godesktop")
	if got != "shot.png — godesktop" || strings.Contains(got, "/home/") {
		t.Fatalf("api.SanitizeWindowTitle 异常：%q", got)
	}
	// 经 App 打开带路径标题的窗口，快照标题必须已干净。
	a := New(DefaultOptions())
	w := a.Windows.Open(Window{ID: "share", Title: "/home/ys/secret/roadmap.docx - 编辑器", Bounds: Rect{X: 0, Y: 0, W: 400, H: 300}})
	if w.Title != "roadmap.docx - 编辑器" {
		t.Fatalf("App 窗口标题未脱敏：%q", w.Title)
	}
}

func TestFindCrashLeaksFacade(t *testing.T) {
	leaks := FindCrashLeaks("path=/home/alice/data/x.json mail=a@b.co")
	if len(leaks) < 2 {
		t.Fatalf("应至少检出路径与邮箱，实为 %+v", leaks)
	}
}
