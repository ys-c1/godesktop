package accessibility

import (
	"fmt"
	"strings"

	"godesktop/internal/model"
)

// 本文件把“快捷键只写在视觉标签”与“快捷键进入可访问描述”两版摊开，
// 用确定性规则复算不知道快捷键的占比、误按次数与朗读时长差值。
//
// 规则模型不是真机读屏采样：人数与时长都是可复算的规划值，
// 但判定口径固定，新增控件只需要进 ShortcutPanel，结论自动重算。

// ShortcutMode 是快捷键呈现版本。
type ShortcutMode string

const (
	// ModeLabelOnly 快捷键只在视觉标签上，可访问描述里没有。
	ModeLabelOnly ShortcutMode = "label-only"
	// ModeDescribed 快捷键进入控件名称（可访问描述）。
	ModeDescribed ShortcutMode = "described"
)

// ShortcutControl 是一个带快捷键（或没有快捷键）的可交互控件。
type ShortcutControl struct {
	ID        string // 稳定 ID，如 "main.save"
	Container string // 重名与菜单位置的边界
	Role      Role
	NameEN    string
	NameZH    string
	Chord     Chord // 零值表示该控件没有快捷键
}

// Name 返回控件在指定语言下的名称。
func (c ShortcutControl) Name(loc Locale) string {
	if loc == LocaleEN {
		return c.NameEN
	}
	return c.NameZH
}

// ShortcutPanel 是本次走查的 10 个控件：6 个带快捷键，4 个不带。
//
// 6 个带快捷键的控件在“只写标签”版里屏幕阅读器完全读不到键位，
// 题面锚点是不知道快捷键的占比六成，即 6/10；补进描述后为 0/10。
func ShortcutPanel() []ShortcutControl {
	return []ShortcutControl{
		// dlg-main 主窗口「主页」
		{ID: "main.help", Container: "dlg-main", Role: RoleButton, NameEN: "Help", NameZH: "帮助", Chord: MustChord("F1")},
		{ID: "main.save", Container: "dlg-main", Role: RoleButton, NameEN: "Save", NameZH: "保存", Chord: MustChord("Ctrl+S")},
		{ID: "main.cancel", Container: "dlg-main", Role: RoleButton, NameEN: "Cancel", NameZH: "取消", Chord: MustChord("Escape")},
		{ID: "main.search", Container: "dlg-main", Role: RoleButton, NameEN: "Search", NameZH: "搜索"},
		{ID: "main.zoom", Container: "dlg-main", Role: RoleButton, NameEN: "Zoom", NameZH: "缩放"},

		// menu-tray 托盘菜单
		{ID: "tray.open", Container: "menu-tray", Role: RoleTrayItem, NameEN: "Open", NameZH: "打开", Chord: MustChord("Ctrl+O")},
		{ID: "tray.settings", Container: "menu-tray", Role: RoleTrayItem, NameEN: "Settings", NameZH: "设置", Chord: MustChord("Ctrl+Comma")},
		{ID: "tray.exit", Container: "menu-tray", Role: RoleTrayItem, NameEN: "Exit", NameZH: "退出", Chord: MustChord("Ctrl+Q")},

		// dlg-prefs 设置窗口
		{ID: "prefs.theme", Container: "dlg-prefs", Role: RoleButton, NameEN: "Theme", NameZH: "主题"},
		{ID: "main.dropzone", Container: "dlg-main", Role: RoleButton, NameEN: "Drop files", NameZH: "拖放文件"},
	}
}

// RequiredShortcutSet 返回必须播报快捷键的控件集合。
//
// 准入规则只有一条：控件在界面上呈现了快捷键（Chord 非零），
// 无论它是按钮还是菜单项，都必须把同一个键位写进可访问描述。
// 没有快捷键的控件不在此集合，避免给读屏用户增加无意义朗读。
func RequiredShortcutSet(cs []ShortcutControl) []ShortcutControl {
	var out []ShortcutControl
	for _, c := range cs {
		if !c.Chord.Zero() {
			out = append(out, c)
		}
	}
	return out
}

