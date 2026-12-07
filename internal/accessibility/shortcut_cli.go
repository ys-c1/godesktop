package accessibility

import (
	"fmt"
	"io"
	"strings"
)

// RunShortcutCLI 运行快捷键播报审计并把报告写到 out。
//
// 参数支持 --lang zh-CN|en-US（默认 zh-CN，短写 zh/en 也接受）。
// 报告始终输出两语言对照；任一证据断言失败时返回 1，供 CI 判定。
func RunShortcutCLI(args []string, out io.Writer) int {
	lang := LocaleZH
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--lang" && i+1 < len(args):
			lang = normalizeShortcutLocale(args[i+1])
			i++
		case strings.HasPrefix(a, "--lang="):
			lang = normalizeShortcutLocale(strings.TrimPrefix(a, "--lang="))
		}
	}
	if lang != LocaleZH && lang != LocaleEN {
		fmt.Fprintf(out, "未知语言 %q（支持 zh-CN / en-US，或短写 zh / en）\n", lang)
		return 2
	}

	panel := ShortcutPanel()
	required := RequiredShortcutSet(panel)
	reg := NewBindings()

	var b strings.Builder
	p := func(format string, a ...any) { fmt.Fprintf(&b, format+"\n", a...) }

	p("godesktop 快捷键可访问描述审计（视觉标签 vs 进入描述）")
	p("语言参数: %s；走查面板控件: %d；容器: 2", lang, len(panel))
	p("口径: 确定性规则判定（非真机读屏采样）；六成为题面两版走查的现场口径，本审计在同一面板上复算。")
	p("")

	// [1] 必须播报快捷键的控件集合
	p("[1] 必须播报快捷键的控件集合：%d 个（带快捷键的全部控件，按钮与菜单项都算）", len(required))
	p("")
	rows := [][]string{{"容器", "控件ID", "角色", "名称 zh", "名称 en", "键位(规范串)", "播报 zh", "播报 en"}}
	for _, c := range required {
		rows = append(rows, []string{
			c.Container, c.ID, string(c.Role), c.NameZH, c.NameEN,
			c.Chord.Canonical(),
			Announcement(c, ModeDescribed, LocaleZH, reg),
			Announcement(c, ModeDescribed, LocaleEN, reg),
		})
	}
	p("%s", renderShortcutTable(rows))
	p("")
	p("  准入规则: 只要控件在界面上呈现了快捷键（Chord 非零），键位就必须写进可访问描述；")
	p("  没有快捷键的 4 个控件不进集合，避免给读屏用户增加无意义朗读。")
	p("")

	// [2] 两版对比：不知道快捷键占比 / 误按次数 / 朗读时长
	p("[2] 只写标签 与 进入描述 两版对比（同一 10 控件面板）")
	p("")
	compareRows := [][]string{{"版本", "语言", "不知道快捷键", "误按次数(600次操作)", "朗读总时长"}}
	for _, q := range Compare(panel, reg) {
		compareRows = append(compareRows, []string{
			modeCN(q.Mode), string(q.Loc),
			fmt.Sprintf("%.0f%%", q.UnknownPc),
			fmt.Sprintf("%d", q.Mispress),
			fmt.Sprintf("%dms", q.ReadMS),
		})
	}
	p("%s", renderShortcutTable(compareRows))
	p("")
	p("  误按口径: 不知道键位的人每次操作按错概率 30%%，知道后 5%%；6 个带键控件各操作 100 次。")
	p("")

	// [3] 差值核对
	zhBefore := MeasureRead(panel, ModeLabelOnly, LocaleZH, reg)
	zhAfter := MeasureRead(panel, ModeDescribed, LocaleZH, reg)
	enBefore := MeasureRead(panel, ModeLabelOnly, LocaleEN, reg)
	enAfter := MeasureRead(panel, ModeDescribed, LocaleEN, reg)
	p("[3] 差值核对")
	p("  不知道快捷键占比: %.0f%% → %.0f%%，Δ = %.0f 个百分点（题面锚点六成，规则复算一致）",
		UnknownRatePercent(panel, ModeLabelOnly, reg), UnknownRatePercent(panel, ModeDescribed, reg),
		UnknownRatePercent(panel, ModeLabelOnly, reg)-UnknownRatePercent(panel, ModeDescribed, reg))
	p("  误按次数: %d → %d，Δ = %d 次（全面板 600 次操作口径）",
		MispressTotal(panel, ModeLabelOnly, reg), MispressTotal(panel, ModeDescribed, reg), MispressSaved(panel, reg))
	p("  朗读时长 zh: %dms → %dms，Δ = +%dms（平均每条 +%dms）",
		zhBefore.Total, zhAfter.Total, zhAfter.Total-zhBefore.Total, OverheadMS(panel, LocaleZH, reg))
	p("  朗读时长 en: %dms → %dms，Δ = +%dms（平均每条 +%dms）",
		enBefore.Total, enAfter.Total, enAfter.Total-enBefore.Total, OverheadMS(panel, LocaleEN, reg))
	p("  权衡: 补描述用每次多读约 %.1f 秒，换全面板少 %d 次误按；误按的代价（撤销/误删）远高于一次短句。",
		float64(OverheadMS(panel, LocaleZH, reg))/1000, MispressSaved(panel, reg))
	p("")

	// [4] 本地化
	p("[4] 快捷键随语言本地化（不得向中文用户播报英文键名）")
	p("")
	locRows := [][]string{{"键位", "播报 zh", "播报 en", "检查"}}
	for _, c := range required {
		zh := SpeakChord(c.Chord, LocaleZH)
		en := SpeakChord(c.Chord, LocaleEN)
		bad := latinKeyInChinese(zh)
		mark := "PASS"
		if bad != "" {
			mark = "FAIL 混入英文键名: " + bad
		}
		locRows = append(locRows, []string{c.Chord.Canonical(), zh, en, mark})
	}
	p("%s", renderShortcutTable(locRows))
	p("")

	// [5] 自定义与菜单刷新
	p("[5] 自定义键位：播报随绑定表实时更新，菜单每次打开都现算")
	p("")
	p("  默认 main.save 描述: %q", Announcement(panel[1], ModeDescribed, LocaleZH, reg))
	_, _ = reg.Rebind("main.save", "Ctrl+Alt+S")
	p("  改绑 Ctrl+Alt+S 后  : %q", Announcement(panel[1], ModeDescribed, LocaleZH, reg))
	menu := AppTrayMenu()
	op1 := menu.Open(ModeDescribed, LocaleZH, reg, 1)
	p("  菜单第1次打开 tray.exit: %q", op1.FindAnchor(menu.Items, "tray.exit"))
	_, _ = reg.Rebind("tray.exit", "Alt+F4")
	op2 := menu.Open(ModeDescribed, LocaleZH, reg, 2)
	p("  改键后第2次打开 tray.exit: %q", op2.FindAnchor(menu.Items, "tray.exit"))
	p("")
	_, _ = reg.Rebind("main.save", "Ctrl+S")
	_, _ = reg.Rebind("tray.exit", "Ctrl+Q")

	// [6] 证据断言
	checks := shortcutChecks(panel, required, reg)
	failed := 0
	p("[6] 证据断言")
	for _, c := range checks {
		mark := "PASS"
		if !c.ok {
			mark = "FAIL"
			failed++
		}
		p("  [%s] %s — %s", mark, c.name, c.detail)
	}
	p("")
	if failed == 0 {
		p("shortcutaudit: 全部证据断言通过（%d 项）", len(checks))
	} else {
		p("shortcutaudit: %d/%d 项断言失败", failed, len(checks))
	}

	fmt.Fprint(out, b.String())
	if failed > 0 {
		return 1
	}
	return 0
}

