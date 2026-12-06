package accessibility

import (
	"bytes"
	"strings"
	"testing"
)

func TestWalkthroughBaselineReproducesFortyPercent(t *testing.T) {
	panel := WalkthroughPanel()
	if len(panel) != 10 {
		t.Fatalf("走查面板应为 10 个控件，实为 %d", len(panel))
	}
	base := AuditBaseline(panel, LocaleZH)
	if base.Total != 10 || base.MisreadCount() != 4 {
		t.Fatalf("基线应 4/10 读错，实为 %d/%d：%v", base.MisreadCount(), base.Total, base.MisreadIDs)
	}
	if got := base.RatePercent(); got != 40 {
		t.Fatalf("基线读错占比应为 40%%，实为 %v", got)
	}
	want := []string{"main.ok", "main.cancel", "main.save", "prefs.ok"}
	if strings.Join(base.MisreadIDs, ",") != strings.Join(want, ",") {
		t.Fatalf("基线读错集合不对：%v，want %v", base.MisreadIDs, want)
	}
}

func TestRequiredNamingSetIsTheFourDefectiveControls(t *testing.T) {
	req := RequiredNamingSet(WalkthroughPanel())
	if len(req) != 4 {
		t.Fatalf("必须补名称集合应为 4 个，实为 %d：%+v", len(req), req)
	}
	byID := map[string]RequiredControl{}
	for _, r := range req {
		byID[r.Control.ID] = r
	}
	cases := map[string]string{
		"main.ok":     "missing-name",
		"main.cancel": "blank-name",
		"main.save":   "mislabeled",
		"prefs.ok":    "missing-name",
	}
	for id, kind := range cases {
		r, ok := byID[id]
		if !ok {
			t.Fatalf("%s 必须在补名称集合里", id)
		}
		if r.Kind != kind {
			t.Fatalf("%s 分类应为 %s，实为 %s", id, kind, r.Kind)
		}
		if r.FixedZH == "" || r.FixedEN == "" {
			t.Fatalf("%s 补名后中英名称都不能为空", id)
		}
	}
	// 补名后的规范名必须随语言变化。
	if byID["main.ok"].FixedZH != "确定" || byID["main.ok"].FixedEN != "OK" {
		t.Fatalf("main.ok 名称随语言解析错误：zh=%q en=%q", byID["main.ok"].FixedZH, byID["main.ok"].FixedEN)
	}
	if byID["main.save"].FixedZH != "保存" || byID["main.save"].FixedEN != "Save" {
		t.Fatalf("main.save 应从误标“确定”更正为 保存/Save，实为 zh=%q en=%q",
			byID["main.save"].FixedZH, byID["main.save"].FixedEN)
	}
}

func TestRemediatedCensusZeroInBothLocales(t *testing.T) {
	panel := WalkthroughPanel()
	for _, loc := range []Locale{LocaleZH, LocaleEN} {
		fixed := AuditRemediated(panel, loc)
		if fixed.MisreadCount() != 0 {
			t.Fatalf("补名版 %s 不应有读错，残留：%v", loc, fixed.MisreadIDs)
		}
		names := UniqueNames(panel, loc)
		seen := map[string]bool{}
		for _, c := range panel {
			n := names[c.ID]
			if strings.TrimSpace(n) == "" {
				t.Fatalf("%s 补名后名称为空", c.ID)
			}
			key := c.Container + "|" + n
			if seen[key] {
				t.Fatalf("容器 %s 内重名未消解：%s = %q", c.Container, c.ID, n)
			}
			seen[key] = true
		}
	}
	fixedEN := AuditRemediated(panel, LocaleEN)
	wantEN := map[string]string{
		"main.ok": "OK", "main.cancel": "Cancel", "main.save": "Save",
		"prefs.ok": "OK", "tray.open": "Open", "tray.exit": "Exit",
		"tray.settings": "Settings",
	}
	for _, v := range fixedEN.Verdicts {
		if want, ok := wantEN[v.ControlID]; ok && v.Announced != want {
			t.Fatalf("%s 英文名称应为 %q，实为 %q", v.ControlID, want, v.Announced)
		}
	}
}