// Bindings 是可自定义的键位表：控件 ID -> 当前键位。
// 播报文本每次都从这张表与控件表现算，不缓存旧字符串。
type Bindings struct {
	chords map[string]Chord
}

// NewBindings 建一张键位表。
func NewBindings() *Bindings { return &Bindings{chords: map[string]Chord{}} }

// Set 改绑一个控件的快捷键；空键位报错，必须用非空组合。
func (b *Bindings) Set(controlID string, c Chord) error {
	if strings.TrimSpace(controlID) == "" || c.Zero() {
		return model.ErrBadOption
	}
	b.chords[controlID] = c
	return nil
}

// Rebind 用键位串改绑，例如 Rebind(panel, "main.save", "Ctrl+Alt+S")。
// 返回新键位，便于调用方立即刷新菜单/描述。
func (b *Bindings) Rebind(controlID, chordStr string) (Chord, error) {
	c, err := ParseChord(chordStr)
	if err != nil {
		return Chord{}, err
	}
	if err := b.Set(controlID, c); err != nil {
		return Chord{}, err
	}
	return c, nil
}

// Get 返回控件当前键位：自定义优先，否则回退控件默认值。
func (b *Bindings) Get(controlID string, fallback Chord) Chord {
	if b != nil {
		if c, ok := b.chords[controlID]; ok {
			return c
		}
	}
	return fallback
}

// ChordOf 返回控件在给定键位表下的当前键位。
func ChordOf(c ShortcutControl, reg *Bindings) Chord { return reg.Get(c.ID, c.Chord) }

// Announcement 返回控件在某一版本/语言/键位表下进入可访问描述的完整文案。
//
// label-only：只有名称。视觉标签上的键位对屏幕阅读器不可见，这里也不读。
// described：名称 + 本地化快捷键短句。
func Announcement(c ShortcutControl, mode ShortcutMode, loc Locale, reg *Bindings) string {
	name := c.Name(loc)
	if mode == ModeLabelOnly {
		return name
	}
	return NameWithShortcut(name, ChordOf(c, reg), loc)
}

// UnknownShortcuts 返回屏幕阅读器用户无法从描述里获知键位的控件 ID。
// label-only 版就是所有带快捷键的控件；described 版为空集。
func UnknownShortcuts(cs []ShortcutControl, mode ShortcutMode, reg *Bindings) []string {
	var out []string
	for _, c := range cs {
		if ChordOf(c, reg).Zero() {
			continue
		}
		if mode == ModeDescribed {
			continue
		}
		out = append(out, c.ID)
	}
	return out
}

// UnknownRatePercent 返回不知道快捷键的占比（0–100）。分母是全部控件，
// 与题面“六成”同口径：10 个控件里 6 个的键位无法被读到。
func UnknownRatePercent(cs []ShortcutControl, mode ShortcutMode, reg *Bindings) float64 {
	if len(cs) == 0 {
		return 0
	}
	return float64(len(UnknownShortcuts(cs, mode, reg))) / float64(len(cs)) * 100
}

// 误按率口径：每 100 次操作中按错快捷键的次数。
// 不知道键位的人只能凭记忆猜，误按高；知道键位的人仍会手误，但低一个量级。
const (
	MispressPer100Unknown = 30
	MispressPer100Known   = 5
	AttemptsPerControl    = 100
)

// MispressTotal 返回一版在全部控件各操作 100 次下的误按总次数。
// 没有快捷键的控件不计入误按（它们本来就不靠快捷键触发）。
func MispressTotal(cs []ShortcutControl, mode ShortcutMode, reg *Bindings) int {
	n := 0
	for _, c := range cs {
		if ChordOf(c, reg).Zero() {
			continue
		}
		if mode == ModeDescribed {
			n += MispressPer100Known * AttemptsPerControl / 100
		} else {
			n += MispressPer100Unknown * AttemptsPerControl / 100
		}
	}
	return n
}

