package window

import (
	"testing"

	"godesktop/internal/model"
)

var testScreen = model.Rect{X: 0, Y: 0, W: 1920, H: 1080}

// snap7 造 7 个窗口的快照：2 个非文档窗口 + 5 个文档窗口。
func snap7() []model.Window {
	return []model.Window{
		{ID: "main", Title: "主页", Kind: "home", Visible: true, Bounds: model.Rect{X: 100, Y: 100, W: 800, H: 600}},
		{ID: "prefs", Title: "设置", Kind: "prefs", Visible: true, Bounds: model.Rect{X: 200, Y: 200, W: 400, H: 300}},
		{ID: "doc-a", Title: "a.md", Kind: "doc", Visible: true, Path: "/docs/a.md", DocID: "doc-a", Bounds: model.Rect{X: 10, Y: 10, W: 640, H: 480}},
		{ID: "doc-b", Title: "b.md", Kind: "doc", Visible: true, Path: "/docs/b.md", DocID: "doc-b", Bounds: model.Rect{X: 20, Y: 20, W: 640, H: 480}},
		{ID: "doc-c", Title: "c.md", Kind: "doc", Visible: true, Path: "/docs/c.md", DocID: "doc-c", Bounds: model.Rect{X: 30, Y: 30, W: 640, H: 480}},
		{ID: "doc-d", Title: "d.md", Kind: "doc", Visible: true, Path: "/docs/d.md", DocID: "doc-d", Bounds: model.Rect{X: 40, Y: 40, W: 640, H: 480}},
		{ID: "doc-e", Title: "e.md", Kind: "doc", Visible: true, Path: "/docs/e.md", DocID: "doc-e", Bounds: model.Rect{X: 50, Y: 50, W: 640, H: 480}},
	}
}

// cliOpen 造一条命令行打开请求。
func cliOpen(id, path, docID, title string, b model.Rect) model.Window {
	return model.Window{ID: id, Title: title, Kind: "doc", Visible: true, Path: path, DocID: docID, Bounds: b}
}

// countWindows 数当前窗口数。
func countWindows(m *Manager) int { return len(m.Snapshot()) }

// dupCount 数多余窗口：总数减去应占位数（非文档窗口 + 不同去重键数）。
func dupCount(m *Manager) (total, dup int) {
	snap := m.Snapshot()
	seen := map[string]bool{}
	unique := 0
	for _, w := range snap {
		k := DedupKey(w)
		if k == "" {
			unique++
			continue
		}
		if !seen[k] {
			seen[k] = true
			unique++
		}
	}
	return len(snap), len(snap) - unique
}

// TestRestoreNoDedup 查验无去重版：快照 7 + 命令行 2（均已在快照中），
// 先快照后命令行各开各的，共 9 个窗口，重复 2 个，占比 2/9 ≈ 两成二。
func TestRestoreNoDedup(t *testing.T) {
	m := New(testScreen)
	m.Restore(snap7())
	// 旧行为：命令行文件直接当新窗口开，不去重。
	m.Open(cliOpen("cli-0", "/docs/b.md", "doc-b", "b.md", model.Rect{X: 9, Y: 9, W: 640, H: 480}))
	m.Open(cliOpen("cli-1", "/docs/c.md", "doc-c", "c.md", model.Rect{X: 8, Y: 8, W: 640, H: 480}))

	total, dup := dupCount(m)
	if total != 9 || dup != 2 {
		t.Fatalf("无去重版应为 9 窗 2 重复，实得 %d 窗 %d 重复", total, dup)
	}
	if ratio := float64(dup) / float64(total); ratio < 0.22 || ratio >= 0.23 {
		t.Fatalf("重复窗口占比应为两成二，实得 %.4f", ratio)
	}
}

// TestRestoreMergedDedup 查验去重版：同样输入合并后 7 个窗口，
// 与期望数 7 的差值为 0，且命令行窗口复用并置顶了快照窗口。
func TestRestoreMergedDedup(t *testing.T) {
	m := New(testScreen)
	cli := []model.Window{
		cliOpen("cli-0", "/docs/b.md", "doc-b", "b.md (命令行)", model.Rect{X: 9, Y: 9, W: 640, H: 480}),
		cliOpen("cli-1", "/docs/c.md", "doc-c", "c.md (命令行)", model.Rect{X: 8, Y: 8, W: 640, H: 480}),
	}
	restored, opened := m.RestoreMerged(snap7(), cli)
	if restored != 7 || opened != 0 {
		t.Fatalf("应恢复 7 新开 0，实得恢复 %d 新开 %d", restored, opened)
	}

	const want = 7
	if diff := countWindows(m) - want; diff != 0 {
		t.Fatalf("去重后窗口数与期望的差值应为 0，实得 %d", diff)
	}

	// 命令行意图优先于快照：复用 doc-b 窗口，标题与位置取命令行的。
	w := m.Snapshot()
	var b *model.Window
	for i := range w {
		if w[i].ID == "doc-b" {
			b = &w[i]
		}
	}
	if b == nil {
		t.Fatal("doc-b 窗口应被复用")
	}
	if b.Title != "b.md (命令行)" || b.Bounds.X != 9 || b.Bounds.Y != 9 {
		t.Fatalf("命令行属性应覆盖快照：%+v", b)
	}
	// 最后一条命令行请求置顶。
	if top := m.Top(); top != "doc-c" {
		t.Fatalf("doc-c 应置顶，实得 %s", top)
	}
}