func TestTwoOKButtonsBothAnnouncedButtonTwo(t *testing.T) {
	base := AuditBaseline(WalkthroughPanel(), LocaleZH)
	got := map[string]Verdict{}
	for _, v := range base.Verdicts {
		got[v.ControlID] = v
	}
	if got["main.ok"].Announced != "按钮二" {
		t.Fatalf("主窗口确定基线应读“按钮二”，实为 %q", got["main.ok"].Announced)
	}
	if got["prefs.ok"].Announced != "按钮二" {
		t.Fatalf("设置窗口确定基线应读“按钮二”，实为 %q", got["prefs.ok"].Announced)
	}
	// 两个“按钮二”分属不同容器：跨容器同名占位正是用户分不清的原因。
	if got["main.ok"].Container == got["prefs.ok"].Container {
		t.Fatal("两个确定按钮应在不同容器（两个窗口）")
	}
	if got["main.cancel"].Announced != "按钮三" {
		t.Fatalf("空白取消按钮按同角色序号应为“按钮三”，实为 %q", got["main.cancel"].Announced)
	}
}

func TestButtonAndMenuItemDefaultRulesDiffer(t *testing.T) {
	// 按钮：无显式名 → 角色 + 容器内同角色序号（中文数字）。
	if got := DefaultPlaceholder(RoleButton, 2, LocaleZH); got != "按钮二" {
		t.Fatalf("按钮中文占位应为 按钮二，实为 %q", got)
	}
	if got := DefaultPlaceholder(RoleButton, 2, LocaleEN); got != "Button 2" {
		t.Fatalf("按钮英文占位应为 Button 2，实为 %q", got)
	}
	if got := ChineseOrdinal(12); got != "十二" {
		t.Fatalf("中文序数 12 应为 十二，实为 %q", got)
	}
	// 菜单项：Label 即名称；空 Label 才按菜单位置退化，角色词与序号口径都不同。
	if got := DefaultPlaceholder(RoleMenuItem, 2, LocaleZH); got != "菜单项二" {
		t.Fatalf("菜单项中文占位应为 菜单项二，实为 %q", got)
	}
	if got := DefaultPlaceholder(RoleTrayItem, 1, LocaleEN); got != "Tray item 1" {
		t.Fatalf("托盘菜单项英文占位应为 Tray item 1，实为 %q", got)
	}

	// 同一批控件里，有 Label 的菜单项走显式名称，不会被生成占位。
	tray := ControlsFromTray(AppTrayItems(), "menu-tray")
	base := AuditBaseline(tray, LocaleZH)
	for _, v := range base.Verdicts {
		if !v.Explicit || v.Misread {
			t.Fatalf("真实托盘菜单项 %s 有 Label/Key，应显式可读且不读错：%+v", v.ControlID, v)
		}
	}

	// 空 Label 的菜单项必须被判为菜单缺名缺陷（而不是套用按钮规则静默通过）。
	emptyMenu := []Control{{ID: "m.empty", Container: "menu-x", Role: RoleMenuItem, Order: 1}}
	mc := AuditBaseline(emptyMenu, LocaleZH)
	if mc.MisreadCount() != 1 || mc.Verdicts[0].Announced != "菜单项一" {
		t.Fatalf("空标签菜单项应判读错并给位置占位，实为 %+v", mc.Verdicts[0])
	}
	if !containsReason(mc.Verdicts[0].Reasons, "menu-label-missing") {
		t.Fatalf("应记 menu-label-missing 原因，实为 %v", mc.Verdicts[0].Reasons)
	}
}

func TestRoleSuffixDisambiguation(t *testing.T) {
	proof := SuffixProofCases()
	zh := UniqueNames(proof, LocaleZH)
	en := UniqueNames(proof, LocaleEN)

	if zh["sync.btn"] != "同步（按钮）" || zh["sync.menu"] != "同步（菜单项）" {
		t.Fatalf("跨角色重名应按角色加中文后缀：%q / %q", zh["sync.btn"], zh["sync.menu"])
	}
	if en["sync.btn"] != "Sync (Button)" || en["sync.menu"] != "Sync (MenuItem)" {
		t.Fatalf("跨角色重名应按角色加英文后缀：%q / %q", en["sync.btn"], en["sync.menu"])
	}
	// 同角色仍重名：角色后缀相同，必须改用语义限定词。
	if zh["ok.main"] != "确定（主窗口）" || zh["ok.prefs"] != "确定（设置窗口）" {
		t.Fatalf("同角色重名应用语义限定词：%q / %q", zh["ok.main"], zh["ok.prefs"])
	}
	// 种子同构三件套补名后恢复真实动作名，不再重名、不加序号。
	if zh["seed.ok"] != "确定" || zh["seed.save"] != "保存" || zh["seed.cancel"] != "取消" {
		t.Fatalf("种子夹具补名结果不对：%q %q %q", zh["seed.ok"], zh["seed.save"], zh["seed.cancel"])
	}
	// 任何补名结果都不得出现顺序号式区分（阿拉伯数字后缀或“二”式占位）。
	for id, n := range zh {
		if strings.ContainsAny(n, "0123456789") {
			t.Fatalf("补名结果 %s=%q 含阿拉伯顺序号", id, n)
		}
	}
}

