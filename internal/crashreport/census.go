package crashreport

import (
	"encoding/csv"
	"io"
	"strconv"
	"strings"
)

// CensusRow 是“脱敏字段台账”中的一行：转储里一个需要做脱敏决策的字段项。
// 台账口径：报告的每个标量叶子都入账；栈帧只把 file 坐标入账为待脱敏字段，
// 帧内 function/line/offset/module 等是必须保留的定位要素，不在此重复计数
// （它们的保留率在 Preservation 中逐帧核对）。
type CensusRow struct {
	No        int    `json:"no"`
	Section   string `json:"section"`
	Ref       string `json:"ref"`
	Field     string `json:"field"`
	Class     Class  `json:"class"`
	Sensitive bool   `json:"sensitive"`
	Raw       string `json:"raw"`
	Redacted  string `json:"redacted"`
	Policy    string `json:"policy"`
	KeepClue  string `json:"keep_clue,omitempty"`
}

// Census 是字段台账汇总。
type Census struct {
	Total     int           `json:"total"`
	Sensitive int           `json:"sensitive"`
	Ratio     float64       `json:"ratio"`
	ByClass   map[Class]int `json:"by_class"`
	Rows      []CensusRow   `json:"rows"`
	Headline  string        `json:"headline"`
}

// frameSiblingKeys 是栈帧里作为定位线索保留、不进入待脱敏台账的子字段。
var frameSiblingKeys = map[string]bool{
	"index": true, "function": true, "package": true, "line": true,
	"offset": true, "module": true, "in_app": true,
}

