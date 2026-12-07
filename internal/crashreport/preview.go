package crashreport

import (
	"fmt"
	"strings"

	"godesktop/internal/redact"
)

// Check 是预览闸门中的一项检查。
type Check struct {
	Name   string `json:"name"`
	OK     bool   `json:"ok"`
	Detail string `json:"detail"`
}

// PreviewResult 是“上传前本地预览”的结论。OK 为 false 时调用方必须阻止上传。
type PreviewResult struct {
	OK                bool     `json:"ok"`
	Checks            []Check  `json:"checks"`
	FrameCountBefore  int      `json:"frame_count_before"`
	FrameCountAfter   int      `json:"frame_count_after"`
	SensitiveLeaves   int      `json:"sensitive_leaves"`
	ResidualLeaks     int      `json:"residual_leaks"`
	ResidualSensitive int      `json:"residual_sensitive_leaves"`
	BlockReasons      []string `json:"block_reasons,omitempty"`
}

// Preview 在上传前对脱敏结果做本地预览与硬核对：
// 栈帧数量与定位要素必须完整、残留敏感模式必须为零、窗口标题必须干净。
func Preview(raw, red *Report, audit *Audit) *PreviewResult {
	pr := &PreviewResult{
		FrameCountBefore:  countFrames(raw),
		FrameCountAfter:   countFrames(red),
		SensitiveLeaves:   audit.SensitiveLeaves,
		ResidualLeaks:     len(audit.ResidualLeakHits),
		ResidualSensitive: audit.ResidualSensitive,
	}

	add := func(name string, ok bool, detail string) {
		pr.Checks = append(pr.Checks, Check{Name: name, OK: ok, Detail: detail})
		if !ok {
			pr.BlockReasons = append(pr.BlockReasons, fmt.Sprintf("%s：%s", name, detail))
		}
	}

	// 1. 栈帧一帧都不能少。
	add("栈帧数量一致", pr.FrameCountBefore > 0 && pr.FrameCountBefore == pr.FrameCountAfter,
		fmt.Sprintf("原始 %d 帧 / 脱敏后 %d 帧", pr.FrameCountBefore, pr.FrameCountAfter))

	// 2. 每一帧的函数、行号保留，文件坐标仍非空且不含用户路径。
	badFrames := 0
	totalFrames := 0
	rf := flattenFrames(raw)
	af := flattenFrames(red)
	for i := range rf {
		if i >= len(af) {
			badFrames++
			continue
		}
		totalFrames++
		a, b := rf[i], af[i]
		switch {
		case a.Function == "" || a.Function != b.Function:
			badFrames++
		case a.Line <= 0 || a.Line != b.Line:
			badFrames++
		case b.File == "":
			badFrames++
		case strings.Contains(b.File, "/home/") || strings.Contains(b.File, "/Users/") || strings.Contains(strings.ToLower(b.File), `\users\`):
			badFrames++
		}
	}
	add("帧定位要素完整（函数/行号/坐标）", badFrames == 0,
		fmt.Sprintf("%d/%d 帧通过；异常 %d 帧", totalFrames-badFrames, totalFrames, badFrames))

	// 3. 模块数量与版本完整。
	badMods := 0
	for i, m := range raw.Modules {
		if i >= len(red.Modules) || red.Modules[i].Name != m.Name || red.Modules[i].Version != m.Version || m.Version == "" {
			badMods++
		}
	}
	add("模块名与版本保留", len(raw.Modules) > 0 && badMods == 0,
		fmt.Sprintf("原始 %d 个模块，异常 %d 个", len(raw.Modules), badMods))

	// 4. 脱敏全文残留泄漏模式为零。
	if pr.ResidualLeaks == 0 {
		add("残留敏感模式扫描", true, "脱敏 JSON 中未检出路径/邮箱/密钥/IP 模式")
	} else {
		kinds := map[redact.LeakKind]int{}
		for _, l := range audit.ResidualLeakHits {
			kinds[l.Kind]++
		}
		add("残留敏感模式扫描", false, fmt.Sprintf("仍有 %d 处命中：%v", pr.ResidualLeaks, kinds))
	}

	// 5. 字段级复分类：脱敏后不应再有被判为敏感的叶子。
	add("敏感字段全部处置", pr.ResidualSensitive == 0,
		fmt.Sprintf("原始敏感叶子 %d 个，脱敏后残留 %d 个", pr.SensitiveLeaves, pr.ResidualSensitive))

	// 6. 窗口标题不得携带路径泄漏。
	titleLeaks := redact.FindLeaks(red.Window.Title)
	titleOK := len(titleLeaks) == 0
	add("窗口标题已去路径", titleOK,
		fmt.Sprintf("标题=%q，泄漏命中 %d", red.Window.Title, len(titleLeaks)))

	pr.OK = len(pr.BlockReasons) == 0
	return pr
}

// RenderPreview 把预览结论渲染成纯文本，供终端与 preview.txt 使用。
func RenderPreview(pr *PreviewResult, red *Report) string {
	var b strings.Builder
	b.WriteString("=== 崩溃转储脱敏预览（上传前本地核对）===\n")
	fmt.Fprintf(&b, "栈帧：%d -> %d；敏感字段：%d；残留泄漏命中：%d；残留敏感叶子：%d\n",
		pr.FrameCountBefore, pr.FrameCountAfter, pr.SensitiveLeaves, pr.ResidualLeaks, pr.ResidualSensitive)
	b.WriteString("\n检查项：\n")
	for _, c := range pr.Checks {
		mark := "[PASS]"
		if !c.OK {
			mark = "[FAIL]"
		}
		fmt.Fprintf(&b, "  %s %s — %s\n", mark, c.Name, c.Detail)
	}
	b.WriteString("\n脱敏后栈帧坐标（定位线索）：\n")
	for ti, t := range red.Threads {
		fmt.Fprintf(&b, "  线程 %d (%s)：\n", t.ID, t.State)
		for _, f := range t.Frames {
			fmt.Fprintf(&b, "    #%d %s %s:%d (%s)\n", f.Index, f.Function, f.File, f.Line, f.Module)
		}
		_ = ti
	}
	b.WriteString("\n脱敏后模块版本：\n")
	for _, m := range red.Modules {
		fmt.Fprintf(&b, "  - %s %s path=%s debug=%s\n", m.Name, m.Version, m.Path, m.DebugID)
	}
	if pr.OK {
		b.WriteString("\n结论：预览通过，脱敏版允许上传；原始版严禁离开本机。\n")
	} else {
		b.WriteString("\n结论：预览未通过，已阻止上传，请检查上面的 FAIL 项。\n")
	}
	return b.String()
}
