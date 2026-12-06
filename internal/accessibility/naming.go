package accessibility

import (
	"fmt"
	"sort"
	"strings"

	"godesktop/internal/model"
)

// 本文件解决“控件没有可读名称 / 名称靠默认顺序生成 / 同容器重名 / 文案不随语言变化”。
//
// 判定口径全部来自题面规则，并用确定性的规则预言机复算“补名称 vs 不补”两版的读错占比：
//   - 可读名称必须显式给出（i18n key 或可见文本），不允许靠框架顺序号兜底；
//   - 唯一性以容器为界（一个窗口的对话框、一个菜单各是一个容器），跨容器同名合法；
//   - 容器内重名按角色加本地化后缀区分，同角色仍撞名时用语义限定词，绝不追加顺序号；
//   - 名称随 Locale 解析，硬编码 RawText 只作为基线证据。
//
// 注意：这是规则模型，不是真机屏幕阅读器采样；题面给出的现场口径是不补版读错四成，
// WalkthroughPanel 把两版走查的 10 个控件固化下来，基线规则判定恰好 4/10 = 40%。

// Role 是控件角色。按钮与菜单项的默认命名规则不同，必须分开判定。
type Role string

const (
	// RoleButton 按钮：名称取可见文本/显式标签；全空时框架按“容器内同角色序号”生成占位名。
	RoleButton Role = "button"
	// RoleMenuItem 菜单项（窗口菜单/右键菜单）：菜单项的 Label 文本本身就是默认名称，
	// 只有 Label 缺失时才退化为按菜单位置的占位名。
	RoleMenuItem Role = "menu-item"
	// RoleTrayItem 托盘菜单项：命名规则同 RoleMenuItem，只是角色名不同。
	RoleTrayItem Role = "tray-item"
)

// MenuKind 报告该角色是否按菜单项规则命名。
func (r Role) MenuKind() bool { return r == RoleMenuItem || r == RoleTrayItem }

// Locale 是名称语言标识。
type Locale string

const (
	LocaleZH Locale = "zh-CN" // 简体中文（默认，也是硬编码事故里的旧语言）
	LocaleEN Locale = "en-US" // 美式英语（切语言目标）
)

// roleNames 是角色的本地化显示名，用于重名时的角色后缀。
var roleNames = map[Locale]map[Role]string{
	LocaleZH: {
		RoleButton:   "按钮",
		RoleMenuItem: "菜单项",
		RoleTrayItem: "托盘菜单项",
	},
	LocaleEN: {
		RoleButton:   "Button",
		RoleMenuItem: "MenuItem",
		RoleTrayItem: "Tray item",
	},
}

// NameCatalog 是控件可读名称的多语言词典：key -> 语言 -> 文案。
// 新增控件名称只进词典与 Control.NameKey，不在代码里硬编码中文。
var NameCatalog = map[string]map[Locale]string{
	"common.ok":          {LocaleZH: "确定", LocaleEN: "OK"},
	"common.cancel":      {LocaleZH: "取消", LocaleEN: "Cancel"},
	"common.save":        {LocaleZH: "保存", LocaleEN: "Save"},
	"button.help":        {LocaleZH: "帮助", LocaleEN: "Help"},
	"tray.open":          {LocaleZH: "打开", LocaleEN: "Open"},
	"tray.exit":          {LocaleZH: "退出", LocaleEN: "Exit"},
	"tray.settings":      {LocaleZH: "设置", LocaleEN: "Settings"},
	"window.main.title":  {LocaleZH: "主页", LocaleEN: "Home"},
	"window.prefs.title": {LocaleZH: "设置", LocaleEN: "Settings"},
	"proof.sync":         {LocaleZH: "同步", LocaleEN: "Sync"},
}