// TestCrashRestartReport 复现报告场景：快照 3 窗 + 命令行 1 个文件。
// 无去重开 4 个；去重后 3 个，与期望差值为 0。
func TestCrashRestartReport(t *testing.T) {
	snap := []model.Window{
		{ID: "main", Title: "主页", Kind: "home", Visible: true, Bounds: model.Rect{X: 100, Y: 100, W: 800, H: 600}},
		{ID: "prefs", Title: "设置", Kind: "prefs", Visible: true, Bounds: model.Rect{X: 200, Y: 200, W: 400, H: 300}},
		{ID: "doc-b", Title: "b.md", Kind: "doc", Visible: true, Path: "/docs/b.md", DocID: "doc-b", Bounds: model.Rect{X: 20, Y: 20, W: 640, H: 480}},
	}
	cli := []model.Window{cliOpen("cli-0", "/docs/b.md", "doc-b", "b.md", model.Rect{X: 9, Y: 9, W: 640, H: 480})}

	noDedup := New(testScreen)
	noDedup.Restore(snap)
	noDedup.Open(cli[0])
	if got := countWindows(noDedup); got != 4 {
		t.Fatalf("无去重应开 4 个窗口，实得 %d", got)
	}

	dedup := New(testScreen)
	dedup.RestoreMerged(snap, cli)
	if diff := countWindows(dedup) - 3; diff != 0 {
		t.Fatalf("去重后窗口数与期望的差值应为 0，实得 %d", diff)
	}
}

// TestCLIDuplicateFile 同一文件被命令行两次指定时合并成一次打开。
func TestCLIDuplicateFile(t *testing.T) {
	m := New(testScreen)
	cli := []model.Window{
		cliOpen("cli-0", "/docs/new.md", "doc-new", "new.md", model.Rect{X: 1, Y: 1, W: 640, H: 480}),
		cliOpen("cli-1", "/docs/new.md", "doc-new", "new.md", model.Rect{X: 2, Y: 2, W: 640, H: 480}),
	}
	_, opened := m.RestoreMerged(snap7(), cli)
	if opened != 1 {
		t.Fatalf("同一文件两次指定应只新开 1 次，实得 %d", opened)
	}
	if diff := countWindows(m) - 8; diff != 0 {
		t.Fatalf("去重后窗口数与期望的差值应为 0，实得 %d", diff)
	}
	// 第二次指定落到同一窗口上：复用 cli-0 并取其位置。
	if top := m.Top(); top != "cli-0" {
		t.Fatalf("重复指定应复用并置顶 cli-0，实得 %s", top)
	}
}

// TestDedupKey 去重键含文件路径与文档标识，只比文件名不够。
func TestDedupKey(t *testing.T) {
	a := model.Window{Path: "/x/report.md", DocID: "d1"}
	b := model.Window{Path: "/x/report.md", DocID: "d1"}
	if DedupKey(a) != DedupKey(b) {
		t.Fatal("同路径同文档应同键")
	}
	// 同名文件不同目录：只比文件名会误判重复。
	c := model.Window{Path: "/y/report.md", DocID: "d1"}
	if DedupKey(a) == DedupKey(c) {
		t.Fatal("同名不同目录应不同键")
	}
	// 同一路径不同文档标识：互不合并。
	d := model.Window{Path: "/x/report.md", DocID: "d2"}
	if DedupKey(a) == DedupKey(d) {
		t.Fatal("同路径不同文档应不同键")
	}
	// 非文档窗口不参与去重。
	if DedupKey(model.Window{ID: "main"}) != "" {
		t.Fatal("非文档窗口去重键应为空")
	}
}

// TestDedupKeyDistinctWindows 键不同的窗口在合并恢复后各占一个窗口。
func TestDedupKeyDistinctWindows(t *testing.T) {
	m := New(testScreen)
	snap := []model.Window{
		{ID: "doc-1", Title: "report.md", Kind: "doc", Visible: true, Path: "/x/report.md", DocID: "d1", Bounds: model.Rect{X: 1, Y: 1, W: 640, H: 480}},
	}
	cli := []model.Window{
		cliOpen("cli-0", "/y/report.md", "d1", "report.md", model.Rect{X: 2, Y: 2, W: 640, H: 480}), // 同名不同目录
		cliOpen("cli-1", "/x/report.md", "d2", "report.md", model.Rect{X: 3, Y: 3, W: 640, H: 480}), // 同路径不同文档
	}
	_, opened := m.RestoreMerged(snap, cli)
	if opened != 2 {
		t.Fatalf("键不同应各开各的，新开 2，实得 %d", opened)
	}
	if diff := countWindows(m) - 3; diff != 0 {
		t.Fatalf("去重后窗口数与期望的差值应为 0，实得 %d", diff)
	}
}
