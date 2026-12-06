// Package pathdecode 是进程内唯一的路径字节解码点。
//
// 背景：旧实现把路径按单字节转字符，非 ASCII 字节一律写成 '?'，
// 中文路径因此变成问号；拖拽入口与“打开”菜单入口各自实现了一份，
// 修一处另一处仍然是坏的。本包把解码收敛到一处，入口只做适配调用。
//
// 约定：入口拿到的是平台原始字节——Linux/macOS 的路径是 UTF-8，
// Windows 的 ANSI 入口（WM_DROPFILES、旧式菜单命令）按当前代码页 ACP
// 出字节。解码结果保证是合法 UTF-8，并且对已经是 UTF-8 的输入幂等。
//
// 解码顺序：
//  1. 输入是合法 UTF-8 且字符全部可信（路径字符、中日韩、全角等）→ 原样返回。
//  2. 否则用系统默认编码解码；系统解码必须无损（可逆、无替换字符）才采用。
//  3. 都失败时保留原始字节，绝不逐字节替换成 '?'。
//
// 第 1 步之后还要看一眼系统解码：部分 GBK 字节恰好也是合法 UTF-8
// （如“系统”的 CF B5 CD B3 会解出希腊字母），此时以可信字符集判定归属。
package pathdecode

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/ianaindex"
	"golang.org/x/text/encoding/japanese"
	"golang.org/x/text/encoding/korean"
	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/encoding/traditionalchinese"
)

// System 描述一个运行环境的路径编码。
type System struct {
	CodePage uint32            // Windows ANSI 代码页；UTF-8 环境为 65001
	Charset  string            // 人类可读的编码名，如 "GBK"
	enc      encoding.Encoding // nil 表示 UTF-8（无需转码）
}

// UTF8 返回 UTF-8 环境的编码描述（Linux/macOS 默认）。
func UTF8() System { return System{CodePage: 65001, Charset: "UTF-8"} }

// Name 返回编码名。
func (s System) Name() string {
	if s.Charset == "" {
		return "UTF-8"
	}
	return s.Charset
}

// IsUTF8 报告该系统是否以 UTF-8 直接交付路径。
func (s System) IsUTF8() bool { return s.enc == nil }

// FromCodePage 把 Windows ANSI 代码页映射为编码。
// 未知代码页按 UTF-8 处理：宁可不转码，也不猜一个编码把路径解坏。
func FromCodePage(cp uint32) System {
	switch cp {
	case 0, 65001:
		return UTF8()
	case 936:
		return System{CodePage: cp, Charset: "GBK", enc: simplifiedchinese.GBK}
	case 54936:
		return System{CodePage: cp, Charset: "GB18030", enc: simplifiedchinese.GB18030}
	case 950:
		return System{CodePage: cp, Charset: "Big5", enc: traditionalchinese.Big5}
	case 932, 943:
		return System{CodePage: cp, Charset: "Shift_JIS", enc: japanese.ShiftJIS}
	case 949:
		return System{CodePage: cp, Charset: "EUC-KR", enc: korean.EUCKR}
	case 437:
		return System{CodePage: cp, Charset: "IBM437", enc: charmap.CodePage437}
	case 850:
		return System{CodePage: cp, Charset: "IBM850", enc: charmap.CodePage850}
	case 866:
		return System{CodePage: cp, Charset: "IBM866", enc: charmap.CodePage866}
	case 874:
		return System{CodePage: cp, Charset: "Windows-874", enc: charmap.Windows874}
	case 1250:
		return System{CodePage: cp, Charset: "Windows-1250", enc: charmap.Windows1250}
	case 1251:
		return System{CodePage: cp, Charset: "Windows-1251", enc: charmap.Windows1251}
	case 1252:
		return System{CodePage: cp, Charset: "Windows-1252", enc: charmap.Windows1252}
	case 20866:
		return System{CodePage: cp, Charset: "KOI8-R", enc: charmap.KOI8R}
	case 28591:
		return System{CodePage: cp, Charset: "ISO-8859-1", enc: charmap.ISO8859_1}
	default:
		return UTF8()
	}
}

// Lookup 按编码名构造 System，名字按 IANA 别名解析（如 GBK、CP936、Big5）。
func Lookup(name string) (System, bool) {
	n := strings.TrimSpace(name)
	if n == "" {
		return System{}, false
	}
	switch strings.ToLower(n) {
	case "utf-8", "utf8", "65001":
		return UTF8(), true
	}
	enc, err := ianaindex.IANA.Encoding(n)
	if err != nil || enc == nil {
		return System{}, false
	}
	canonical := n
	if disp, err := ianaindex.IANA.Name(enc); err == nil && disp != "" {
		canonical = disp
	}
	return System{Charset: canonical, enc: enc}, true
}

