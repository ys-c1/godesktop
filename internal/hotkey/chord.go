// Package hotkey 做全局快捷键的冲突检测、注册回执与换绑统计。
//
// 背景：系统层注册快捷键没有可靠回执时，注册失败会被当成成功，
// 冲突只能靠用户上报才发现。本包把“检测—回执—提示—重试”做成闭环，
// 任何失败路径都不允许静默。
package hotkey

import (
	"errors"
	"sort"
	"strings"
)

// 本包错误；用 errors.Is 判定。
var (
	// ErrConflict 键位已被系统保留位或应用内其他绑定占用。
	ErrConflict = errors.New("快捷键冲突")
	// ErrEmptyChord 键位串为空或缺少主键。
	ErrEmptyChord = errors.New("快捷键为空或缺少主键")
	// ErrBadChord 键位串含无法识别的段。
	ErrBadChord = errors.New("快捷键格式非法")
	// ErrNotFound 绑定编号不存在。
	ErrNotFound = errors.New("快捷键绑定不存在")
)

// Mod 是修饰键位掩码。
type Mod uint8

const (
	Ctrl  Mod = 1 << iota // Ctrl / Control
	Alt                   // Alt / Option
	Shift                 // Shift
	Super                 // Win / Cmd / Meta / Super
)

// Chord 是规范化后的一组组合键。
// Key 为空表示纯修饰键组合（如 Ctrl+Shift，输入法切换的真实键位），
// 但零值 Mods=0/Key="" 仍由 ParseChord 拒绝。
type Chord struct {
	Mods Mod
	Key  string // 主键统一大写，如 "K"、"F4"、"SPACE"；纯修饰键组合为空
}

// modAlias 把各种写法归一到掩码位。
var modAlias = map[string]Mod{
	"CTRL": Ctrl, "CONTROL": Ctrl,
	"ALT": Alt, "OPTION": Alt,
	"SHIFT": Shift,
	"SUPER": Super, "WIN": Super, "WINDOWS": Super, "CMD": Super, "COMMAND": Super, "META": Super,
}

// keyAlias 归一主键别名。
var keyAlias = map[string]string{
	"ESC":     "ESCAPE",
	"CONTROL": "CTRL", // 单独按下的修饰键主键
	"COMMAND": "CMD",
	"WINDOWS": "WIN",
	"RETURN":  "ENTER",
	"DEL":     "DELETE",
	"INS":     "INSERT",
}

// modOrder 是规范化输出时修饰键的固定次序。
var modOrder = []struct {
	m Mod
	s string
}{
	{Ctrl, "Ctrl"},
	{Alt, "Alt"},
	{Shift, "Shift"},
	{Super, "Super"},
}

// ParseChord 解析 “Ctrl+Shift+K” 这类串，大小写、顺序不敏感，
// 重复修饰键只算一次。允许纯修饰键组合（Ctrl+Shift 等 IME 键位）；
// 空串、未知段、两个主键都会报错。
func ParseChord(s string) (Chord, error) {
	raw := strings.Split(strings.TrimSpace(s), "+")
	var mods Mod
	var key string
	seen := 0
	for _, part := range raw {
		t := strings.ToUpper(strings.TrimSpace(part))
		if t == "" {
			return Chord{}, ErrBadChord
		}
		seen++
		if m, ok := modAlias[t]; ok {
			mods |= m
			continue
		}
		if key != "" {
			return Chord{}, ErrBadChord // 两个主键
		}
		if alias, ok := keyAlias[t]; ok {
			t = alias
		}
		key = t
	}
	if seen == 0 {
		return Chord{}, ErrEmptyChord
	}
	return Chord{Mods: mods, Key: key}, nil
}

// String 输出规范化串，修饰键按 Ctrl/Alt/Shift/Super 固定次序。
// 纯修饰键组合（Key 为空）只输出修饰键部分。
func (c Chord) String() string {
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

// canonical 做映射键，等价于 String。
func (c Chord) canonical() string { return c.String() }

// MustParse 供静态保留位表使用，解析失败直接 panic（表写错应在开发期暴露）。
func MustParse(s string) Chord {
	c, err := ParseChord(s)
	if err != nil {
		panic("hotkey: 保留位表非法 " + s + ": " + err.Error())
	}
	return c
}

// sortChords 给键位集合做稳定排序，保证输出与测试可复现。
func sortChords(cs []Chord) []Chord {
	sort.Slice(cs, func(i, j int) bool { return cs[i].String() < cs[j].String() })
	return cs
}
