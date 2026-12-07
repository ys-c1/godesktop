// Package accessibility 的快捷键播报部分：把视觉标签里的快捷键
// 读进控件的可访问描述，并按语言与用户自定义键位实时重算。
//
// 视觉标签能看到 “Ctrl+S” 不代表屏幕阅读器能读到它。只写标签时，
// 快捷键停留在像素上；进入描述后，它才成为屏幕阅读器可查询的信息。
package accessibility

import (
	"errors"
	"strings"
)

// 快捷键解析与播报错误。
var (
	ErrShortcutEmpty = errors.New("快捷键为空或缺少主键")
	ErrShortcutBad   = errors.New("快捷键格式非法")
)

// Locale 是播报语言标识。
type Locale string

const (
	LocaleZH Locale = "zh-CN"
	LocaleEN Locale = "en-US"
)

// Role 是控件角色；按钮与菜单项的播报口径分开统计。
type Role string

const (
	RoleButton   Role = "button"
	RoleMenuItem Role = "menu-item"
	RoleTrayItem Role = "tray-item"
)

// Mod 是修饰键位掩码。
type Mod uint8

const (
	ModCtrl  Mod = 1 << iota // Ctrl / Control
	ModAlt                   // Alt / Option
	ModShift                 // Shift
	ModSuper                 // Win / Cmd / Super
)

// Chord 是规范化后的一组组合键。
// Key 为空表示纯修饰键组合（如 Ctrl+Shift），此时仍必须有修饰键。
type Chord struct {
	Mods Mod
	Key  string // 主键统一大写，如 "S"、"F1"、"SPACE"
}

var modAlias = map[string]Mod{
	"CTRL": ModCtrl, "CONTROL": ModCtrl,
	"ALT": ModAlt, "OPTION": ModAlt,
	"SHIFT": ModShift,
	"SUPER": ModSuper, "WIN": ModSuper, "WINDOWS": ModSuper,
	"CMD": ModSuper, "COMMAND": ModSuper, "META": ModSuper,
}

var keyAlias = map[string]string{
	"ESC":      "ESCAPE",
	"RETURN":   "ENTER",
	"DEL":      "DELETE",
	"INS":      "INSERT",
	",":        "COMMA",
	".":        "PERIOD",
	" ":        "SPACE",
	"SPACEBAR": "SPACE",
}

var modOrder = []struct {
	m Mod
	s string
}{
	{ModCtrl, "Ctrl"},
	{ModAlt, "Alt"},
	{ModShift, "Shift"},
	{ModSuper, "Super"},
}

// ParseChord 解析 “Ctrl+Shift+K” 这类串。大小写、顺序不敏感，
// 重复修饰键只算一次；允许纯修饰键组合，但空串、未知空段、
// 两个主键都会报错。
func ParseChord(s string) (Chord, error) {
	raw := strings.Split(strings.TrimSpace(s), "+")
	var mods Mod
	var key string
	seen := 0
	for _, part := range raw {
		t := strings.ToUpper(strings.TrimSpace(part))
		if t == "" {
			return Chord{}, ErrShortcutBad
		}
		seen++
		if m, ok := modAlias[t]; ok {
			mods |= m
			continue
		}
		if key != "" {
			return Chord{}, ErrShortcutBad
		}
		if alias, ok := keyAlias[t]; ok {
			t = alias
		}
		key = t
	}
	if seen == 0 {
		return Chord{}, ErrShortcutEmpty
	}
	if mods == 0 && key == "" {
		return Chord{}, ErrShortcutEmpty
	}
	return Chord{Mods: mods, Key: key}, nil
}

// MustChord 供静态控件表使用；表写错应在开发期暴露。
func MustChord(s string) Chord {
	c, err := ParseChord(s)
	if err != nil {
		panic("accessibility: 快捷键表非法 " + s + ": " + err.Error())
	}
	return c
}

// Canonical 输出稳定的英文规范串，仅用于调试、去重与冲突判定；
// 播报出口必须走 SpeakChord，不能直接读这个串。
func (c Chord) Canonical() string {
	var parts []string
	for _, mo := range modOrder {
		if c.Mods&mo.m != 0 {
			parts = append(parts, mo.s)
		}
	}
	if c.Key != "" {
		parts = append(parts, c.Key)
	}
	return strings.Join(parts, "+")
}

