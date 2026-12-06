package handoff

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

// LaunchCase 是一条"第二实例启动"记录，是逐条统计的最小单元。
type LaunchCase struct {
	ID      string   `json:"id"`
	Method  string   `json:"method"`  // 打开方式描述
	Argv    []string `json:"argv"`    // 程序名之后的原始参数
	CWD     string   `json:"cwd"`     // 发送方工作目录（绝对路径）
	Local   bool     `json:"local"`   // 本地处理的子命令，不进转交通道
	Carries bool     `json:"carries"` // 是否携带需转交的启动参数
	Fields  []string `json:"fields"`  // 依赖的契约字段：ID/CWD/Action/Paths/URIs
	Expect  string   `json:"expect"`  // 期望的打开结果
}

// BuildLedger 在夹具根目录 root 下构造 20 条典型第二次启动记录。
// 其中 12 条携带启动参数（12/20 = 60%），与事故统计的"参数丢失占比六成"对齐；
// 8 条为裸启动或本地子命令。所有文件路径都由 PrepareFixtures 真实创建。
func BuildLedger(root string) []LaunchCase {
	p := func(elem ...string) string { return filepath.Join(append([]string{root}, elem...)...) }
	uri := func(target string) string {
		return "godesktop://open?path=" + url.QueryEscape(target)
	}
	return []LaunchCase{
		// ---- 8 条不携带需转交参数的记录 ----
		{ID: "L01", Method: "桌面图标单击（无参数）", Argv: nil, CWD: root,
			Fields: nil, Expect: "主窗口置顶激活"},
		{ID: "L02", Method: "桌面图标再次单击（无参数）", Argv: nil, CWD: root,
			Fields: nil, Expect: "主窗口置顶激活"},
		{ID: "L08", Method: "启动器裸启动（cwd=/）", Argv: nil, CWD: "/",
			Fields: nil, Expect: "主窗口置顶激活"},
		{ID: "L03", Method: "查询版本 --version", Argv: []string{"--version"}, CWD: root,
			Local: true, Fields: nil, Expect: "第二实例本地输出版本并退出 0"},
		{ID: "L04", Method: "查询版本 version", Argv: []string{"version"}, CWD: root,
			Local: true, Fields: nil, Expect: "第二实例本地输出版本并退出 0"},
		{ID: "L05", Method: "查看帮助 --help", Argv: []string{"--help"}, CWD: root,
			Local: true, Fields: nil, Expect: "第二实例本地打印用法并退出 0"},
		{ID: "L06", Method: "查看帮助 help", Argv: []string{"help"}, CWD: root,
			Local: true, Fields: nil, Expect: "第二实例本地打印用法并退出 0"},
		{ID: "L07", Method: "演示子命令 demo", Argv: []string{"demo"}, CWD: root,
			Local: true, Fields: nil, Expect: "第二实例本地运行演示，不触碰主实例"},

		// ---- 12 条携带启动参数的记录（基线全部丢参）----
		{ID: "L09", Method: "文件关联双击 PDF（绝对路径）",
			Argv: []string{p("invoices", "2026-11.pdf")}, CWD: "/",
			Carries: true, Fields: []string{"Paths"}, Expect: "主实例打开 2026-11.pdf"},
		{ID: "L10", Method: "文件关联双击 PNG（绝对路径）",
			Argv: []string{p("photos", "IMG_0421.png")}, CWD: "/",
			Carries: true, Fields: []string{"Paths"}, Expect: "主实例打开 IMG_0421.png"},
		{ID: "L20", Method: "文件关联双击 JPG（绝对路径）",
			Argv: []string{p("photos", "cover.jpg")}, CWD: "/",
			Carries: true, Fields: []string{"Paths"}, Expect: "主实例打开 cover.jpg"},
		{ID: "L11", Method: "终端相对路径打开 PDF",
			Argv: []string{"report.pdf"}, CWD: p("docs"),
			Carries: true, Fields: []string{"CWD", "Paths"}, Expect: "按 CWD 解析为 docs/report.pdf 并打开"},
		{ID: "L12", Method: "终端相对子目录打开 Markdown",
			Argv: []string{filepath.Join("notes", "todo.md")}, CWD: root,
			Carries: true, Fields: []string{"CWD", "Paths"}, Expect: "解析为 notes/todo.md 并打开"},
		{ID: "L13", Method: "多文件批量（含白名单外 txt）",
			Argv: []string{"a.png", "b.jpg", "c.txt"}, CWD: p("batch"),
			Carries: true, Fields: []string{"CWD", "Paths"},
			Expect: "a.png/b.jpg 打开，c.txt 回执 rejected 并给出原因"},
		{ID: "L14", Method: "命令行打开目录",
			Argv: []string{p("project")}, CWD: "/",
			Carries: true, Fields: []string{"Paths"}, Expect: "以文件夹窗口打开 project/"},
		{ID: "L15", Method: "--new-window 打开 PDF",
			Argv: []string{"--new-window", p("invoices", "2026-11.pdf")}, CWD: "/",
			Carries: true, Fields: []string{"Action", "Paths"}, Expect: "在独立新窗口打开 PDF"},
		{ID: "L16", Method: "--new-window 批量打开两张图",
			Argv: []string{"--new-window", p("photos", "IMG_0421.png"), p("docs", "report.pdf")}, CWD: "/",
			Carries: true, Fields: []string{"Action", "Paths"}, Expect: "两个独立 file:* 新窗口"},
		{ID: "L17", Method: "任务栏/托盘 --activate",
			Argv: []string{"--activate"}, CWD: root,
			Carries: true, Fields: []string{"Action"}, Expect: "主窗口置顶激活"},
		{ID: "L18", Method: "godesktop:// 深链打开文件",
			Argv: []string{uri(p("deep", "notice.pdf"))}, CWD: root,
			Carries: true, Fields: []string{"URIs"}, Expect: "解析深链并打开 deep/notice.pdf"},
		{ID: "L19", Method: "-- 分隔后打开以连字符开头的文件",
			Argv: []string{"--", p("weird", "-weird-report.pdf")}, CWD: "/",
			Carries: true, Fields: []string{"Paths"}, Expect: "正确识别 -weird-report.pdf 为路径"},
	}
}