// Localized 取 key 在指定语言下的文案；目标语言缺失时回退中文，再缺失返回 false。
func Localized(key string, loc Locale) (string, bool) {
	langs, ok := NameCatalog[key]
	if !ok {
		return "", false
	}
	if t, ok := langs[loc]; ok && strings.TrimSpace(t) != "" {
		return t, true
	}
	if t, ok := langs[LocaleZH]; ok && strings.TrimSpace(t) != "" {
		return t, true
	}
	return "", false
}

// RoleDisplayName 返回角色在指定语言下的显示名。
func RoleDisplayName(r Role, loc Locale) string {
	if m, ok := roleNames[loc]; ok {
		if t, ok := m[r]; ok && t != "" {
			return t
		}
	}
	if m, ok := roleNames[LocaleZH]; ok {
		if t, ok := m[r]; ok {
			return t
		}
	}
	return string(r)
}

var cnDigits = []string{"零", "一", "二", "三", "四", "五", "六", "七", "八", "九"}

// ChineseOrdinal 把 1..99 的序号转成中文数字（题面里的“按钮二”即 2）。
func ChineseOrdinal(n int) string {
	if n <= 0 {
		return ""
	}
	if n < 10 {
		return cnDigits[n]
	}
	if n == 10 {
		return "十"
	}
	if n < 20 {
		return "十" + cnDigits[n-10]
	}
	tens, ones := n/10, n%10
	s := cnDigits[tens] + "十"
	if ones > 0 {
		s += cnDigits[ones]
	}
	return s
}

// DefaultPlaceholder 模拟“控件没有显式可读名称时，框架按默认顺序生成”的占位名。
//
// 按钮与菜单项的默认规则不同：
//   - 按钮：<角色名><容器内同角色第 ordinal 个>。中文用中文数字（ordinal=2 → “按钮二”），
//     英文用阿拉伯数字（→ “Button 2”）。这正是事故里两个窗口的确定按钮被读成“按钮二”的来源。
//   - 菜单项：菜单的 Label 文本本身就是默认名称，正常路径不会走到占位；只有 Label 缺失时
//     才按“容器内菜单位置”退化（ordinal 是菜单类控件的位置序），中文如“菜单项三”。
func DefaultPlaceholder(r Role, ordinal int, loc Locale) string {
	role := RoleDisplayName(r, loc)
	if loc == LocaleZH {
		return role + ChineseOrdinal(ordinal)
	}
	return fmt.Sprintf("%s %d", role, ordinal)
}

// Container 是名称唯一性的边界：窗口对话框、托盘菜单各算一个容器。
type Container struct {
	ID       string
	Kind     string // window-dialog | window | tray-menu | menu
	TitleKey string // 容器标题的 i18n key（窗口标题/菜单名）
}

// Control 是审计清单里的一个可交互控件。
type Control struct {
	ID        string // 全局稳定 ID，如 "prefs.ok"
	Container string // 所属容器 ID；重名判定只在同一容器内进行
	Role      Role   // 角色；按钮/菜单分开判定
	Order     int    // 容器内无障碍树顺序（1-based），占位序号按它排序
	NameKey   string // 显式多语言名称 key；补名后名称的权威来源
	RawText   string // 基线里实际硬编码/已有的文案（可能为 ""、空白、误标）
	RawLang   Locale // RawText 的语言；硬编码文案切语言后对不上的根源
	Qualifier string // 同角色仍重名时的语义限定词（如“主窗口”），不是顺序号
}

// WalkthroughContainers 返回走查面板涉及的容器。
func WalkthroughContainers() []Container {
	return []Container{
		{ID: "dlg-main", Kind: "window-dialog", TitleKey: "window.main.title"},
		{ID: "dlg-prefs", Kind: "window-dialog", TitleKey: "window.prefs.title"},
		{ID: "menu-tray", Kind: "tray-menu"},
	}
}

