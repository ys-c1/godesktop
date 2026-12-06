// Package pathaudit 复刻旧解码行为并量化两种解码的乱码占比。
//
// 只用于核对与回归，不进入生产路径：生产代码的唯一解码实现是
// internal/pathdecode。本包提供：
//   - 一份合成语料（中文用户桌面上的典型路径）；
//   - 旧实现逐字节替换成 '?' 的解码复刻；
//   - 路径级/字符级乱码占比、按长度分层的构成分析。
package pathaudit

import (
	"fmt"
	"sort"
	"unicode/utf8"

	"golang.org/x/text/encoding/simplifiedchinese"
)

// Sample 是一条真值路径。Truth 是 UTF-8 正确文本；
// GBK 与 UTF8 分别模拟两种交付字节。
type Sample struct {
	Truth    string
	Kind     string // en-short / en-mid / en-long / zh-short / zh-mid / zh-long
	NonASCII bool
}

// GBK 返回 Windows cp936 入口交付的原始字节（以 string 承载）。
func (s Sample) GBK() (string, error) {
	enc, err := simplifiedchinese.GBK.NewEncoder().String(s.Truth)
	if err != nil {
		return "", err
	}
	return enc, nil
}

// UTF8 返回 UTF-8 入口交付的原始字节。
func (s Sample) UTF8() string { return s.Truth }

// LegacyDecode 复刻旧实现：路径按单字节处理，凡 >=0x80 的字节写成 '?'。
// 这就是“中文路径变问号”的直接来源。
func LegacyDecode(raw string) string {
	out := make([]byte, 0, len(raw))
	for i := 0; i < len(raw); i++ {
		if raw[i] >= 0x80 {
			out = append(out, '?')
			continue
		}
		out = append(out, raw[i])
	}
	return string(out)
}

var (
	enShortPrefix = []string{"./", "C:/", "/tmp/", "C:/x/"}
	enShortName   = []string{"a.txt", "b.md", "run.go", "img.png", "log.txt", "x.csv", "u.json", "p.zip", "d.pdf", "q.doc", "n.txt", "r.md", "m.go", "s.log", "t.csv"}

	enMidPrefix = []string{"C:/Users/ys/Documents/", "/home/ys/Documents/", "C:/Users/ys/Downloads/", "/var/log/app/"}
	enMidName   = []string{"report-2026.pdf", "meeting-notes.docx", "budget-q4.xlsx", "screenshot-01.png", "project-plan.md", "release-build.zip", "application.log", "data-export.csv"}

	enLongPrefix = []string{
		"C:/Program Files/Contoso/Application/resources/plugins/",
		"/home/ys/workspace/godesktop/resources/assets/",
		"C:/Users/ys/Backups/2026/archive/snapshots/",
	}
	enLongName = []string{"localization-bundle-release.zip", "application-runtime.log", "screenshot-2026-12-07.png", "project-plan-final-v3.md", "data-export-2026-q4.csv"}

	zhShortPrefix = []string{"", "C:/", "./", "C:/张三/"}
	zhShortName   = []string{"文.txt", "图.png", "表.csv", "稿.doc", "册.pdf", "单.xlsx", "码.go", "乐.mp3"}

	zhMidPrefix = []string{"C:/Users/张三/Documents/", "C:/Users/李四/文档/", "C:/Users/王五/下载/", "/home/zw/文档/", "C:/Users/赵六/桌面/"}
	zhMidName   = []string{"会议纪要.docx", "预算表.xlsx", "产品方案.pdf", "合同扫描件.pdf", "年度总结.docx", "需求说明.md", "数据导出.csv", "系统设置.png", "图片素材.jpg"}

	zhLongPrefix = []string{
		"C:/Users/张三/文档/2026年度/第三季度/",
		"C:/Users/李四/工作/产品方案/客户交付/",
		"C:/Users/王五/下载/归档/合同扫描件/",
		"/home/zw/文档/会议材料/2026年12月/",
	}
	zhLongName = []string{"第三季度财务预算表-初稿.xlsx", "客户交付产品方案-终版.pdf", "会议纪要-2026年12月.docx", "年度数据导出-完整版.csv"}
)

// Corpus 返回 1000 条路径，其中 400 条（40%）含非 ASCII 字符。
// 构成刻意贴近中文用户桌面：短的英文系统文件名多，长的中文描述性文件名多。
func Corpus() []Sample {
	out := make([]Sample, 0, 1000)
	add := func(prefix, name, kind string) {
		truth := prefix + name
		out = append(out, Sample{
			Truth:    truth,
			Kind:     kind,
			NonASCII: !isASCII(truth),
		})
	}

	for i := 0; i < 300; i++ { // 英文短路径
		add(enShortPrefix[i%len(enShortPrefix)], enShortName[i%len(enShortName)], "en-short")
	}
	for i := 0; i < 150; i++ { // 英文中等路径
		add(enMidPrefix[i%len(enMidPrefix)], enMidName[i%len(enMidName)], "en-mid")
	}
	for i := 0; i < 150; i++ { // 英文长路径
		add(enLongPrefix[i%len(enLongPrefix)], enLongName[i%len(enLongName)], "en-long")
	}
	for i := 0; i < 40; i++ { // 中文短路径
		add(zhShortPrefix[i%len(zhShortPrefix)], zhShortName[i%len(zhShortName)], "zh-short")
	}
	for i := 0; i < 160; i++ { // 中文中等路径
		add(zhMidPrefix[i%len(zhMidPrefix)], zhMidName[i%len(zhMidName)], "zh-mid")
	}
	for i := 0; i < 200; i++ { // 中文长路径
		add(zhLongPrefix[i%len(zhLongPrefix)], zhLongName[i%len(zhLongName)], "zh-long")
	}
	return out
}

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}

