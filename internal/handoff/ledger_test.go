package handoff

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"godesktop/internal/model"
	"godesktop/internal/window"
)

// TestLedgerLossRatioIsSixtyPercent 锁定事故统计口径：
// 20 条第二次启动记录中 12 条携带参数；不带转交时这 12 条全部丢参，
// 12/20 = 60%（按全部记录计），或 12/12 = 100% 的参数类记录丢失。
func TestLedgerLossRatioIsSixtyPercent(t *testing.T) {
	root := t.TempDir()
	cases := BuildLedger(root)
	if len(cases) != 20 {
		t.Fatalf("台账应为 20 条，实为 %d", len(cases))
	}
	carries, local := 0, 0
	for _, c := range cases {
		if c.Carries {
			carries++
		}
		if c.Local {
			local++
		}
	}
	if carries != 12 || local != 5 {
		t.Fatalf("携带参数 %d 条、本地命令 %d 条，应为 12/5", carries, local)
	}

	base := EvaluateBaseline(cases)
	lost := 0
	for _, r := range base {
		if r.ParamsLost {
			lost++
		}
	}
	if lost != 12 {
		t.Fatalf("不带转交应丢失 12 条参数记录，实为 %d", lost)
	}
	if rate := float64(lost) / float64(len(cases)); rate != 0.6 {
		t.Fatalf("参数丢失占比应为 0.6，实为 %.2f", rate)
	}
}

// TestLedgerHandoffPipeline 对 20 条记录跑真实 socket 通道：
// 每条通道记录都必须拿到回执，且关键打开方式的逐条结果符合预期。
func TestLedgerHandoffPipeline(t *testing.T) {
	root := t.TempDir()
	if err := PrepareFixtures(root); err != nil {
		t.Fatalf("PrepareFixtures: %v", err)
	}
	cases := BuildLedger(root)

	sock := filepath.Join(root, SocketName)
	d := NewDispatcher(window.New(model.Rect{X: 0, Y: 0, W: 1920, H: 1080}), nil)
	srv, err := Listen(sock, d.Handle)
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	go func() { _ = srv.Serve() }()
	defer srv.Close()

	rows := RunLedger(context.Background(), cases, sock, 3*time.Second)
	tally := TallyRows(rows)
	if tally.HandoffFailed != 0 {
		for _, r := range rows {
			if r.Handoff.Err != "" {
				t.Errorf("记录 %s 通道失败: %s", r.Case.ID, r.Handoff.Err)
			}
		}
		t.Fatalf("存在通道失败记录")
	}
	if tally.HandoffAcked != 20 {
		t.Fatalf("20 条记录都应有回执/本地处理标记，实为 %d", tally.HandoffAcked)
	}
	if tally.BaselineLost != 12 || tally.BaselineLossRate != 0.6 {
		t.Fatalf("汇总口径错: %+v", tally)
	}

	byID := map[string]Row{}
	for _, r := range rows {
		byID[r.Case.ID] = r
	}

	// L11：相对路径 + CWD -> 解析到 docs/report.pdf 并 opened。
	l11 := byID["L11"].Handoff.Receipt
	if it := itemByStatus(*l11, "opened"); it == nil || it.Target != filepath.Join(root, "docs", "report.pdf") {
		t.Fatalf("L11 相对路径+CWD 应正确打开: %+v", l11.Items)
	}

	// L13：多文件 2 开 1 拒（c.txt 不在白名单），拒绝必须带原因。
	l13 := byID["L13"].Handoff.Receipt
	var opened, rejected int
	for _, it := range l13.Items {
		switch it.Status {
		case "opened":
			opened++
		case "rejected":
			rejected++
			if it.Reason == "" {
				t.Fatal("L13 拒绝项必须带原因回执")
			}
		}
	}
	if opened != 2 || rejected != 1 {
		t.Fatalf("L13 应为 2 开 1 拒，实为 %d/%d: %+v", opened, rejected, l13.Items)
	}

	// L14：目录 -> dir: 窗口。
	l14 := byID["L14"].Handoff.Receipt
	if it := itemByStatus(*l14, "opened"); it == nil || it.Kind != "dir" {
		t.Fatalf("L14 目录应打开文件夹窗口: %+v", l14.Items)
	}

	// L15：--new-window -> 独立 file:<hash> 窗口且在顶层。
	l15 := byID["L15"].Handoff.Receipt
	pdf := filepath.Join(root, "invoices", "2026-11.pdf")
	wantWin := "file:" + hashOf(pdf)
	if len(l15.OpenedWindows) != 1 || l15.OpenedWindows[0] != wantWin {
		t.Fatalf("L15 应打开窗口 %s，回执窗口=%v", wantWin, l15.OpenedWindows)
	}
	// 台账后续 L16/L17 会改变顶层，这里只校验独立新窗口确实在栈中；
	// “new-window 后立即置顶”由 TestWitnessActionRequired 即时断言。
	exists := false
	for _, w := range d.Wins.Snapshot() {
		if w.ID == wantWin {
			exists = true
		}
	}
	if !exists {
		t.Fatalf("L15 的独立新窗口 %s 应在窗口栈中", wantWin)
	}

	// L17：--activate -> main 置顶。
	l17 := byID["L17"].Handoff.Receipt
	if len(l17.OpenedWindows) != 1 || l17.OpenedWindows[0] != "main" {
		t.Fatalf("L17 activate 应聚焦 main: %+v", l17.OpenedWindows)
	}

	// L18：深链 -> deep/notice.pdf opened(kind=uri)。
	l18 := byID["L18"].Handoff.Receipt
	if it := itemByStatus(*l18, "opened"); it == nil || it.Target != filepath.Join(root, "deep", "notice.pdf") || it.Kind != "uri" {
		t.Fatalf("L18 深链应解析打开: %+v", l18.Items)
	}

	// L19："--" 后的连字符文件名必须被当作路径并打开。
	l19 := byID["L19"].Handoff.Receipt
	if it := itemByStatus(*l19, "opened"); it == nil || it.Target != filepath.Join(root, "weird", "-weird-report.pdf") {
		t.Fatalf("L19 连字符文件名应打开: %+v", l19.Items)
	}

	// Markdown 报告应包含 60% 口径与全部记录 ID。
	md := RenderStatsMarkdown(rows, tally)
	for _, id := range []string{"L01", "L09", "L13", "L15", "L18", "L20"} {
		if !strings.Contains(md, id) {
			t.Fatalf("报告缺少记录 %s", id)
		}
	}
	if !strings.Contains(md, "60%") {
		t.Fatalf("报告应写明 60%% 丢失占比")
	}
}