// WalkthroughPanel 是题述“补名称与不补两版摊开”的 10 个控件。
//
// 数据来源都能在仓库里对上：
//   - dlg-main 的 ok/cancel/save 同构于 accessibility_test.go 的种子夹具
//     （确定 / 空白 / 误标“确定”）；
//   - dlg-prefs 对应 cmd/godesktop/main.go 打开的 Title="设置" 的 prefs 窗口，
//     其中 prefs.ok 就是题面里“另一个窗口的确定”；
//   - menu-tray 对应 main.go 里 NewTray 的托盘菜单（open/settings/exit，Key 驱动）；
//   - dlg-main.main.ok 是题面里第一个被读成“按钮二”的确定按钮。
func WalkthroughPanel() []Control {
	return []Control{
		// dlg-main：主窗口「主页」的对话框
		{ID: "main.help", Container: "dlg-main", Role: RoleButton, Order: 1, NameKey: "button.help", RawText: "帮助", RawLang: LocaleZH},
		{ID: "main.ok", Container: "dlg-main", Role: RoleButton, Order: 2, NameKey: "common.ok", RawText: "", RawLang: LocaleZH},
		{ID: "main.cancel", Container: "dlg-main", Role: RoleButton, Order: 3, NameKey: "common.cancel", RawText: "  ", RawLang: LocaleZH},
		{ID: "main.save", Container: "dlg-main", Role: RoleButton, Order: 4, NameKey: "common.save", RawText: "确定", RawLang: LocaleZH},

		// dlg-prefs：设置窗口的对话框（main.go 中 ID=prefs、Title=设置）
		{ID: "prefs.help", Container: "dlg-prefs", Role: RoleButton, Order: 1, NameKey: "button.help", RawText: "帮助", RawLang: LocaleZH},
		{ID: "prefs.ok", Container: "dlg-prefs", Role: RoleButton, Order: 2, NameKey: "common.ok", RawText: "", RawLang: LocaleZH},
		{ID: "prefs.cancel", Container: "dlg-prefs", Role: RoleButton, Order: 3, NameKey: "common.cancel", RawText: "取消", RawLang: LocaleZH},

		// menu-tray：托盘菜单（与 cmd/godesktop/main.go 的 AppTrayItems 同源）
		{ID: "tray.open", Container: "menu-tray", Role: RoleTrayItem, Order: 1, NameKey: "tray.open", RawText: "打开", RawLang: LocaleZH},
		{ID: "tray.settings", Container: "menu-tray", Role: RoleTrayItem, Order: 2, NameKey: "tray.settings", RawText: "设置", RawLang: LocaleZH},
		{ID: "tray.exit", Container: "menu-tray", Role: RoleTrayItem, Order: 3, NameKey: "tray.exit", RawText: "退出", RawLang: LocaleZH},
	}
}

// AppTrayItems 是 cmd/godesktop 演示与审计共用的托盘菜单数据，Key 驱动多语言名称。
func AppTrayItems() []model.TrayItem {
	return []model.TrayItem{
		{ID: "open", Label: "打开", Key: "tray.open", Enabled: true},
		{ID: "settings", Label: "设置", Key: "tray.settings", Enabled: true},
		{ID: "exit", Label: "退出", Key: "tray.exit", Enabled: true},
	}
}

// ControlsFromTray 把真实托盘菜单数据适配成审计控件。菜单项的默认名称来自 Label/Key，
// 与按钮走不同判定路径。
func ControlsFromTray(items []model.TrayItem, container string) []Control {
	out := make([]Control, 0, len(items))
	for i, it := range items {
		lang := LocaleZH
		out = append(out, Control{
			ID:        "tray." + it.ID,
			Container: container,
			Role:      RoleTrayItem,
			Order:     i + 1,
			NameKey:   it.Key,
			RawText:   it.Label,
			RawLang:   lang,
		})
	}
	return out
}