// Fidelity 返回解码结果对真值的字符保真比例（0..1）。
// 用最长公共子序列对齐，避免旧实现把 1 个汉字展开成多个 '?' 时
// 因长度膨胀而把问题算轻。
func Fidelity(truth, decoded string) float64 {
	t := []rune(truth)
	if len(t) == 0 {
		if decoded == "" {
			return 1
		}
		return 0
	}
	d := []rune(decoded)
	match := lcsLen(t, d)
	return float64(match) / float64(len(t))
}

func lcsLen(a, b []rune) int {
	if len(a) == 0 || len(b) == 0 {
		return 0
	}
	prev := make([]int, len(b)+1)
	cur := make([]int, len(b)+1)
	for i := 1; i <= len(a); i++ {
		for j := 1; j <= len(b); j++ {
			if a[i-1] == b[j-1] {
				cur[j] = prev[j-1] + 1
			} else if prev[j] >= cur[j-1] {
				cur[j] = prev[j]
			} else {
				cur[j] = cur[j-1]
			}
		}
		prev, cur = cur, prev
	}
	return prev[len(b)]
}

// Group 是一类路径的乱码统计。
type Group struct {
	Paths    int     `json:"paths"`
	Garbled  int     `json:"garbled_paths"`
	Ratio    float64 `json:"garbled_path_ratio"`
	CharBase int     `json:"truth_chars"`
	CharLost float64 `json:"garbled_char_ratio"`
}

// Metrics 是一次解码口径在整份语料上的结果。
type Metrics struct {
	Total     Group `json:"total"`
	ASCII     Group `json:"ascii_only_paths"`
	NonASCII  Group `json:"non_ascii_paths"`
	CharMatch int   `json:"matched_truth_chars"`
}

// Measure 按 deliver 取每条样本的交付字节，再过 decode，统计乱码占比。
// decode 必须是该“处理点”的完整入口行为（解码 + 下游处理）。
func Measure(samples []Sample, deliver func(Sample) (string, error), decode func(string) string) (Metrics, error) {
	var m Metrics
	var matchAll, matchASCII, matchNonASCII int
	add := func(g *Group, s Sample, got string, n int) {
		g.Paths++
		g.CharBase += n
		if Fidelity(s.Truth, got) < 1 {
			g.Garbled++
		}
	}
	for _, s := range samples {
		raw, err := deliver(s)
		if err != nil {
			return Metrics{}, fmt.Errorf("交付编码失败 %q: %w", s.Truth, err)
		}
		got := decode(raw)
		n := utf8.RuneCountInString(s.Truth)
		fid := Fidelity(s.Truth, got)
		matched := int(fid * float64(n))
		matchAll += matched
		add(&m.Total, s, got, n)
		if s.NonASCII {
			add(&m.NonASCII, s, got, n)
			matchNonASCII += matched
		} else {
			add(&m.ASCII, s, got, n)
			matchASCII += matched
		}
	}
	m.CharMatch = matchAll
	fillGroup := func(g *Group, matched int) {
		g.Ratio = ratio(g.Garbled, g.Paths)
		g.CharLost = charLost(g.CharBase, matched)
	}
	fillGroup(&m.Total, matchAll)
	fillGroup(&m.ASCII, matchASCII)
	fillGroup(&m.NonASCII, matchNonASCII)
	return m, nil
}

func ratio(n, total int) float64 {
	if total == 0 {
		return 0
	}
	return float64(n) / float64(total)
}

func charLost(base, matched int) float64 {
	if base == 0 {
		return 0
	}
	return float64(base-matched) / float64(base)
}

// Stratum 是按 UTF-8 字节长度分层的构成表。
type Stratum struct {
	Label          string  `json:"label"`
	Paths          int     `json:"paths"`
	NonASCII       int     `json:"non_ascii_paths"`
	NonASCIIShare  float64 `json:"non_ascii_share"`
	Garbled        int     `json:"garbled_paths"`
	GarbledRatio   float64 `json:"garbled_path_ratio"`
	GarbleNonASCII float64 `json:"garbled_ratio_within_non_ascii"`
	GarbleASCII    float64 `json:"garbled_ratio_within_ascii"`
}