func TestDuplicatesScopedToContainer(t *testing.T) {
	// 现有 Duplicates 是全局按文本分组；容器感知的唯一性由 UniqueNames/census 负责。
	// 跨容器同名（两个窗口的“确定”）在补名后合法且唯一于各自容器。
	panel := WalkthroughPanel()
	fixed := AuditRemediated(panel, LocaleZH)
	if fixed.MisreadCount() != 0 {
		t.Fatalf("跨容器同名不应判重：%v", fixed.MisreadIDs)
	}
	names := UniqueNames(panel, LocaleZH)
	if names["main.ok"] != "确定" || names["prefs.ok"] != "确定" {
		t.Fatalf("两个不同容器的确定应保留同名：%q / %q", names["main.ok"], names["prefs.ok"])
	}
}

func TestHardcodedLocaleSwitchFailsButCatalogFixes(t *testing.T) {
	panel := WalkthroughPanel()
	baseEN := AuditBaseline(panel, LocaleEN)
	// 不补版切到英文：3 个缺名占位 + 7 条中文硬编码，全部对不上语言 → 10/10。
	if baseEN.MisreadCount() != 10 {
		t.Fatalf("硬编码中文切 en-US 应 10/10 读错，实为 %d：%v", baseEN.MisreadCount(), baseEN.MisreadIDs)
	}
	var localeReasons int
	for _, v := range baseEN.Verdicts {
		if containsReason(v.Reasons, "locale-mismatch") {
			localeReasons++
		}
	}
	if localeReasons != 7 {
		t.Fatalf("应有 7 条硬编码文案记 locale-mismatch，实为 %d", localeReasons)
	}
	fixedEN := AuditRemediated(panel, LocaleEN)
	if fixedEN.MisreadCount() != 0 {
		t.Fatalf("词典驱动补名后切英文应零读错：%v", fixedEN.MisreadIDs)
	}
}

func TestRateDelta(t *testing.T) {
	d, err := RateDelta(40, 0)
	if err != nil || d != 40 {
		t.Fatalf("40→0 差值应为 40pp，得 %v, %v", d, err)
	}
	d, err = RateDelta(40, 10)
	if err != nil || d != 30 {
		t.Fatalf("40→10 差值应为 30pp，得 %v, %v", d, err)
	}
	if _, err := RateDelta(-1, 0); err == nil {
		t.Fatal("负占比应报错")
	}
	if _, err := RateDelta(40, 101); err == nil {
		t.Fatal("超过 100 的占比应报错")
	}
	if got := RelativeReduction(40, 0); got != 100 {
		t.Fatalf("相对下降应为 100%%，实为 %v", got)
	}
}

func TestRunCLIReportAndChecks(t *testing.T) {
	var buf bytes.Buffer
	code := RunCLI(nil, &buf)
	out := buf.String()
	if code != 0 {
		t.Fatalf("审计命令自检应全部通过，退出码 %d；输出尾部：\n%s", code, out[len(out)/2:])
	}
	for _, want := range []string{
		"必须补名称（含误标更正）的控件集合：4 个",
		"40.0%",
		"差值 Δ = 40.0 个百分点",
		"按钮二",
		"菜单项二",
		"同步（按钮）",
		"同步（菜单项）",
		"确定（主窗口）",
		"nameaudit: 全部证据断言通过（",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("报告缺少关键内容 %q\n报告:\n%s", want, out)
		}
	}
}

func TestRunCLIRejectsUnknownLang(t *testing.T) {
	var buf bytes.Buffer
	if code := RunCLI([]string{"--lang", "fr-FR"}, &buf); code != 2 {
		t.Fatalf("未知语言应退出 2，实为 %d", code)
	}
}

func TestExistingDetectorPrimitivesStillWorkWithRole(t *testing.T) {
	// 种子测试覆盖的 Missing/Duplicates 语义不被新代码破坏。
	ls := []Label{
		{Control: "ok", Text: "确定", Role: "button"},
		{Control: "cancel", Text: "  ", Role: "button"},
		{Control: "save", Text: "确定", Role: "button"},
	}
	if miss := Missing(ls); len(miss) != 1 || miss[0] != "cancel" {
		t.Fatalf("Missing 回归失败：%v", miss)
	}
	dup := Duplicates(ls)
	if len(dup["确定"]) != 2 {
		t.Fatalf("Duplicates 回归失败：%v", dup)
	}
}