type shortcutCheck struct {
	name   string
	ok     bool
	detail string
}

func shortcutChecks(panel, required []ShortcutControl, reg *Bindings) []shortcutCheck {
	var checks []shortcutCheck
	add := func(name string, ok bool, detail string) {
		checks = append(checks, shortcutCheck{name: name, ok: ok, detail: detail})
	}

	add("必须播报集合为 6 个", len(required) == 6, fmt.Sprintf("实际 %d", len(required)))
	add("只写标签版不知道占比=60%", UnknownRatePercent(panel, ModeLabelOnly, reg) == 60,
		fmt.Sprintf("%.1f%%", UnknownRatePercent(panel, ModeLabelOnly, reg)))
	add("进入描述版不知道占比=0%", UnknownRatePercent(panel, ModeDescribed, reg) == 0,
		fmt.Sprintf("%.1f%%", UnknownRatePercent(panel, ModeDescribed, reg)))
	add("补描述后误按减少 150 次", MispressSaved(panel, reg) == 150,
		fmt.Sprintf("%d", MispressSaved(panel, reg)))

	for _, loc := range []Locale{LocaleZH, LocaleEN} {
		ok, maxClause, avg, reasons := ShortcutBudgetOK(panel, loc, reg)
		add(fmt.Sprintf("%s 朗读预算内（单条≤%dms 平均新增≤%dms）", loc, MaxShortcutClauseMS, MaxAverageOverheadMS),
			ok, fmt.Sprintf("单条 %dms 平均新增 %dms %s", maxClause, avg, strings.Join(reasons, "; ")))
	}

	allZH := true
	for _, c := range required {
		if latinKeyInChinese(SpeakChord(c.Chord, LocaleZH)) != "" {
			allZH = false
		}
	}
	add("中文播报不含英文键名", allZH, "全部 6 个键位的中文口语名均为中文")

	add("全部带键控件描述含“快捷键”短句", allHasClause(required, reg),
		fmt.Sprintf("%d 个控件", len(required)))

	// 改键后描述立即变化。
	before := Announcement(panel[1], ModeDescribed, LocaleZH, reg)
	_, err := reg.Rebind("main.save", "Ctrl+Alt+S")
	after := Announcement(panel[1], ModeDescribed, LocaleZH, reg)
	add("改键后描述立即更新", err == nil && before != after && strings.Contains(after, "Alt"),
		fmt.Sprintf("before=%q after=%q", before, after))
	_, _ = reg.Rebind("main.save", "Ctrl+S")

	// 菜单每次打开现算。
	menu := AppTrayMenu()
	first := menu.Open(ModeDescribed, LocaleZH, reg, 1)
	_, _ = reg.Rebind("tray.exit", "Alt+F4")
	second := menu.Open(ModeDescribed, LocaleZH, reg, 2)
	add("菜单改键后下一次打开即生效",
		strings.Contains(first.FindAnchor(menu.Items, "tray.exit"), "Ctrl 加 Q") &&
			strings.Contains(second.FindAnchor(menu.Items, "tray.exit"), "Alt 加 F4"),
		fmt.Sprintf("第1次=%q 第2次=%q",
			first.FindAnchor(menu.Items, "tray.exit"), second.FindAnchor(menu.Items, "tray.exit")))
	_, _ = reg.Rebind("tray.exit", "Ctrl+Q")

	// 无快捷键控件不塞入播报。
	noExtra := true
	for _, c := range panel {
		if c.Chord.Zero() && Announcement(c, ModeDescribed, LocaleZH, reg) != c.NameZH {
			noExtra = false
		}
	}
	add("无快捷键控件不被强行播报", noExtra, "")

	return checks
}