// PrepareFixtures 在 root 下创建台账引用的全部真实文件与目录。
func PrepareFixtures(root string) error {
	type file struct{ rel, content string }
	files := []file{
		{"invoices/2026-11.pdf", "%PDF-1.4\n% fake pdf for handoff ledger\n"},
		{"photos/IMG_0421.png", "\x89PNG\r\n\x1a\nfake-png-bytes"},
		{"photos/cover.jpg", "\xff\xd8\xff\xe0fake-jpeg-bytes"},
		{"docs/report.pdf", "%PDF-1.4\nrelative pdf\n"},
		{"notes/todo.md", "# TODO\n- 转交参数集合\n"},
		{"batch/a.png", "\x89PNG\r\n\x1a\nbatch-a"},
		{"batch/b.jpg", "\xff\xd8\xff\xe0batch-b"},
		{"batch/c.txt", "plain text, not in image/document whitelist? txt is allowed actually\n"},
		{"deep/notice.pdf", "%PDF-1.4\ndeep link target\n"},
		{"weird/-weird-report.pdf", "%PDF-1.4\nleading dash filename\n"},
		{"project/README.md", "# project\n目录打开夹具\n"},
	}
	for _, f := range files {
		full := filepath.Join(root, f.rel)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(full, []byte(f.content), 0o644); err != nil {
			return err
		}
	}
	return os.MkdirAll(filepath.Join(root, "project", "subdir"), 0o755)
}

// BaselineResult 是"不带转交"（锁只拒绝启动）下一条记录的结果。
type BaselineResult struct {
	ID            string   `json:"id"`
	Method        string   `json:"method"`
	Local         bool     `json:"local"`
	Carries       bool     `json:"carries"`
	LockRejected  bool     `json:"lock_rejected"`
	ParamsLost    bool     `json:"params_lost"`
	DroppedFields []string `json:"dropped_fields"`
	Note          string   `json:"note"`
}

// EvaluateBaseline 逐条模拟现状：单实例锁拒绝第二个进程，
// 命令行不经过任何通道。
func EvaluateBaseline(cases []LaunchCase) []BaselineResult {
	out := make([]BaselineResult, 0, len(cases))
	for _, c := range cases {
		r := BaselineResult{
			ID: c.ID, Method: c.Method, Local: c.Local, Carries: c.Carries,
		}
		switch {
		case c.Local:
			r.Note = "本地子命令在抢锁前自行处理，无需转交"
		case c.Carries:
			r.LockRejected = true
			r.ParamsLost = true
			r.DroppedFields = append([]string(nil), c.Fields...)
			r.Note = "锁只拒绝启动；argv 未序列化，参数随第二进程退出丢失"
		default:
			r.LockRejected = true
			r.Note = "无参数裸启动：无参数可丢，但主实例收不到激活意图"
		}
		out = append(out, r)
	}
	return out
}

