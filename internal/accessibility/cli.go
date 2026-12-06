package accessibility

import (
	"fmt"
	"io"
	"strings"
)

// RunCLI 运行无障碍命名审计并把报告写到 out。
// 参数支持 --lang zh-CN|en-US（默认 zh-CN；短写 zh/en 也接受，仅影响报告主语言标注；
// 两语言对照始终输出）。内置证据断言：任一关键结论不成立时返回 1，供校验脚本与 CI 判定。
func RunCLI(args []string, out io.Writer) int {
	lang := LocaleZH
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--lang" && i+1 < len(args):
			lang = normalizeLocale(args[i+1])
			i++
		case strings.HasPrefix(a, "--lang="):
			lang = normalizeLocale(strings.TrimPrefix(a, "--lang="))
		}
	}
	if lang != LocaleZH && lang != LocaleEN {
		fmt.Fprintf(out, "未知语言 %q（支持 zh-CN / en-US，或短写 zh / en）\n", lang)
		return 2
	}

	panel := WalkthroughPanel()
	containers := WalkthroughContainers()
	baseZH := AuditBaseline(panel, LocaleZH)
	fixedZH := AuditRemediated(panel, LocaleZH)
	baseEN := AuditBaseline(panel, LocaleEN)
	fixedEN := AuditRemediated(panel, LocaleEN)
	required := RequiredNamingSet(panel)
	proof := SuffixProofCases()
	proofNamesZH := UniqueNames(proof, LocaleZH)
	proofNamesEN := UniqueNames(proof, LocaleEN)

	var b strings.Builder
	p := func(format string, a ...any) { fmt.Fprintf(&b, format+"\n", a...) }

	p("godesktop 无障碍可读名称审计（按钮 / 菜单项分开判定）")
	p("语言参数: %s；走查面板控件: %d；容器: %d", lang, len(panel), len(containers))
	p("口径: 确定性规则判定（非真机读屏采样）；40%% 为题面两版走查的现场口径，本审计在同一面板上复算。")
	p("")

	// [1] 必须补名称的控件集合
	p("[1] 必须补名称（含误标更正）的控件集合：%d 个", len(required))
	p("")
	table1 := [][]string{{"容器", "控件ID", "角色", "缺陷分类", "基线读出", "补名 zh", "补名 en"}}
	for _, r := range required {
		table1 = append(table1, []string{
			r.Control.Container, r.Control.ID, RoleDisplayName(r.Control.Role, LocaleZH),
			requiredKindCN(r.Kind), r.Baseline, r.FixedZH, r.FixedEN,
		})
	}
	p("%s", renderTable(table1))
	p("")
	p("  分类说明: missing-name=完全没有显式名（靠顺序生成占位）；blank-name=只有空白；mislabeled=有文案但与该控件规范名不符（种子夹具 save 被标成“确定”）。")
	p("")

	// [2] 两版读错占比核对
	p("[2] 补名称前后读错占比核对（同一 10 控件面板，同一规则预言机）")
	p("")
	table2 := [][]string{
		{"版本", "语言", "读错/总数", "占比"},
		{"不补（基线）", string(LocaleZH), fmt.Sprintf("%d/%d", baseZH.MisreadCount(), baseZH.Total), fmt.Sprintf("%.1f%%", baseZH.RatePercent())},
		{"补名称（显式+i18n+唯一化）", string(LocaleZH), fmt.Sprintf("%d/%d", fixedZH.MisreadCount(), fixedZH.Total), fmt.Sprintf("%.1f%%", fixedZH.RatePercent())},
		{"不补且切到英文（硬编码）", string(LocaleEN), fmt.Sprintf("%d/%d", baseEN.MisreadCount(), baseEN.Total), fmt.Sprintf("%.1f%%", baseEN.RatePercent())},
		{"补名称后切英文", string(LocaleEN), fmt.Sprintf("%d/%d", fixedEN.MisreadCount(), fixedEN.Total), fmt.Sprintf("%.1f%%", fixedEN.RatePercent())},
	}
	p("%s", renderTable(table2))
	p("")

	dDelta, derr := RateDelta(baseZH.RatePercent(), fixedZH.RatePercent())
	if derr != nil {
		dDelta = -1
	}
	p("  差值核对: 题面锚点 40%%（不补 zh 现场口径）→ 补名后 %.1f%%；", fixedZH.RatePercent())
	p("            规则复算基线 %.1f%% 与锚点一致；差值 Δ = %.1f 个百分点，相对下降 %.1f%%。",
		baseZH.RatePercent(), dDelta, RelativeReduction(baseZH.RatePercent(), fixedZH.RatePercent()))
	p("  语言切换: 不补时中文硬编码在 en-US 下 %d/%d 读错（文案语言对不上）；补名后 en-US %.1f%%。",
		baseEN.MisreadCount(), baseEN.Total, fixedEN.RatePercent())
	p("")

	// [3] 按钮与菜单项分开判定
	p("[3] 按钮与菜单项的默认命名规则（分开判定）")
	p("")
	p("  按钮 button: 名称优先级 = 可见文本/显式标签/NameKey；三者皆空时框架按容器内同角色序号生成")
	p("               占位名：%s（ordinal=2）、英文 %q。事故里两个窗口的确定都被读成“按钮二”。",
		DefaultPlaceholder(RoleButton, 2, LocaleZH), DefaultPlaceholder(RoleButton, 2, LocaleEN))
	p("  菜单项 menu-item/tray-item: 菜单 Label 文本本身就是默认名称（tray.open=打开、tray.exit=退出）；")
	p("               只有 Label 缺失才按菜单位置退化：%s / %q。空标签菜单项按缺陷处理，而不是套用按钮序号。",
		DefaultPlaceholder(RoleMenuItem, 2, LocaleZH), DefaultPlaceholder(RoleMenuItem, 2, LocaleEN))
	p("  适配器 ControlsFromTray(model.TrayItem) 把托盘菜单接入同一审计；菜单与按钮分别计数、分别给集合。")
	p("")

	// [4] 重名消解
	p("[4] 容器内重名消解（按角色加后缀 / 语义限定；禁止顺序号）")
	p("")
	seedLabels := []Label{
		{Control: "seed.ok", Text: "确定", Role: string(RoleButton)},
		{Control: "seed.cancel", Text: "  ", Role: string(RoleButton)},
		{Control: "seed.save", Text: "确定", Role: string(RoleButton)},
	}
	missSeed := Missing(seedLabels)
	dupSeed := Duplicates(seedLabels)
	p("  种子夹具（现有 Missing/Duplicates 判定）: 缺名=%v；重名组 确定=%v", missSeed, dupSeed["确定"])
	p("  同角色重名的正确消解是恢复各自真实动作名: seed.ok→%s，seed.save→%s（不是给 save 编序号）。",
		proofNamesZH["seed.ok"], proofNamesZH["seed.save"])
	p("  跨角色同容器重名 → 角色后缀（zh）: sync.btn=%q  sync.menu=%q",
		proofNamesZH["sync.btn"], proofNamesZH["sync.menu"])
	p("  跨角色同容器重名 → 角色后缀（en）: sync.btn=%q  sync.menu=%q",
		proofNamesEN["sync.btn"], proofNamesEN["sync.menu"])
	p("  同角色仍重名 → 语义限定词（zh）: ok.main=%q  ok.prefs=%q",
		proofNamesZH["ok.main"], proofNamesZH["ok.prefs"])
	p("  所有补名结果均不含顺序号区分（无“确定2/按钮二”式命名；“按钮二”只作为基线缺陷证据出现）。")
	p("")

	// [5] 容器边界与语言
	p("[5] 容器边界与多语言")
	p("  唯一性以容器为界: dlg-main 与 dlg-prefs 是两个窗口对话框，补名后两个确定都叫“确定”是合法的；")
	p("  事故的真正问题是它们在不补版都退化成同一个顺序占位“按钮二”，跨窗口无法区分。")
	p("  名称全部来自 NameCatalog（zh-CN/en-US），切语言只换词典解析结果，不需要改控件、不硬编码文案。")
	p("")

	// [6] 证据断言
	checks := runChecks(panel, baseZH, fixedZH, baseEN, fixedEN, required, proofNamesZH, proofNamesEN)
	failed := 0
	p("[6] 证据断言")
	for _, c := range checks {
		mark := "PASS"
		if !c.ok {
			mark = "FAIL"
			failed++
		}
		p("  [%s] %s%s", mark, c.name, c.detail)
	}
	p("")
	if failed == 0 {
		p("nameaudit: 全部证据断言通过（%d 项）", len(checks))
	} else {
		p("nameaudit: %d/%d 项断言失败", failed, len(checks))
	}

	fmt.Fprint(out, b.String())
	if failed > 0 {
		return 1
	}
	return 0
}

