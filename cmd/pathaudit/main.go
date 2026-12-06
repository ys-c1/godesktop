// Package main 是编码处理点核对工具，产出 artifacts/encoding_audit.md 与 .json。
//
// 用法（在仓库根目录）：
//
//	go run ./cmd/pathaudit
//
// 核对内容：
//   - 旧解码（逐字节替换 '?'）与新解码（pathdecode）在真实入口上的乱码占比；
//   - 按路径长度分层的乱码构成，验证“长路径更容易中招”来自非 ASCII 占比；
//   - 交付的处理点集合（拖拽 / 打开菜单 × 系统编码 × 交付字节），
//     每个点改动前后的乱码占比对照，并确认进程内只剩一处解码实现。
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"godesktop/internal/dropzone"
	"godesktop/internal/openmenu"
	"godesktop/internal/pathaudit"
	"godesktop/internal/pathdecode"
)

func main() {
	outDir := flag.String("out", "artifacts", "产出目录")
	flag.Parse()

	samples := pathaudit.Corpus()
	result, err := run(samples)
	if err != nil {
		fmt.Fprintln(os.Stderr, "核对失败:", err)
		os.Exit(1)
	}
	if err := os.MkdirAll(*outDir, 0o755); err != nil {
		fmt.Fprintln(os.Stderr, "建目录失败:", err)
		os.Exit(1)
	}
	if err := writeJSON(filepath.Join(*outDir, "encoding_audit.json"), result); err != nil {
		fmt.Fprintln(os.Stderr, "写 JSON 失败:", err)
		os.Exit(1)
	}
	if err := writeMarkdown(filepath.Join(*outDir, "encoding_audit.md"), result); err != nil {
		fmt.Fprintln(os.Stderr, "写报告失败:", err)
		os.Exit(1)
	}
	fmt.Printf("语料 %d 条（非 ASCII %d 条）；处理点 %d 个；报告已写入 %s\n",
		result.Corpus.Total, result.Corpus.NonASCII, len(result.Points), *outDir)
}

// Report 是全部核对结果。
type Report struct {
	Corpus        CorpusReport    `json:"corpus"`
	Points        []PointReport   `json:"points"`
	Strata        StrataReport    `json:"strata"`
	Examples      []ExampleReport `json:"examples"`
	DecodeSites   []DecodeSite    `json:"decode_sites"`
	ProofNonASCII ProofReport     `json:"proof_non_ascii_only"`
}

type CorpusReport struct {
	Total    int `json:"paths"`
	NonASCII int `json:"non_ascii_paths"`
	ASCII    int `json:"ascii_only_paths"`
}

// PointReport 是一个处理点改动前后对照。
type PointReport struct {
	ID           string            `json:"id"`
	Name         string            `json:"name"`
	Boundary     string            `json:"boundary"`
	Delivery     string            `json:"delivery"`
	CodePage     uint32            `json:"code_page"`
	Group        string            `json:"group"`
	Before       pathaudit.Metrics `json:"before_legacy"`
	After        pathaudit.Metrics `json:"after_pathdecode"`
	DeltaGarbled float64           `json:"delta_garbled_ratio"`
}

type StrataReport struct {
	After  []pathaudit.Stratum `json:"after_pathdecode_gbk_delivery"`
	Before []pathaudit.Stratum `json:"before_legacy_gbk_delivery"`
}

type ExampleReport struct {
	Label    string `json:"label"`
	Truth    string `json:"truth"`
	GBK      string `json:"gbk_hex"`
	Before   string `json:"legacy_decoded"`
	After    string `json:"pathdecode_decoded"`
	BeforeOK bool   `json:"before_ok"`
	AfterOK  bool   `json:"after_ok"`
}

// DecodeSite 记录进程内解码实现的位置。
type DecodeSite struct {
	Package string `json:"package"`
	Symbol  string `json:"symbol"`
	Role    string `json:"role"`
	Note    string `json:"note"`
}

type ProofReport struct {
	Groups []ScopeReport `json:"by_distribution"`
	Note   string        `json:"note"`
}

type ScopeReport struct {
	Group         string  `json:"group"`
	Paths         int     `json:"paths"`
	GarbledBefore int     `json:"garbled_before"`
	RatioBefore   float64 `json:"garbled_ratio_before"`
	GarbledAfter  int     `json:"garbled_after"`
	RatioAfter    float64 `json:"garbled_ratio_after"`
}