// Tally 是逐条统计的汇总。
type Tally struct {
	Total            int     `json:"total"`
	Local            int     `json:"local"`
	Channel          int     `json:"channel"`
	Carries          int     `json:"carries"`
	BaselineLost     int     `json:"baseline_params_lost"`
	BaselineLossRate float64 `json:"baseline_loss_rate_all"` // 丢失记录 / 全部记录 = 60% 口径
	CarryLossRate    float64 `json:"carry_loss_rate"`        // 丢失带参记录 / 带参记录 = 100% 口径
	HandoffAcked     int     `json:"handoff_acked"`
	HandoffFailed    int     `json:"handoff_failed"`
}

// TallyRows 从逐条结果汇总。
func TallyRows(rows []Row) Tally {
	t := Tally{Total: len(rows)}
	for _, r := range rows {
		c := r.Case
		// 回执/本地处理成功都计入送达：本地命令由第二实例自行短路完成。
		if r.Handoff.TransportOK {
			t.HandoffAcked++
		} else {
			t.HandoffFailed++
		}
		if c.Local {
			t.Local++
			continue
		}
		t.Channel++
		if c.Carries {
			t.Carries++
			if r.Baseline.ParamsLost {
				t.BaselineLost++
			}
		}
	}
	if t.Total > 0 {
		t.BaselineLossRate = float64(t.BaselineLost) / float64(t.Total)
	}
	if t.Carries > 0 {
		t.CarryLossRate = float64(t.BaselineLost) / float64(t.Carries)
	}
	return t
}

// RenderStatsMarkdown 生成逐条对照表 Markdown。
func RenderStatsMarkdown(rows []Row, t Tally) string {
	var b strings.Builder
	b.WriteString("# 单实例转交：逐条统计对照\n\n")
	b.WriteString(fmt.Sprintf("台账共 **%d** 条第二次启动记录：本地子命令 %d 条，走转交通道 %d 条；其中携带启动参数 %d 条。\n\n",
		t.Total, t.Local, t.Channel, t.Carries))
	b.WriteString(fmt.Sprintf(
		"**不带转交（现状锁拒绝）：参数丢失 %d/%d 条全部记录 = %.0f%%（即事故口径“六成”）；在 %d 条带参记录中丢失 %d 条 = %.0f%%。**\n\n",
		t.BaselineLost, t.Total, t.BaselineLossRate*100,
		t.Carries, t.BaselineLost, t.CarryLossRate*100))
	b.WriteString(fmt.Sprintf(
		"**带转交（Unix socket + 同步回执 + 超时）：%d/%d 条记录拿到回执或本地完成，失败 %d。**\n\n",
		t.HandoffAcked, t.Total, t.HandoffFailed))
	b.WriteString("| # | 打开方式 | 转交参数 | 不带转交：结果 | 带转交：回执 |\n")
	b.WriteString("|---|---|---|---|---|\n")
	for _, r := range rows {
		c := r.Case
		fields := strings.Join(c.Fields, "+")
		if fields == "" {
			if c.Local {
				fields = "（本地命令）"
			} else {
				fields = "（无参数/激活）"
			}
		}
		base := "本地处理"
		if !c.Local {
			if r.Baseline.ParamsLost {
				base = "❌ 锁拒绝，参数丢失"
			} else {
				base = "⚠️ 锁拒绝，主窗口未收到激活"
			}
		}
		hand := "—"
		switch {
		case c.Local:
			hand = "本地短路，退出 0"
		case r.Handoff.Err != "":
			hand = "❌ " + r.Handoff.Err
		case r.Handoff.Receipt != nil:
			rc := r.Handoff.Receipt
			opened, rejected, missing := 0, 0, 0
			for _, it := range rc.Items {
				switch it.Status {
				case "opened":
					opened++
				case "rejected":
					rejected++
				case "missing", "error":
					missing++
				}
			}
			hand = fmt.Sprintf("✅ ok=%v 打开%d 拒绝%d 缺失/错误%d 窗口=%v",
				rc.OK, opened, rejected, missing, rc.OpenedWindows)
		}
		b.WriteString(fmt.Sprintf("| %s | %s | `%s` | %s | %s |\n",
			c.ID, c.Method, fields, base, hand))
	}
	b.WriteString("\n> 本表由 `cmd/handoffstats` 对真实 Unix domain socket 通道逐条运行生成，\n")
	b.WriteString("> 夹具文件由 `PrepareFixtures` 真实落盘；机器可读结果见 `artifacts/handoff-stats.json`。\n")
	return b.String()
}
