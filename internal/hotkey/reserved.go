package hotkey

import "strings"

// 保留位分级，决定命中时的检测与提示策略。
const (
	// TierSystem 操作系统外壳保留键（任务切换、截图、锁屏等）。
	TierSystem = "system"
	// TierIME 输入法保留键，本次事故的直接来源。
	TierIME = "ime"
	// TierAccessibility 无障碍保留键（粘滞键、放大、屏幕阅读器等）。
	TierAccessibility = "accessibility"
	// TierDesktop 桌面环境/窗口管理器保留键（虚拟桌面、分屏等）。
	TierDesktop = "desktop"
)

// ReservedEntry 是一条系统侧保留键位。
// 普通组合键填 Chord；顺序触发类（如连按 5 次 Shift）无法表达为单个
// Chord，填 Special，二者互斥。
type ReservedEntry struct {
	Chord    Chord
	Special  string // 顺序类键位的人类可读描述，如 "Shift×5"
	Tier     string
	Owner    string // 占用方，用于弹窗告诉用户“被谁占了”
	Platform string // 空串表示跨平台；否则为 windows / macos / linux
}

// MustReserved 建一条组合键保留位。
func MustReserved(chord, tier, owner, platform string) ReservedEntry {
	return ReservedEntry{Chord: MustParse(chord), Tier: tier, Owner: owner, Platform: platform}
}

// SpecialReserved 建一条顺序触发类保留位。
func SpecialReserved(seq, tier, owner, platform string) ReservedEntry {
	return ReservedEntry{Special: seq, Tier: tier, Owner: owner, Platform: platform}
}

// defaultReserved 是必检的静态保留位基线，按事故复盘的四档来源整理：
//
//   - IME：中/英切换、简/繁切换、软键盘、输入法菜单（10:02 事故即命中本档）
//   - System：任务切换、锁屏、截图、运行、任务管理器、显示桌面
//   - Accessibility：粘滞键、切换键、放大镜、高对比、屏幕阅读器
//   - Desktop：虚拟桌面、窗口分屏、应用切换（各平台 DE 常见默认）
//
// 规则：应用注册的【每一个】全局键位都必须过这张表，表之外再做应用内
// 互查；新增全局绑定不允许加白跳过检测。
func defaultReserved() []ReservedEntry {
	return []ReservedEntry{
		// ---- 输入法（最高危：各 IME 默认键位高度重叠且静默抢占）----
		MustReserved("Ctrl+Space", TierIME, "输入法：中英文切换", ""),
		MustReserved("Ctrl+Shift", TierIME, "输入法：输入法切换", "windows"),
		MustReserved("Alt+Shift", TierIME, "输入法：输入语言切换", "windows"),
		MustReserved("Ctrl+Period", TierIME, "输入法：表情/符号面板", ""),
		MustReserved("Ctrl+Comma", TierIME, "输入法：符号面板", "macos"),
		MustReserved("Ctrl+Alt+F", TierIME, "输入法：简繁切换", "macos"),
		MustReserved("Super+Space", TierIME, "输入法：输入法切换", "macos"),
		MustReserved("Ctrl+Alt+Space", TierIME, "输入法：候选/软键盘", "linux"),
		MustReserved("Ctrl+Shift+E", TierIME, "输入法：英文模式", "windows"),
		MustReserved("Ctrl+Shift+K", TierIME, "输入法：软键盘", "windows"),

		// ---- 系统外壳 ----
		MustReserved("Alt+Tab", TierSystem, "系统：任务切换", ""),
		MustReserved("Alt+F4", TierSystem, "系统：关闭窗口", ""),
		MustReserved("Ctrl+Alt+Delete", TierSystem, "系统：安全桌面", "windows"),
		MustReserved("Ctrl+Shift+Escape", TierSystem, "系统：任务管理器", "windows"),
		MustReserved("Super+L", TierSystem, "系统：锁屏", "windows"),
		MustReserved("Ctrl+Alt+L", TierSystem, "系统：锁屏", "linux"),
		MustReserved("Ctrl+Command+Q", TierSystem, "系统：锁屏", "macos"),
		MustReserved("Super+R", TierSystem, "系统：运行", "windows"),
		MustReserved("Super+D", TierSystem, "系统：显示桌面", "windows"),
		MustReserved("Super+E", TierSystem, "系统：资源管理器", "windows"),
		MustReserved("Super+M", TierSystem, "系统：最小化全部", "windows"),
		MustReserved("PrintScreen", TierSystem, "系统：截图", ""),
		MustReserved("Alt+PrintScreen", TierSystem, "系统：窗口截图", "windows"),
		MustReserved("Super+Shift+S", TierSystem, "系统：区域截图", "windows"),
		MustReserved("Shift+Command+3", TierSystem, "系统：全屏截图", "macos"),
		MustReserved("Shift+Command+4", TierSystem, "系统：区域截图", "macos"),
		MustReserved("Shift+Command+5", TierSystem, "系统：截图工具栏", "macos"),
		MustReserved("Command+Space", TierSystem, "系统：聚焦搜索", "macos"),
		MustReserved("Command+Tab", TierSystem, "系统：应用切换", "macos"),
		MustReserved("Command+Q", TierSystem, "系统：退出应用", "macos"),
		MustReserved("Command+W", TierSystem, "系统：关闭窗口", "macos"),
		MustReserved("Command+M", TierSystem, "系统：最小化", "macos"),
		MustReserved("Ctrl+Alt+T", TierSystem, "系统：终端", "linux"),

		// ---- 无障碍（顺序触发类放 Special，组合键放 Chord）----
		SpecialReserved("Shift×5", TierAccessibility, "无障碍：粘滞键", "windows"),
		SpecialReserved("NumLock×5", TierAccessibility, "无障碍：切换键", "windows"),
		MustReserved("Super+=", TierAccessibility, "无障碍：放大镜放大", "windows"),
		MustReserved("Super+-", TierAccessibility, "无障碍：放大镜缩小", "windows"),
		MustReserved("Alt+Shift+PrintScreen", TierAccessibility, "无障碍：高对比度", "windows"),
		MustReserved("Ctrl+Super+Enter", TierAccessibility, "无障碍：屏幕阅读器", "windows"),
		MustReserved("Command+F5", TierAccessibility, "无障碍：VoiceOver", "macos"),
		MustReserved("Ctrl+Alt+Space", TierAccessibility, "无障碍：放大镜", "linux"),

		// ---- 桌面环境 / 窗口管理 ----
		MustReserved("Super+Tab", TierDesktop, "桌面：应用切换", "linux"),
		MustReserved("Super+Up", TierDesktop, "桌面：最大化", ""),
		MustReserved("Super+Down", TierDesktop, "桌面：还原/最小化", ""),
		MustReserved("Super+Left", TierDesktop, "桌面：左分屏", ""),
		MustReserved("Super+Right", TierDesktop, "桌面：右分屏", ""),
		MustReserved("Ctrl+Alt+Left", TierDesktop, "桌面：左虚拟桌面", "linux"),
		MustReserved("Ctrl+Alt+Right", TierDesktop, "桌面：右虚拟桌面", "linux"),
		MustReserved("Ctrl+Super+Left", TierDesktop, "桌面：左虚拟桌面", "windows"),
		MustReserved("Ctrl+Super+Right", TierDesktop, "桌面：右虚拟桌面", "windows"),
		MustReserved("Ctrl+Up", TierDesktop, "桌面：调度中心", "macos"),
		MustReserved("Ctrl+Left", TierDesktop, "桌面：左空间", "macos"),
		MustReserved("Ctrl+Right", TierDesktop, "桌面：右空间", "macos"),
	}
}