// Zero 报告是否为空键位。
func (c Chord) Zero() bool { return c.Mods == 0 && c.Key == "" }

// 命名键的口语名。中文用户听不懂 “Space/Enter/Escape” 这类英文键名，
// 播报时必须换成中文键名；字母键与数字键保留原字符，由读屏按语言读出。
var namedKeySpeech = map[string]struct{ zh, en string }{
	"SPACE":     {"空格键", "Space"},
	"ENTER":     {"回车键", "Enter"},
	"ESCAPE":    {"退出键", "Escape"},
	"TAB":       {"制表键", "Tab"},
	"BACKSPACE": {"退格键", "Backspace"},
	"DELETE":    {"删除键", "Delete"},
	"INSERT":    {"插入键", "Insert"},
	"UP":        {"上方向键", "Up arrow"},
	"DOWN":      {"下方向键", "Down arrow"},
	"LEFT":      {"左方向键", "Left arrow"},
	"RIGHT":     {"右方向键", "Right arrow"},
	"HOME":      {"起始键", "Home"},
	"END":       {"结束键", "End"},
	"PAGEUP":    {"上翻页键", "Page Up"},
	"PAGEDOWN":  {"下翻页键", "Page Down"},
	"COMMA":     {"逗号键", "Comma"},
	"PERIOD":    {"句号键", "Period"},
	"PLUS":      {"加号键", "Plus"},
	"MINUS":     {"减号键", "Minus"},
}

// modifierSpeech 是修饰键的口语名。Ctrl/Alt/Shift 在中文环境里已按字母读，
// 但 Win/Cmd 需要落到用户熟悉的系统键名，不能直接读 “Super”。
func modifierSpeech(m Mod, loc Locale) string {
	switch m {
	case ModCtrl:
		if loc == LocaleEN {
			return "Control"
		}
		return "Ctrl"
	case ModAlt:
		if loc == LocaleEN {
			return "Alt"
		}
		return "Alt"
	case ModShift:
		return "Shift"
	case ModSuper:
		if loc == LocaleEN {
			return "Windows"
		}
		return "Win"
	}
	return ""
}

func keySpeech(key string, loc Locale) string {
	if n, ok := namedKeySpeech[key]; ok {
		if loc == LocaleEN {
			return n.en
		}
		return n.zh
	}
	if loc == LocaleEN {
		return key
	}
	// 字母与数字在中文读屏里按字符读出即可；“F1” 这类功能键保留。
	return key
}

// SpeakChord 把组合键转成可朗读的口语串。
//
// 中文用 “加/再按”，英文用 “plus”；命名键必须换成目标语言的键名。
// 例：zh “Ctrl 加 Shift 加 空格键”，en “Control plus Shift plus Space”。
func SpeakChord(c Chord, loc Locale) string {
	if c.Zero() {
		return ""
	}
	var parts []string
	for _, mo := range modOrder {
		if c.Mods&mo.m != 0 {
			parts = append(parts, modifierSpeech(mo.m, loc))
		}
	}
	if c.Key != "" {
		parts = append(parts, keySpeech(c.Key, loc))
	}
	joiner := " 加 "
	if loc == LocaleEN {
		joiner = " plus "
	}
	return strings.Join(parts, joiner)
}

// ShortcutClause 返回描述里追加的快捷键短句。
func ShortcutClause(c Chord, loc Locale) string {
	s := SpeakChord(c, loc)
	if s == "" {
		return ""
	}
	if loc == LocaleEN {
		return "shortcut " + s
	}
	return "快捷键 " + s
}

// NameWithShortcut 在控件名称后追加快捷键，得到进入可访问描述的完整文案。
func NameWithShortcut(name string, c Chord, loc Locale) string {
	name = strings.TrimSpace(name)
	if c.Zero() {
		return name
	}
	clause := ShortcutClause(c, loc)
	if loc == LocaleEN {
		if name == "" {
			return clause
		}
		return name + ", " + clause
	}
	if name == "" {
		return clause
	}
	return name + "，" + clause
}