// placeholderOrdinals 计算每个控件在其容器内、同一命名族（按钮族 / 菜单族）中的序号。
func placeholderOrdinals(cs []Control) map[string]int {
	groups := map[string][]Control{}
	for _, c := range cs {
		family := string(c.Role)
		if c.Role.MenuKind() {
			family = "menu"
		}
		groups[c.Container+"|"+family] = append(groups[c.Container+"|"+family], c)
	}
	out := make(map[string]int, len(cs))
	for _, g := range groups {
		sort.SliceStable(g, func(i, j int) bool {
			if g[i].Order != g[j].Order {
				return g[i].Order < g[j].Order
			}
			return g[i].ID < g[j].ID
		})
		for i, c := range g {
			out[c.ID] = i + 1
		}
	}
	return out
}

// CanonicalName 返回控件在目标语言下的规范显式名称：NameKey 词典优先，
// 没有 key 时才用非空 RawText。补名版不允许走到顺序占位。
func CanonicalName(c Control, loc Locale) (string, bool) {
	if c.NameKey != "" {
		if t, ok := Localized(c.NameKey, loc); ok {
			return t, true
		}
	}
	if t := strings.TrimSpace(c.RawText); t != "" {
		return t, true
	}
	return "", false
}

func withRoleSuffix(name string, r Role, loc Locale) string {
	role := RoleDisplayName(r, loc)
	if loc == LocaleEN {
		return fmt.Sprintf("%s (%s)", name, role)
	}
	return fmt.Sprintf("%s（%s）", name, role)
}

func withQualifier(name, qualifier string, loc Locale) string {
	if loc == LocaleEN {
		return fmt.Sprintf("%s (%s)", name, qualifier)
	}
	return fmt.Sprintf("%s（%s）", name, qualifier)
}

// UniqueNames 返回每个控件在其容器内唯一的可读名称（补名版的命名结果）。
//
// 消解顺序：
//  1. 取 i18n 规范名；
//  2. 同一容器内规范名碰撞的组，全部按角色加本地化后缀
//     （“同步（按钮）”/“同步（菜单项）”，英文 “Sync (Button)”/“Sync (MenuItem)”）；
//  3. 若同角色仍撞名（角色后缀相同），改用控件携带的语义限定词
//     （“确定（主窗口）”），这是上下文区分，不是顺序号；
//  4. 任何分支都不生成“确定2/按钮二”这类顺序区分名。
func UniqueNames(cs []Control, loc Locale) map[string]string {
	base := make(map[string]string, len(cs))
	for _, c := range cs {
		if n, ok := CanonicalName(c, loc); ok {
			base[c.ID] = n
		} else {
			base[c.ID] = c.ID // 补名版不应出现； census 会把它判为残留缺陷
		}
	}
	out := make(map[string]string, len(cs))
	for _, c := range cs {
		out[c.ID] = base[c.ID]
	}
	groups := map[string][]Control{}
	for _, c := range cs {
		groups[c.Container+"\x00"+base[c.ID]] = append(groups[c.Container+"\x00"+base[c.ID]], c)
	}
	for _, g := range groups {
		if len(g) == 1 {
			continue
		}
		suffixed := make(map[string]string, len(g))
		suffixCount := map[string]int{}
		for _, c := range g {
			s := withRoleSuffix(base[c.ID], c.Role, loc)
			suffixed[c.ID] = s
			suffixCount[s]++
		}
		for _, c := range g {
			s := suffixed[c.ID]
			if suffixCount[s] == 1 {
				out[c.ID] = s
				continue
			}
			// 同角色重名：角色后缀不足以区分，用语义限定词。
			if q := strings.TrimSpace(c.Qualifier); q != "" {
				out[c.ID] = withQualifier(base[c.ID], q, loc)
			} else {
				out[c.ID] = s
			}
		}
	}
	return out
}

// Verdict 是单个控件在某一版本/语言下的读屏判定。
type Verdict struct {
	ControlID string
	Container string
	Role      Role
	Locale    Locale
	Announced string   // 该版本下屏幕阅读器实际会读出的名称
	Explicit  bool     // 是否来自显式名称（false = 顺序占位）
	Misread   bool     // 按规则预言机是否判为读错
	Reasons   []string // 读错/缺陷原因码
}