// MispressRatePercent 返回误按总次数占全部操作次数的百分比。
func MispressRatePercent(cs []ShortcutControl, mode ShortcutMode, reg *Bindings) float64 {
	if len(cs) == 0 {
		return 0
	}
	return float64(MispressTotal(cs, mode, reg)) / float64(len(cs)*AttemptsPerControl) * 100
}

// 朗读时长估算参数（规划值，非真机采样）。
//
// 中文按汉字 160ms、拉丁字母/数字 100ms、空格等分隔 60ms 计；
// 英文按字母 90ms、分隔 55ms 计。读屏语速因人而异，这里只用于
// 核对“补描述后多读多久”的量级，并设预算上限防止描述失控。
const (
	SpeechHanMS   = 160
	SpeechLatinMS = 100
	SpeechSpaceMS = 60

	SpeechLetterEN = 90
	SpeechSpaceEN  = 55

	// MaxShortcutClauseMS 是单条快捷键短句的朗读时长上限。
	// 超过上限说明键位写法或本地化文案需要压缩（如用更短的键名）。
	MaxShortcutClauseMS = 2500
	// MaxAverageOverheadMS 是全面板平均每条播报新增时长的上限。
	MaxAverageOverheadMS = 1800
)

// SpeechMS 估算一段播报文本的朗读时长。
func SpeechMS(s string, loc Locale) int {
	ms := 0
	for _, r := range s {
		switch {
		case r >= 0x4E00 && r <= 0x9FFF:
			ms += SpeechHanMS
		case r == ' ':
			if loc == LocaleEN {
				ms += SpeechSpaceEN
			} else {
				ms += SpeechSpaceMS
			}
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
			if loc == LocaleEN {
				ms += SpeechLetterEN
			} else {
				ms += SpeechLatinMS
			}
		default:
			ms += SpeechSpaceMS
		}
	}
	return ms
}

// AnnouncementMS 返回一条播报的朗读时长。
func AnnouncementMS(c ShortcutControl, mode ShortcutMode, loc Locale, reg *Bindings) int {
	return SpeechMS(Announcement(c, mode, loc, reg), loc)
}

// ReadDuration 是一版播报的总时长核对结果。
type ReadDuration struct {
	PerControl []int // 每个控件的单次播报时长（ms）
	Total      int   // 全面板读一遍的总时长（ms）
	Average    int   // 平均每个控件的播报时长（ms）
}

// MeasureRead 统计一版播报的朗读时长。
func MeasureRead(cs []ShortcutControl, mode ShortcutMode, loc Locale, reg *Bindings) ReadDuration {
	r := ReadDuration{PerControl: make([]int, len(cs))}
	for i, c := range cs {
		r.PerControl[i] = AnnouncementMS(c, mode, loc, reg)
		r.Total += r.PerControl[i]
	}
	if len(cs) > 0 {
		r.Average = r.Total / len(cs)
	}
	return r
}

// OverheadMS 返回进入描述后每条播报平均新增的朗读时长（ms）。
// 这是补快捷键的朗读代价，与误按下降做权衡。
func OverheadMS(cs []ShortcutControl, loc Locale, reg *Bindings) int {
	before := MeasureRead(cs, ModeLabelOnly, loc, reg)
	after := MeasureRead(cs, ModeDescribed, loc, reg)
	return after.Average - before.Average
}

// OverheadTotalMS 返回全面板读一遍新增的总时长（ms）。
func OverheadTotalMS(cs []ShortcutControl, loc Locale, reg *Bindings) int {
	before := MeasureRead(cs, ModeLabelOnly, loc, reg)
	after := MeasureRead(cs, ModeDescribed, loc, reg)
	return after.Total - before.Total
}

// MaxClauseMS 返回 described 版里单条快捷键短句的最大朗读时长。
func MaxClauseMS(cs []ShortcutControl, loc Locale, reg *Bindings) int {
	max := 0
	for _, c := range cs {
		clause := ShortcutClause(ChordOf(c, reg), loc)
		if ms := SpeechMS(clause, loc); ms > max {
			max = ms
		}
	}
	return max
}