// Decode 用进程的系统默认编码解码一个原始路径。
func Decode(raw string) string { return Default().Decode(raw) }

// DecodeAll 逐个解码一组原始路径，保持顺序与空串。
func DecodeAll(raw []string) []string {
	if raw == nil {
		return nil
	}
	out := make([]string, len(raw))
	for i, p := range raw {
		out[i] = Decode(p)
	}
	return out
}

// Decode 把一个原始路径字节串解码为合法 UTF-8。
func (s System) Decode(raw string) string {
	if raw == "" {
		return raw
	}
	if utf8.ValidString(raw) {
		if s.enc == nil {
			return raw // UTF-8 环境：字节已经是最终答案
		}
		sysText, lossless := s.decodeSystem(raw)
		if !lossless || plausibleText(raw) {
			// 输入本身像正常文本，就尊重它；这样 UTF-8 路径
			// 不会被系统编码二次转码成乱码。
			return raw
		}
		if plausibleText(sysText) {
			return sysText // GBK 字节恰好也是合法 UTF-8 的歧义情形
		}
		if badRuneCount(sysText) < badRuneCount(raw) {
			return sysText
		}
		return raw
	}
	if s.enc == nil {
		// 唯一可行的编码就是 UTF-8，但它不合法：保留原始字节，
		// 不做逐字节替换（旧实现正是在这里拼出 '?'）。
		return raw
	}
	if sysText, lossless := s.decodeSystem(raw); lossless {
		return sysText
	}
	// 系统默认也解不完整：保留原始字节，交给上层决定，
	// 而不是拼一串 '?' 假装解码成功。
	return raw
}

// Encode 把文本编码成该系统的原始字节。用于构造入口输入与审计往返核对，
// 不是生产路径的一部分。
func (s System) Encode(text string) (string, error) {
	if s.enc == nil {
		return text, nil
	}
	return s.enc.NewEncoder().String(text)
}

// decodeSystem 用系统编码解码，并要求结果无损：
// 没有替换字符，且重新编码能逐字节还原输入。
func (s System) decodeSystem(raw string) (string, bool) {
	if s.enc == nil {
		return raw, utf8.ValidString(raw)
	}
	dec, err := s.enc.NewDecoder().String(raw)
	if err != nil || strings.ContainsRune(dec, utf8.RuneError) {
		return "", false
	}
	back, err := s.enc.NewEncoder().String(dec)
	if err != nil || back != raw {
		return "", false
	}
	return dec, true
}

// plausibleRune 判断一个字符是否像路径里会出现的内容。
// 拉丁字母、中日韩、假名、谚文、全角与常用标点算可信；
// 希腊文、西里尔文、符号区、私用区等视为可疑——GBK 字节被误当
// UTF-8 时几乎总是落在这些块里。
func plausibleRune(r rune) bool {
	switch {
	case r >= 0x20 && r < 0x7F: // 可打印 ASCII（含路径分隔符）
		return true
	case r >= 0x00A0 && r <= 0x017F && r != 0x00D7 && r != 0x00F7: // 拉丁补充/扩展字母
		return true
	case r >= 0x2000 && r <= 0x206F: // 常用标点
		return true
	case r >= 0x3040 && r <= 0x312F: // 假名、注音
		return true
	case r >= 0x3400 && r <= 0x4DBF: // 中日韩扩展 A
		return true
	case r >= 0x4E00 && r <= 0x9FFF: // 中日韩统一表意
		return true
	case r >= 0xAC00 && r <= 0xD7AF: // 谚文
		return true
	case r >= 0xF900 && r <= 0xFAFF: // 兼容表意
		return true
	case r >= 0xFE30 && r <= 0xFE4F: // 兼容标点
		return true
	case r >= 0xFF00 && r <= 0xFFEF: // 全角/半角形式
		return true
	}
	return false
}

// plausibleText 报告整串是否都由可信字符组成（且是合法 UTF-8）。
func plausibleText(s string) bool {
	if !utf8.ValidString(s) {
		return false
	}
	for _, r := range s {
		if !plausibleRune(r) {
			return false
		}
	}
	return true
}

// badRuneCount 统计可疑字符数，用于两个候选都不可信时择少。
func badRuneCount(s string) int {
	n := 0
	for _, r := range s {
		if r == utf8.RuneError || !plausibleRune(r) {
			n++
		}
	}
	return n
}

// String 便于日志与审计输出。
func (s System) String() string {
	return fmt.Sprintf("%s (cp%d)", s.Name(), s.CodePage)
}