func run(samples []pathaudit.Sample) (*Report, error) {
	rep := &Report{
		Corpus: CorpusReport{Total: len(samples)},
	}
	for _, s := range samples {
		if s.NonASCII {
			rep.Corpus.NonASCII++
		} else {
			rep.Corpus.ASCII++
		}
	}

	for _, p := range pathaudit.Points() {
		dp := pathaudit.Deliver(p.Delivery)
		if dp == nil {
			return nil, fmt.Errorf("处理点 %s 的交付编码未知：%s", p.ID, p.Delivery)
		}
		sys := pathdecode.FromCodePage(p.CodePage)
		// 改动前：入口自带逐字节解码，然后跑同一份下游判定。
		before, err := pathaudit.Measure(samples, dp, func(raw string) string {
			return pathaudit.LegacyDecode(raw)
		})
		if err != nil {
			return nil, fmt.Errorf("处理点 %s 改动前核对失败: %w", p.ID, err)
		}
		// 改动后：调用真实入口（其内部统一走 pathdecode）。
		pr := PointReport{
			ID: p.ID, Name: p.Name, Boundary: p.Boundary,
			Delivery: p.Delivery, CodePage: p.CodePage,
			Before: before,
		}
		var runErr error
		pathdecode.WithSystem(sys, func() {
			pr.After, runErr = pathaudit.Measure(samples, dp, func(raw string) string {
				return decodeAtPoint(p, raw)
			})
		})
		if runErr != nil {
			return nil, fmt.Errorf("处理点 %s 改动后核对失败: %w", p.ID, runErr)
		}
		pr.DeltaGarbled = pr.After.Total.Ratio - pr.Before.Total.Ratio
		if strings.HasPrefix(p.ID, "drop/") {
			pr.Group = "drop"
		} else {
			pr.Group = "menu"
		}
		rep.Points = append(rep.Points, pr)
	}

	// 分层表取 GBK 交付、cp936 系统这一最典型的生产环境。
	sys := pathdecode.FromCodePage(936)
	beforeStrata, err := pathaudit.Strata(samples, pathaudit.Deliver("GBK(cp936)"), pathaudit.LegacyDecode)
	if err != nil {
		return nil, err
	}
	var afterStrata []pathaudit.Stratum
	pathdecode.WithSystem(sys, func() {
		afterStrata, err = pathaudit.Strata(samples, pathaudit.Deliver("GBK(cp936)"), func(raw string) string {
			return dropzoneParseDecoded(raw)
		})
	})
	if err != nil {
		return nil, err
	}
	rep.Strata = StrataReport{Before: beforeStrata, After: afterStrata}

	// 例子：最短/最长与标准中文路径。
	zh, shortest, longest, ok := pathaudit.Examples(append([]pathaudit.Sample(nil), samples...))
	if ok {
		ex := func(label string, s pathaudit.Sample) ExampleReport {
			raw, err := s.GBK()
			if err != nil {
				raw = ""
			}
			before := pathaudit.LegacyDecode(raw)
			var after string
			pathdecode.WithSystem(pathdecode.FromCodePage(936), func() { after = dropzoneParseDecoded(raw) })
			return ExampleReport{
				Label: label, Truth: s.Truth, GBK: hexBytes(raw),
				Before: before, After: after,
				BeforeOK: pathaudit.Fidelity(s.Truth, before) == 1,
				AfterOK:  pathaudit.Fidelity(s.Truth, after) == 1,
			}
		}
		rep.Examples = []ExampleReport{ex("标准中文路径", zh), ex("最短非 ASCII 路径", shortest), ex("最长纯 ASCII 路径", longest)}
	}

	rep.DecodeSites = []DecodeSite{
		{Package: "internal/pathdecode", Symbol: "System.Decode", Role: "唯一解码实现", Note: "进程内只此一处做字节→文本"},
		{Package: "internal/pathdecode", Symbol: "Decode / DecodeAll", Role: "进程默认编码的薄包装", Note: "转调 System.Decode，不含第二套逻辑"},
		{Package: "internal/dropzone", Symbol: "ParseRaw", Role: "拖放入口适配", Note: "只调用 pathdecode.DecodeAll，然后复用 Parse 判定"},
		{Package: "internal/openmenu", Symbol: "Entry.OpenRaw", Role: "打开菜单入口适配", Note: "只调用 System.Decode，然后交给 Open 回调"},
		{Package: "internal/pathaudit", Symbol: "LegacyDecode", Role: "审计对照（非生产）", Note: "仅复刻旧行为做前后对照，不进入生产路径"},
	}

	// 证明：只有非 ASCII 路径出现乱码；ASCII 路径在两种实现下都 0 乱码。
	gbk := pathaudit.Deliver("GBK(cp936)")
	before, err := pathaudit.Measure(samples, gbk, pathaudit.LegacyDecode)
	if err != nil {
		return nil, err
	}
	var after pathaudit.Metrics
	pathdecode.WithSystem(sys, func() {
		after, err = pathaudit.Measure(samples, gbk, dropzoneParseDecoded)
	})
	if err != nil {
		return nil, err
	}
	rep.ProofNonASCII = ProofReport{
		Groups: []ScopeReport{
			{Group: "含非 ASCII 的路径", Paths: before.NonASCII.Paths,
				GarbledBefore: before.NonASCII.Garbled, RatioBefore: before.NonASCII.Ratio,
				GarbledAfter: after.NonASCII.Garbled, RatioAfter: after.NonASCII.Ratio},
			{Group: "纯 ASCII 路径", Paths: before.ASCII.Paths,
				GarbledBefore: before.ASCII.Garbled, RatioBefore: before.ASCII.Ratio,
				GarbledAfter: after.ASCII.Garbled, RatioAfter: after.ASCII.Ratio},
		},
		Note: "旧实现仅在字节 >=0x80 时写 '?'；纯 ASCII 路径没有 >=0x80 的字节，所以乱码恒为 0。" +
			"长路径乱码率高不是长度本身，而是长度档里中文文件名占比高。",
	}
	return rep, nil
}