// Census 是一版命名策略在一种语言下的普查结果。
type Census struct {
	Locale     Locale
	Remediated bool
	Total      int
	Verdicts   []Verdict
	MisreadIDs []string
}

// MisreadCount 返回读错控件数。
func (c Census) MisreadCount() int { return len(c.MisreadIDs) }

// RatePercent 返回读错占比（百分比，0–100）。
func (c Census) RatePercent() float64 {
	if c.Total == 0 {
		return 0
	}
	return float64(len(c.MisreadIDs)) / float64(c.Total) * 100
}

func (c *Census) add(v Verdict) {
	c.Verdicts = append(c.Verdicts, v)
	if v.Misread {
		c.MisreadIDs = append(c.MisreadIDs, v.ControlID)
	}
}

// AuditBaseline 复算“不补名称”版本：
// 有硬编码文案就原样读出（语言不符/与规范名不符都会记缺陷）；空白或缺失则按角色
// 走默认顺序占位名。不做容器内去重、不做语言解析。
func AuditBaseline(cs []Control, loc Locale) Census {
	c := Census{Locale: loc, Remediated: false, Total: len(cs)}
	ords := placeholderOrdinals(cs)
	for _, ct := range cs {
		v := Verdict{ControlID: ct.ID, Container: ct.Container, Role: ct.Role, Locale: loc}
		raw := strings.TrimSpace(ct.RawText)
		if raw == "" {
			v.Announced = DefaultPlaceholder(ct.Role, ords[ct.ID], loc)
			v.Explicit = false
			if ct.Role.MenuKind() {
				v.Reasons = append(v.Reasons, "menu-label-missing")
			} else {
				v.Reasons = append(v.Reasons, "missing-explicit-name")
			}
			// 顺序占位名不含语义，用户无法把“按钮二”对应到具体动作，判读错。
			v.Misread = true
		} else {
			v.Announced = ct.RawText
			v.Explicit = true
			if ct.RawLang != "" && ct.RawLang != loc {
				v.Reasons = append(v.Reasons, "locale-mismatch")
				v.Misread = true
			}
			if ct.NameKey != "" {
				if want, ok := Localized(ct.NameKey, loc); ok && strings.TrimSpace(ct.RawText) != want {
					v.Reasons = append(v.Reasons, "name-mismatch")
					v.Misread = true
				}
			}
		}
		c.add(v)
	}
	return c
}

// AuditRemediated 复算“补名称”版本：全部走 i18n 显式名并做容器内唯一化。
// 若词典缺译或唯一化失败（残留重名），仍会如实记为读错，而不是假定修复成功。
func AuditRemediated(cs []Control, loc Locale) Census {
	c := Census{Locale: loc, Remediated: true, Total: len(cs)}
	names := UniqueNames(cs, loc)

	// 容器内名称唯一性复核。
	seen := map[string]map[string]int{}
	for _, ct := range cs {
		if seen[ct.Container] == nil {
			seen[ct.Container] = map[string]int{}
		}
		seen[ct.Container][names[ct.ID]]++
	}
	for _, ct := range cs {
		v := Verdict{
			ControlID: ct.ID, Container: ct.Container, Role: ct.Role,
			Locale: loc, Announced: names[ct.ID], Explicit: true,
		}
		if ct.NameKey != "" {
			if _, ok := Localized(ct.NameKey, loc); !ok {
				v.Reasons = append(v.Reasons, "missing-translation")
				v.Misread = true
			}
		}
		if seen[ct.Container][names[ct.ID]] > 1 {
			v.Reasons = append(v.Reasons, "duplicate-unresolved")
			v.Misread = true
		}
		c.add(v)
	}
	return c
}

// RequiredControl 是必须补名称/更正名称的一个控件及其分类。
type RequiredControl struct {
	Control  Control
	Kind     string // missing-name | blank-name | mislabeled
	Baseline string // 基线实际读出
	FixedZH  string
	FixedEN  string
}