// DurationDelta 返回两版总朗读时长的差值（described - label-only）。
func DurationDelta(cs []ShortcutControl, loc Locale, reg *Bindings) int {
	return OverheadTotalMS(cs, loc, reg)
}

// ShortcutMenu 是一个每次打开都要现算描述的菜单。
type ShortcutMenu struct {
	ID    string
	Items []ShortcutControl
}

// AppTrayMenu 返回与托盘菜单同源的三个菜单项，供菜单刷新演示使用。
func AppTrayMenu() ShortcutMenu {
	items := ShortcutPanel()
	var tray []ShortcutControl
	for _, c := range items {
		if c.Container == "menu-tray" {
			tray = append(tray, c)
		}
	}
	return ShortcutMenu{ID: "menu-tray", Items: tray}
}

// MenuOpen 是一次菜单打开的播报快照。
type MenuOpen struct {
	ID      string
	Seq     int
	Anchors []string // 每项的可访问描述文案
}

// Open 现算一次菜单描述并递增打开序号。
//
// 不缓存任何字符串：菜单每次打开都从这里重算，因此改绑后下一次打开
// 立即读到新键位。若调用方缓存了上一次的 Anchors，就会读到旧键位，
// 这是本接口把“现算”放在唯一出口的原因。
func (m *ShortcutMenu) Open(mode ShortcutMode, loc Locale, reg *Bindings, seq int) MenuOpen {
	op := MenuOpen{ID: m.ID, Seq: seq}
	for _, c := range m.Items {
		op.Anchors = append(op.Anchors, Announcement(c, mode, loc, reg))
	}
	return op
}

// FindAnchor 返回某一控件在快照里的描述文案；找不到返回空串。
func (op MenuOpen) FindAnchor(cs []ShortcutControl, id string) string {
	for i, c := range cs {
		if c.ID == id && i < len(op.Anchors) {
			return op.Anchors[i]
		}
	}
	return ""
}

// Quote 是报告表格的一行。
type Quote struct {
	Loc       Locale
	Mode      ShortcutMode
	UnknownPc float64
	Mispress  int
	ReadMS    int
}

// Compare 复算两版在两语言下的四个核心指标。
func Compare(cs []ShortcutControl, reg *Bindings) []Quote {
	var out []Quote
	for _, loc := range []Locale{LocaleZH, LocaleEN} {
		for _, mode := range []ShortcutMode{ModeLabelOnly, ModeDescribed} {
			out = append(out, Quote{
				Loc:       loc,
				Mode:      mode,
				UnknownPc: UnknownRatePercent(cs, mode, reg),
				Mispress:  MispressTotal(cs, mode, reg),
				ReadMS:    MeasureRead(cs, mode, loc, reg).Total,
			})
		}
	}
	return out
}

// MispressSaved 返回补描述后减少的误按次数（label-only - described）。
func MispressSaved(cs []ShortcutControl, reg *Bindings) int {
	return MispressTotal(cs, ModeLabelOnly, reg) - MispressTotal(cs, ModeDescribed, reg)
}

// ShortcutBudgetOK 检查单条短句与平均新增时长是否都在预算内。
func ShortcutBudgetOK(cs []ShortcutControl, loc Locale, reg *Bindings) (ok bool, maxClause, avgOverhead int, reasons []string) {
	maxClause = MaxClauseMS(cs, loc, reg)
	avgOverhead = OverheadMS(cs, loc, reg)
	ok = true
	if maxClause > MaxShortcutClauseMS {
		ok = false
		reasons = append(reasons, fmt.Sprintf("%s 单条短句 %dms 超过上限 %dms", loc, maxClause, MaxShortcutClauseMS))
	}
	if avgOverhead > MaxAverageOverheadMS {
		ok = false
		reasons = append(reasons, fmt.Sprintf("%s 平均新增 %dms 超过上限 %dms", loc, avgOverhead, MaxAverageOverheadMS))
	}
	return ok, maxClause, avgOverhead, reasons
}