type auditCheck struct {
	name   string
	ok     bool
	detail string
}

func runChecks(panel []Control, baseZH, fixedZH, baseEN, fixedEN Census,
	required []RequiredControl, proofZH, proofEN map[string]string) []auditCheck {
	var checks []auditCheck
	add := func(name string, ok bool, detail string) {
		checks = append(checks, auditCheck{name: name, ok: ok, detail: detail})
	}

	add("基线 zh 复现题面四成", baseZH.MisreadCount() == 4 && baseZH.Total == 10 &&
		abs(baseZH.RatePercent()-40) < 1e-9,
		fmt.Sprintf("读错 %d/%d = %.1f%%", baseZH.MisreadCount(), baseZH.Total, baseZH.RatePercent()))

	wantMisread := []string{"main.ok", "main.cancel", "main.save", "prefs.ok"}
	add("基线读错集合=必须补名集合(4个)",
		strings.Join(baseZH.MisreadIDs, ",") == strings.Join(wantMisread, ","),
		"got="+strings.Join(baseZH.MisreadIDs, ","))

	add("必须补名称集合为 4 个", len(required) == 4, fmt.Sprintf("实际 %d", len(required)))

	add("补名 zh 零读错", fixedZH.MisreadCount() == 0, fmt.Sprintf("残留 %v", fixedZH.MisreadIDs))
	add("补名 en 零读错", fixedEN.MisreadCount() == 0, fmt.Sprintf("残留 %v", fixedEN.MisreadIDs))

	bv := map[string]Verdict{}
	for _, v := range baseZH.Verdicts {
		bv[v.ControlID] = v
	}
	add("两个窗口的确定基线占位名都为“按钮二”",
		bv["main.ok"].Announced == "按钮二" && bv["prefs.ok"].Announced == "按钮二",
		fmt.Sprintf("main.ok=%q prefs.ok=%q", bv["main.ok"].Announced, bv["prefs.ok"].Announced))
	add("按钮/菜单默认占位规则不同",
		DefaultPlaceholder(RoleButton, 2, LocaleZH) == "按钮二" &&
			DefaultPlaceholder(RoleMenuItem, 2, LocaleZH) == "菜单项二" &&
			DefaultPlaceholder(RoleButton, 2, LocaleEN) == "Button 2",
		"按钮二 / 菜单项二 / Button 2")

	add("跨角色重名按角色后缀消解(zh)",
		proofZH["sync.btn"] == "同步（按钮）" && proofZH["sync.menu"] == "同步（菜单项）",
		fmt.Sprintf("%q / %q", proofZH["sync.btn"], proofZH["sync.menu"]))
	add("跨角色重名按角色后缀消解(en)",
		proofEN["sync.btn"] == "Sync (Button)" && proofEN["sync.menu"] == "Sync (MenuItem)",
		fmt.Sprintf("%q / %q", proofEN["sync.btn"], proofEN["sync.menu"]))
	add("同角色重名用语义限定词而非顺序号",
		proofZH["ok.main"] == "确定（主窗口）" && proofZH["ok.prefs"] == "确定（设置窗口）",
		fmt.Sprintf("%q / %q", proofZH["ok.main"], proofZH["ok.prefs"]))

	missingKey := []string{}
	for _, c := range panel {
		if c.NameKey == "" {
			continue
		}
		if _, okZH := Localized(c.NameKey, LocaleZH); !okZH {
			missingKey = append(missingKey, c.NameKey+":zh")
		}
		if _, okEN := Localized(c.NameKey, LocaleEN); !okEN {
			missingKey = append(missingKey, c.NameKey+":en")
		}
	}
	add("面板全部 NameKey 双语词典齐套", len(missingKey) == 0, strings.Join(missingKey, ","))

	d, err := RateDelta(40, 0)
	add("差值函数 40%→0% = 40 个百分点", err == nil && d == 40, fmt.Sprintf("delta=%v err=%v", d, err))
	_, err = RateDelta(40, 120)
	add("差值函数拒绝越界占比", err != nil, "")

	// 托盘适配器必须能吃真实 model.TrayItem（含新增 Key）。
	adapted := ControlsFromTray(AppTrayItems(), "menu-tray")
	okAdapter := len(adapted) == 3 && adapted[0].NameKey == "tray.open" &&
		adapted[2].RawText == "退出"
	add("托盘菜单适配器接通 AppTrayItems(Key 驱动)", okAdapter,
		fmt.Sprintf("items=%d firstKey=%s lastLabel=%s", len(adapted), adapted[0].NameKey, adapted[2].RawText))

	return checks
}