// BuildCensus 从原始/脱敏两份报告投影出字段台账。行数与敏感数全部由代码计算。
func BuildCensus(raw, red *Report) *Census {
	redByRef := map[string]string{}
	for _, e := range WalkFields(red) {
		redByRef[e.Ref] = e.Value
	}

	var rows []CensusRow
	sectionOf := func(ref string) string {
		switch {
		case strings.HasPrefix(ref, "app."):
			return "应用与版本"
		case strings.HasPrefix(ref, "device."):
			return "设备与用户"
		case strings.HasPrefix(ref, "paths."):
			return "本机路径集合"
		case strings.HasPrefix(ref, "env."):
			return "环境变量"
		case strings.HasPrefix(ref, "exception."):
			return "异常信息"
		case strings.HasPrefix(ref, "window."):
			return "窗口与截图"
		case strings.HasPrefix(ref, "breadcrumbs["):
			return "崩溃前留痕"
		case strings.HasPrefix(ref, "modules["):
			return "加载模块"
		case strings.HasPrefix(ref, "threads["):
			return "线程与栈帧"
		case strings.HasPrefix(ref, "tags."):
			return "标签"
		default:
			return "报告元信息"
		}
	}
	policyFor := func(e FieldEntry) string {
		switch e.Class {
		case ClassSecret:
			return "值整体替换为 <REDACTED>"
		case ClassIdentity:
			return "替换为 <USER>"
		case ClassHost:
			return "替换为 <HOST>"
		case ClassContact:
			return "替换为 <EMAIL>"
		case ClassNetwork:
			return "替换为 <IP>"
		case ClassDeviceID:
			return "加盐假名 u_<hash10>"
		case ClassPath:
			if e.Key == "file" {
				return "绝对路径归一为模块相对/GOROOT/模块缓存坐标"
			}
			if e.Key == "title" {
				return "标题路径只保留文件基名"
			}
			return "用户前缀折叠为 <HOME>，项目根替换为 <MODULE_ROOT>"
		default:
			return "不脱敏，作为定位/遥测信息保留"
		}
	}
	keepFor := func(ref string, e FieldEntry) string {
		if strings.Contains(ref, ".frames[") && e.Key == "file" {
			return "与同帧 function/line/module 共同构成源码定位坐标"
		}
		if strings.HasPrefix(ref, "modules[") {
			return "模块名/版本/调试 ID 用于符号化"
		}
		if strings.HasPrefix(ref, "app.build_sha") || e.Key == "version" || e.Key == "go_version" {
			return "锁定源码提交与工具链"
		}
		return ""
	}

	for _, e := range WalkFields(raw) {
		// 栈帧只保留 file 入账；其余定位子字段由 Preservation 核对。
		if strings.Contains(e.Ref, ".frames[") && frameSiblingKeys[e.Key] {
			continue
		}
		row := CensusRow{
			Section:   sectionOf(e.Ref),
			Ref:       e.Ref,
			Field:     e.Key,
			Class:     e.Class,
			Sensitive: e.Sensitive,
			Raw:       e.Value,
			Redacted:  redByRef[e.Ref],
			Policy:    policyFor(e),
			KeepClue:  keepFor(e.Ref, e),
		}
		rows = append(rows, row)
	}

	// 追加一行台账级的栈帧定位核对项（非敏感），把“保留栈帧与模块版本”
	// 作为显式验收字段计入台账。
	pres := ComputePreservation(raw, red)
	rows = append(rows, CensusRow{
		Section:   "线程与栈帧",
		Ref:       "stack.frame_preservation",
		Field:     "栈帧与模块定位要素核对",
		Class:     ClassLocalization,
		Sensitive: false,
		Raw:       joinClues(raw),
		Redacted: "帧 " + itoa(pres.FramesRedacted) + "/" + itoa(pres.FramesRaw) +
			"、函数 " + itoa(pres.FunctionsKept) + "/" + itoa(pres.FramesRaw) +
			"、行号 " + itoa(pres.LinesKept) + "/" + itoa(pres.FramesRaw) +
			"、模块版本 " + itoa(pres.ModuleVersionsKept) + "/" + itoa(pres.ModulesRaw),
		Policy:   "不脱敏；预览闸门逐帧校验完整",
		KeepClue: "源码级定位加权分 " + formatFloat(pres.SourcePrecisionBefore) + " -> " + formatFloat(pres.SourcePrecisionAfter),
	})

	c := &Census{Rows: rows, ByClass: map[Class]int{}}
	for i := range rows {
		rows[i].No = i + 1
		c.ByClass[rows[i].Class]++
		if rows[i].Sensitive {
			c.Sensitive++
		}
	}
	c.Total = len(rows)
	if c.Total > 0 {
		c.Ratio = round4(float64(c.Sensitive) / float64(c.Total))
	}
	c.Headline = "字段台账 " + itoa(c.Total) + " 项，其中敏感字段 " + itoa(c.Sensitive) +
		" 项，占比 " + percent(c.Ratio)
	return c
}

func joinClues(r *Report) string {
	var b strings.Builder
	for ti, t := range r.Threads {
		for _, f := range t.Frames {
			if b.Len() > 0 {
				b.WriteString("; ")
			}
			b.WriteString("t" + itoa(ti) + " " + f.Function + " @" + f.File + ":" + itoa(f.Line))
		}
	}
	return b.String()
}

func round4(v float64) float64 { return float64(int(v*10000+0.5)) / 10000 }

func formatFloat(v float64) string {
	return strconv.FormatFloat(v, 'f', 3, 64)
}

func percent(r float64) string {
	s := strconv.FormatFloat(r*100, 'f', 1, 64)
	return s + "%"
}

// WriteCSV 把台账写成 CSV，便于人工逐字段核对。
func (c *Census) WriteCSV(w io.Writer) error {
	cw := csv.NewWriter(w)
	header := []string{"no", "section", "ref", "field", "class", "sensitive", "raw", "redacted", "policy", "keep_clue"}
	if err := cw.Write(header); err != nil {
		return err
	}
	for _, r := range c.Rows {
		if err := cw.Write([]string{
			strconv.Itoa(r.No), r.Section, r.Ref, r.Field, string(r.Class),
			strconv.FormatBool(r.Sensitive), r.Raw, r.Redacted, r.Policy, r.KeepClue,
		}); err != nil {
			return err
		}
	}
	cw.Flush()
	return cw.Error()
}