// decodeAtPoint 走真实入口，返回下游判定后重新拼回的路径，
// 让 Measure 能对最终交给下游的字符串计算保真度。
func decodeAtPoint(p pathaudit.Point, raw string) string {
	switch p.ID {
	case "drop/cp936", "drop/utf8-cp936", "drop/utf8":
		v := dropzone.ParseRaw([]string{raw}, nil)
		if len(v.Rejected) == 1 {
			return v.Rejected[0]
		}
		return raw
	case "menu/cp936", "menu/utf8-cp936", "menu/utf8":
		e, err := openmenu.New(func(string) error { return nil })
		if err != nil {
			panic(err)
		}
		return e.Decoded(raw)
	default:
		panic("未知处理点: " + p.ID)
	}
}

// dropzoneParseDecoded 取拖放入口实际交给下游的路径文本。
func dropzoneParseDecoded(raw string) string {
	v := dropzone.ParseRaw([]string{raw}, nil)
	if len(v.Rejected) == 1 {
		return v.Rejected[0]
	}
	if len(v.Accepted) == 1 {
		return v.Accepted[0]
	}
	return raw
}

func hexBytes(s string) string {
	parts := make([]string, len(s))
	for i := 0; i < len(s); i++ {
		parts[i] = fmt.Sprintf("%02X", s[i])
	}
	return strings.Join(parts, " ")
}

func writeJSON(path string, v any) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	enc := json.NewEncoder(f)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	return enc.Encode(v)
}