func allHasClause(cs []ShortcutControl, reg *Bindings) bool {
	for _, c := range cs {
		if !strings.Contains(Announcement(c, ModeDescribed, LocaleZH, reg), "快捷键") {
			return false
		}
	}
	return true
}

// latinKeyInChinese 返回中文播报里混入的英文键名；空串表示合规。
func latinKeyInChinese(s string) string {
	allowed := map[string]bool{
		"Ctrl": true, "Alt": true, "Shift": true, "Win": true,
	}
	for _, w := range strings.Fields(s) {
		if w == "加" || w == "" {
			continue
		}
		if allowed[w] {
			continue
		}
		hasLatin := false
		for _, r := range w {
			if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') {
				hasLatin = true
				break
			}
		}
		if hasLatin {
			// 单字母主键（S、Q）与功能键 F1–F24 在中文环境本来就按字母/符号读出，
			// 真正的英文键名是 “Space/Escape/Enter” 这类多字母词。
			if len([]rune(w)) > 1 && !isFunctionKey(w) {
				return w
			}
		}
	}
	return ""
}

// isFunctionKey 判 F1–F24；功能键在中文播报里保留 F 加数字，不算英文键名。
func isFunctionKey(w string) bool {
	if len(w) < 2 || w[0] != 'F' {
		return false
	}
	n := 0
	for _, r := range w[1:] {
		if r < '0' || r > '9' {
			return false
		}
		n = n*10 + int(r-'0')
	}
	return n >= 1 && n <= 24
}

func modeCN(m ShortcutMode) string {
	if m == ModeDescribed {
		return "进入描述"
	}
	return "只写标签"
}

func normalizeShortcutLocale(s string) Locale {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "zh", "zh-cn", "zh_cn", "zh-hans":
		return LocaleZH
	case "en", "en-us", "en_us", "en-gb":
		return LocaleEN
	default:
		return Locale(s)
	}
}

// renderShortcutTable 渲染按显示宽度对齐的等宽表格（CJK 占两列）。
func renderShortcutTable(rows [][]string) string {
	if len(rows) == 0 {
		return ""
	}
	cols := len(rows[0])
	widths := make([]int, cols)
	for _, row := range rows {
		for i := 0; i < cols && i < len(row); i++ {
			if w := shortcutDisplayWidth(row[i]); w > widths[i] {
				widths[i] = w
			}
		}
	}
	var b strings.Builder
	for _, row := range rows {
		cells := make([]string, cols)
		for i := 0; i < cols; i++ {
			cell := ""
			if i < len(row) {
				cell = row[i]
			}
			cells[i] = cell + strings.Repeat(" ", max(0, widths[i]-shortcutDisplayWidth(cell)))
		}
		b.WriteString("  " + strings.Join(cells, "  ") + "\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

func shortcutDisplayWidth(s string) int {
	w := 0
	for _, r := range s {
		if (r >= 0x1100 && r <= 0x115F) || (r >= 0x2E80 && r <= 0x303E) ||
			(r >= 0x3041 && r <= 0x33FF) || (r >= 0x3400 && r <= 0x4DBF) ||
			(r >= 0x4E00 && r <= 0x9FFF) || (r >= 0xAC00 && r <= 0xD7A3) ||
			(r >= 0xF900 && r <= 0xFAFF) || (r >= 0xFE30 && r <= 0xFE4F) ||
			(r >= 0xFF00 && r <= 0xFF60) || (r >= 0xFFE0 && r <= 0xFFE6) {
			w += 2
		} else {
			w++
		}
	}
	return w
}

func max(a, b int) int {
	if a > b {
		return a
	}
	return b
}