// RequiredNamingSet 列出必须显式补名称（含误标更正）的控件集合。
// 判定来自不补版在 zh-CN 下的规则普查：缺名/空白、或硬编码文案与该控件规范名不符
// （种子夹具里 save 被标成“确定”即此类）。
func RequiredNamingSet(cs []Control) []RequiredControl {
	base := AuditBaseline(cs, LocaleZH)
	bv := map[string]Verdict{}
	for _, v := range base.Verdicts {
		bv[v.ControlID] = v
	}
	zh := AuditRemediated(cs, LocaleZH)
	en := AuditRemediated(cs, LocaleEN)
	zhName := map[string]string{}
	enName := map[string]string{}
	for _, v := range zh.Verdicts {
		zhName[v.ControlID] = v.Announced
	}
	for _, v := range en.Verdicts {
		enName[v.ControlID] = v.Announced
	}
	var out []RequiredControl
	for _, ct := range cs {
		v := bv[ct.ID]
		kind := ""
		switch {
		case strings.TrimSpace(ct.RawText) == "" && ct.RawText == "":
			kind = "missing-name"
		case strings.TrimSpace(ct.RawText) == "":
			kind = "blank-name"
		case containsReason(v.Reasons, "name-mismatch"):
			kind = "mislabeled"
		}
		if kind == "" {
			continue
		}
		out = append(out, RequiredControl{
			Control: ct, Kind: kind, Baseline: v.Announced,
			FixedZH: zhName[ct.ID], FixedEN: enName[ct.ID],
		})
	}
	return out
}

func containsReason(reasons []string, want string) bool {
	for _, r := range reasons {
		if r == want {
			return true
		}
	}
	return false
}

// RateDelta 核对补名称后读错占比的差值（百分点）：before - after，正值表示下降。
// before/after 都是 0–100 的百分比。
func RateDelta(beforePct, afterPct float64) (float64, error) {
	if beforePct < 0 || beforePct > 100 || afterPct < 0 || afterPct > 100 {
		return 0, fmt.Errorf("读错占比必须在 0–100 之间：before=%v after=%v", beforePct, afterPct)
	}
	return beforePct - afterPct, nil
}

// RelativeReduction 返回相对下降百分比；before 为 0 时返回 0。
func RelativeReduction(beforePct, afterPct float64) float64 {
	if beforePct <= 0 {
		return 0
	}
	return (beforePct - afterPct) / beforePct * 100
}

// SuffixProofCases 返回重名消解规则的可执行证据夹具：
//  1. 种子测试同构三件套（ok=确定 / cancel=空白 / save=确定）——同角色重名靠恢复真实动作名；
//  2. 跨角色同容器重名（按钮与菜单项都叫“同步”）——按角色加后缀；
//  3. 同角色仍重名（两个“确定”按钮）——用语义限定词区分，不用顺序号。
func SuffixProofCases() []Control {
	return []Control{
		{ID: "seed.ok", Container: "proof-seed", Role: RoleButton, Order: 1, NameKey: "common.ok", RawText: "确定"},
		{ID: "seed.cancel", Container: "proof-seed", Role: RoleButton, Order: 2, NameKey: "common.cancel", RawText: "  "},
		{ID: "seed.save", Container: "proof-seed", Role: RoleButton, Order: 3, NameKey: "common.save", RawText: "确定"},

		{ID: "sync.btn", Container: "proof-role", Role: RoleButton, Order: 1, NameKey: "proof.sync", RawText: "同步"},
		{ID: "sync.menu", Container: "proof-role", Role: RoleMenuItem, Order: 1, NameKey: "proof.sync", RawText: "同步"},

		{ID: "ok.main", Container: "proof-same-role", Role: RoleButton, Order: 1, NameKey: "common.ok", RawText: "确定", Qualifier: "主窗口"},
		{ID: "ok.prefs", Container: "proof-same-role", Role: RoleButton, Order: 2, NameKey: "common.ok", RawText: "确定", Qualifier: "设置窗口"},
	}
}