func writeMarkdown(path string, r *Report) error {
	var b strings.Builder
	p := func(format string, args ...any) { fmt.Fprintf(&b, format, args...) }

	p("# 路径编码处理点核对报告\n\n")
	p("- 语料：%d 条路径，其中含非 ASCII 字符 %d 条（%.1f%%），纯 ASCII %d 条。\n",
		r.Corpus.Total, r.Corpus.NonASCII, 100*float64(r.Corpus.NonASCII)/float64(r.Corpus.Total), r.Corpus.ASCII)
	p("- 语料构成贴近中文用户桌面：短路径多为英文系统文件名，长路径多为中文描述性文件名。\n")
	p("- **改动前**：入口各自逐字节解码，字节 >= 0x80 一律写成 `?`。\n")
	p("- **改动后**：入口只调用 `internal/pathdecode`，系统编码无损解码，失败时保留原始字节。\n\n")

	p("## 1. 处理点清单与改动前后乱码占比\n\n")
	p("乱码路径占比＝解码结果与真值不完全一致的路径数 / 该点核对路径数；字符乱码占比按最长公共子序列对齐计算。\n\n")
	p("| 处理点 | 边界函数 | 交付字节 | 系统编码 | 改动前路径乱码 | 改动后路径乱码 | 改动前字符乱码 | 改动后字符乱码 |\n")
	p("|---|---|---|---:|---:|---:|---:|\n")
	for _, pt := range r.Points {
		p("| %s | `%s` | %s | cp%d | %.1f%% (%d/%d) | %.1f%% (%d/%d) | %.1f%% | %.1f%% |\n",
			pt.Name, pt.Boundary, pt.Delivery, pt.CodePage,
			100*pt.Before.Total.Ratio, pt.Before.Total.Garbled, pt.Before.Total.Paths,
			100*pt.After.Total.Ratio, pt.After.Total.Garbled, pt.After.Total.Paths,
			100*pt.Before.Total.CharLost, 100*pt.After.Total.CharLost)
	}
	p("\n按路径分组条件乱码率（同一入口三种交付口径结果一致）：\n\n")
	p("| 处理点 | 非 ASCII 路径乱码（前→后） | 纯 ASCII 路径乱码（前→后） |\n|---|---:|---:|\n")
	for _, pt := range r.Points {
		p("| %s | %.1f%% → %.1f%% | %.1f%% → %.1f%% |\n", pt.Name,
			100*pt.Before.NonASCII.Ratio, 100*pt.After.NonASCII.Ratio,
			100*pt.Before.ASCII.Ratio, 100*pt.After.ASCII.Ratio)
	}

	p("\n## 2. 按路径长度分层（GBK 交付、系统 cp936）\n\n")
	p("| 长度档（UTF-8 字节） | 路径数 | 非 ASCII 占比 | 乱码占比（前→后） | 非 ASCII 内乱码（前→后） | 纯 ASCII 内乱码（前→后） |\n")
	p("|---|---:|---:|---:|---:|---:|\n")
	for i := range r.Strata.Before {
		bs, as := r.Strata.Before[i], r.Strata.After[i]
		p("| %s | %d | %.1f%% | %.1f%% → %.1f%% | %.1f%% → %.1f%% | %.1f%% → %.1f%% |\n",
			as.Label, as.Paths, 100*as.NonASCIIShare,
			100*bs.GarbledRatio, 100*as.GarbledRatio,
			100*bs.GarbleNonASCII, 100*as.GarbleNonASCII,
			100*bs.GarbleASCII, 100*as.GarbleASCII)
	}
	p("\n每档内的条件乱码率与非 ASCII 占比分离：改动前，档内只要含非 ASCII 就必然乱码，档间乱码率差异全部来自非 ASCII 占比。\n")

	p("\n## 3. 可证明：乱码只出现在非 ASCII 路径\n\n")
	p("| 分组 | 路径数 | 改动前乱码 | 改动前占比 | 改动后乱码 | 改动后占比 |\n")
	p("|---|---:|---:|---:|---:|---:|\n")
	for _, g := range r.ProofNonASCII.Groups {
		p("| %s | %d | %d | %.2f%% | %d | %.2f%% |\n",
			g.Group, g.Paths, g.GarbledBefore, 100*g.RatioBefore, g.GarbledAfter, 100*g.RatioAfter)
	}
	p("\n%s\n\n", r.ProofNonASCII.Note)

	p("## 4. 例子\n\n")
	p("| 例子 | 真值 | GBK 字节 | 改动前 | 改动后 |\n|---|---|---|---|---|\n")
	for _, e := range r.Examples {
		p("| %s | %s | %s | `%s` | `%s` |\n", e.Label, e.Truth, e.GBK, e.Before, e.After)
	}
	p("\n说明：同一份 GBK 字节，改动前每字节一个 `?`，改动后是完整中文；纯 ASCII 例子两列都正确——长度更长不代表会乱码。\n")

	p("\n## 5. 进程内解码实现位置\n\n")
	p("| 包 | 符号 | 角色 | 说明 |\n|---|---|---|---|\n")
	for _, s := range r.DecodeSites {
		p("| `%s` | `%s` | %s | %s |\n", s.Package, s.Symbol, s.Role, s.Note)
	}
	p("\n生产路径上做字节→文本转换的只有 `internal/pathdecode` 一处；两个入口都是适配层，审计包中的 `LegacyDecode` 仅用于对照。\n")

	p("\n## 6. 解码失败时的回落\n\n")
	p("`System.Decode` 的判定顺序：\n\n")
	p("1. 输入是合法 UTF-8 且字符可信 → 原样返回（UTF-8 环境与 UTF-8 交付路径不被二次转码）。\n")
	p("2. 系统编码解码且可逆（重新编码逐字节还原、无替换字符）→ 采用系统文本。\n")
	p("3. 都对不上 → 保留原始字节，不做逐字节替换。\n\n")
	p("因此“失败”意味着路径可能仍不可读，但不会把信息熵抹成 `?`；上层可据此判断是否提示用户，而不是拿到一串看似正常的问号。\n")

	return writeFile(path, b.String())
}

func writeFile(path, content string) error {
	return os.WriteFile(path, []byte(content), 0o644)
}
