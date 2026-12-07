package window

import (
	"strings"
	"testing"

	"godesktop/internal/model"
)

func TestSanitizeTitleStripsPath(t *testing.T) {
	cases := map[string]string{
		"/home/ys/feedback/uid-x/artifacts/shot.png — godesktop": "shot.png — godesktop",
		"/home/ys/Documents/方案 v3.md - 编辑器":                      "方案 v3.md - 编辑器",
		"设置": "设置",
	}
	for in, want := range cases {
		if got := SanitizeTitle(in); got != want {
			t.Errorf("SanitizeTitle(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestOpenSanitizesTitleBeforeStore(t *testing.T) {
	m := New(model.Rect{X: 0, Y: 0, W: 1920, H: 1080})
	rawTitle := "/home/ys/feedback/uidreczz28iVpXhOVcD/artifacts/secret-dir/plan.md — godesktop"
	w := m.Open(model.Window{ID: "shot", Title: rawTitle, Bounds: model.Rect{X: 10, Y: 10, W: 800, H: 600}})
	if strings.Contains(w.Title, "/home/") || strings.Contains(w.Title, "uidreczz") || strings.Contains(w.Title, "secret-dir") {
		t.Fatalf("入库标题仍泄露目录：%q", w.Title)
	}
	if w.Title != "plan.md — godesktop" {
		t.Fatalf("标题应只保留文件基名，实为 %q", w.Title)
	}
	snap := m.Snapshot()
	if snap[0].Title != w.Title {
		t.Fatal("快照中的标题也应是脱敏后的")
	}

	// 同 ID 再次 Open（更新路径）也要清洗。
	w2 := m.Open(model.Window{ID: "shot", Title: "/home/ys/other/notes.txt", Bounds: model.Rect{}})
	if w2.Title != "notes.txt" {
		t.Fatalf("更新标题未脱敏：%q", w2.Title)
	}
}