func requiredKindCN(kind string) string {
	switch kind {
	case "missing-name":
		return "缺名(顺序占位)"
	case "blank-name":
		return "空白名"
	case "mislabeled":
		return "误标/同容器重名"
	default:
		return kind
	}
}

// normalizeLocale 接受 zh-CN/en-US 以及 zh/en 短写，无法识别时原样返回（由调用方拒绝）。
func normalizeLocale(s string) Locale {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "zh", "zh-cn", "zh_cn", "zh-hans":
		return LocaleZH
	case "en", "en-us", "en_us", "en-gb":
		return LocaleEN
	default:
		return Locale(s)
	}
}

func abs(x float64) float64 {
	if x < 0 {
		return -x
	}
	return x
}

// displayWidth 估算字符串在等宽终端里的显示列数：CJK 与全角字符占两列。
func displayWidth(s string) int {
	w := 0
	for _, r := range s {
		switch {
		case r >= 0x1100 && r <= 0x115F,
			r >= 0x2E80 && r <= 0x303E,
			r >= 0x3041 && r <= 0x33FF,
			r >= 0x3400 && r <= 0x4DBF,
			r >= 0x4E00 && r <= 0x9FFF,
			r >= 0xA000 && r <= 0xA4CF,
			r >= 0xAC00 && r <= 0xD7A3,
			r >= 0xF900 && r <= 0xFAFF,
			r >= 0xFE30 && r <= 0xFE4F,
			r >= 0xFF00 && r <= 0xFF60,
			r >= 0xFFE0 && r <= 0xFFE6,
			r >= 0x20000 && r <= 0x3FFFD:
			w += 2
		default:
			w += 1
		}
	}
	return w
}

func padDisplay(s string, width int) string {
	if d := width - displayWidth(s); d > 0 {
		return s + strings.Repeat(" ", d)
	}
	return s
}

// renderTable 把行数据渲染成按显示宽度对齐、列间两空格的等宽表格。
func renderTable(rows [][]string) string {
	if len(rows) == 0 {
		return ""
	}
	cols := len(rows[0])
	widths := make([]int, cols)
	for _, row := range rows {
		for i := 0; i < cols && i < len(row); i++ {
			if w := displayWidth(row[i]); w > widths[i] {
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
			cells[i] = padDisplay(cell, widths[i])
		}
		b.WriteString("  " + strings.Join(cells, "  ") + "\n")
	}
	return strings.TrimRight(b.String(), "\n")
}