var bands = []struct {
	label string
	max   int // UTF-8 字节数上限，最后一档为无穷
}{
	{"≤16 字节（短）", 16},
	{"17–32 字节", 32},
	{"33–48 字节", 48},
	{"49–80 字节", 80},
	{">80 字节（长）", 1 << 30},
}

// Strata 按长度分层，把“路径越长越容易中招”拆成“非 ASCII 占比”与
// “非 ASCII 内部的条件乱码率”。
func Strata(samples []Sample, deliver func(Sample) (string, error), decode func(string) string) ([]Stratum, error) {
	rows := make([]Stratum, len(bands))
	nonASCII := make([]int, len(bands))
	garbledNonASCII := make([]int, len(bands))
	for i := range rows {
		rows[i].Label = bands[i].label
	}
	for _, s := range samples {
		idx := len(bands) - 1
		n := len(s.Truth) // UTF-8 字节数
		for i, b := range bands {
			if n <= b.max {
				idx = i
				break
			}
		}
		raw, err := deliver(s)
		if err != nil {
			return nil, err
		}
		got := decode(raw)
		garbled := Fidelity(s.Truth, got) < 1
		r := &rows[idx]
		r.Paths++
		if s.NonASCII {
			nonASCII[idx]++
			if garbled {
				garbledNonASCII[idx]++
			}
		}
		if garbled {
			r.Garbled++
		}
	}
	for i := range rows {
		r := &rows[i]
		r.NonASCII = nonASCII[i]
		r.NonASCIIShare = ratio(nonASCII[i], r.Paths)
		r.GarbledRatio = ratio(r.Garbled, r.Paths)
		r.GarbleNonASCII = ratio(garbledNonASCII[i], nonASCII[i])
		r.GarbleASCII = ratio(r.Garbled-garbledNonASCII[i], r.Paths-nonASCII[i])
	}
	return rows, nil
}

// Point 是一个需要统一编码的处理点及其两种实现。
type Point struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Boundary string `json:"boundary"`
	Delivery string `json:"delivery"`
	CodePage uint32 `json:"code_page"`
}

// Points 返回交付的处理点集合：拖放入口与打开菜单入口，
// 各自核对 Windows ANSI 与 UTF-8 两种交付字节。
// “改动前”一律是各入口自带逐字节解码；“改动后”调用真实入口函数。
func Points() []Point {
	return []Point{
		{ID: "drop/cp936", Name: "拖放入口", Boundary: "dropzone.ParseRaw", Delivery: "GBK(cp936)", CodePage: 936},
		{ID: "drop/utf8-cp936", Name: "拖放入口（UTF-8 交付、系统 cp936）", Boundary: "dropzone.ParseRaw", Delivery: "UTF-8", CodePage: 936},
		{ID: "drop/utf8", Name: "拖放入口（UTF-8 环境）", Boundary: "dropzone.ParseRaw", Delivery: "UTF-8", CodePage: 65001},
		{ID: "menu/cp936", Name: "打开菜单入口", Boundary: "openmenu.Entry.OpenRaw", Delivery: "GBK(cp936)", CodePage: 936},
		{ID: "menu/utf8-cp936", Name: "打开菜单入口（UTF-8 交付、系统 cp936）", Boundary: "openmenu.Entry.OpenRaw", Delivery: "UTF-8", CodePage: 936},
		{ID: "menu/utf8", Name: "打开菜单入口（UTF-8 环境）", Boundary: "openmenu.Entry.OpenRaw", Delivery: "UTF-8", CodePage: 65001},
	}
}

// Deliver 按编码名选择交付字节。
func Deliver(name string) func(Sample) (string, error) {
	switch name {
	case "GBK(cp936)":
		return func(s Sample) (string, error) { return s.GBK() }
	case "UTF-8":
		return func(s Sample) (string, error) { return s.UTF8(), nil }
	default:
		return nil
	}
}

// Examples 返回三个可读例子：标准中文路径、最短非 ASCII 路径、最长纯 ASCII 路径。
func Examples(samples []Sample) (zh Sample, shortestNonASCII Sample, longestASCII Sample, ok bool) {
	sort.SliceStable(samples, func(i, j int) bool { return len(samples[i].Truth) < len(samples[j].Truth) })
	for _, s := range samples {
		if s.NonASCII && shortestNonASCII.Truth == "" {
			shortestNonASCII = s
		}
	}
	sort.SliceStable(samples, func(i, j int) bool { return len(samples[i].Truth) > len(samples[j].Truth) })
	for _, s := range samples {
		if !s.NonASCII && longestASCII.Truth == "" {
			longestASCII = s
		}
	}
	for _, s := range samples {
		if s.Kind == "zh-mid" && s.Truth == "C:/Users/张三/Documents/会议纪要.docx" {
			zh = s
			break
		}
	}
	return zh, shortestNonASCII, longestASCII, zh.Truth != "" && shortestNonASCII.Truth != "" && longestASCII.Truth != ""
}