// Detector 做静态保留位 + 应用内已注册键位的双重冲突检测。
type Detector struct {
	reserved map[string]ReservedEntry // 组合键：canonical -> entry
	specials []ReservedEntry          // 顺序触发类
	platform string
}

// NewDetector 建检测器，platform 取 windows / macos / linux；
// 为空时只匹配跨平台保留位。
func NewDetector(platform string) *Detector {
	d := &Detector{reserved: map[string]ReservedEntry{}, platform: strings.ToLower(platform)}
	for _, e := range defaultReserved() {
		// 平台不匹配的条目不进表；空平台条目全平台生效。
		if e.Platform != "" && e.Platform != d.platform {
			continue
		}
		if e.Special != "" {
			d.specials = append(d.specials, e)
			continue
		}
		// 同一规范化串被多条命中时保留更具体（带平台）的一条。
		if old, ok := d.reserved[e.Chord.canonical()]; ok && old.Platform != "" && e.Platform == "" {
			continue
		}
		d.reserved[e.Chord.canonical()] = e
	}
	return d
}

// CheckReserved 查系统保留位，未命中返回 nil。
func (d *Detector) CheckReserved(c Chord) *ReservedEntry {
	if e, ok := d.reserved[c.canonical()]; ok {
		return &e
	}
	return nil
}

// SpecialReserved 列出顺序触发类保留位（组合键模型表达不了的那部分）。
func (d *Detector) SpecialReserved() []ReservedEntry {
	return append([]ReservedEntry(nil), d.specials...)
}

// MustCheck 返回必须做冲突检测的键位集合：
// 应用自身注册的全局键位 ∪ 当前平台的静态组合键保留位。
// 含义是：应用每注册一个全局键，集合就强制扩大一条，不存在“免检”绑定。
// 顺序触发类用 SpecialReserved() 单独列。
func (d *Detector) MustCheck(registered []Chord) []Chord {
	seen := map[string]bool{}
	var out []Chord
	add := func(c Chord) {
		k := c.canonical()
		if !seen[k] {
			seen[k] = true
			out = append(out, c)
		}
	}
	for _, c := range registered {
		add(c)
	}
	for _, e := range d.reserved {
		add(e.Chord)
	}
	return sortChords(out)
}

// ReservedByTier 按分级统计保留位数量（含顺序触发类），给复盘报告用。
func (d *Detector) ReservedByTier() map[string]int {
	out := map[string]int{}
	for _, e := range d.reserved {
		out[e.Tier]++
	}
	for _, e := range d.specials {
		out[e.Tier]++
	}
	return out
}
