package crashreport

import (
	"strings"
)

// AxisPrecision 描述一个定位轴在脱敏前后的保留情况。
type AxisPrecision struct {
	Axis    string  `json:"axis"`
	Kept    int     `json:"kept"`
	Total   int     `json:"total"`
	KeptPct float64 `json:"kept_pct"`
	Meaning string  `json:"meaning"`
}

// Preservation 是“脱敏有没有抹掉定位线索”的量化核对结果。
type Preservation struct {
	FramesRaw          int             `json:"frames_raw"`
	FramesRedacted     int             `json:"frames_redacted"`
	FrameCountKeptPct  float64         `json:"frame_count_kept_pct"`
	FunctionsKept      int             `json:"functions_kept"`
	LinesKept          int             `json:"lines_kept"`
	CoordinatesKept    int             `json:"coordinates_kept"`
	OffsetsKept        int             `json:"offsets_kept"`
	ModulesRaw         int             `json:"modules_raw"`
	ModulesRedacted    int             `json:"modules_redacted"`
	ModuleVersionsKept int             `json:"module_versions_kept"`
	BuildSHA           string          `json:"build_sha"`
	Axes               []AxisPrecision `json:"axes"`
	// LostIdentityAxes 是按设计移除、且与源码定位无关的维度。
	LostIdentityAxes []string `json:"lost_identity_axes"`
	SourceResolution string   `json:"source_resolution"`
	// SourcePrecisionBefore/After 是源码级定位加权分（文件坐标 0.4 + 行号 0.3 +
	// 函数 0.2 + 模块名/版本 0.1），取值 0-1。
	SourcePrecisionBefore float64 `json:"source_precision_before"`
	SourcePrecisionAfter  float64 `json:"source_precision_after"`
}

// ComputePreservation 逐帧逐模块对比原始与脱敏报告，统计定位要素保留率。
// 两份报告的线程/帧顺序与数量由 Sanitize 保证一致。
func ComputePreservation(raw, red *Report) Preservation {
	p := Preservation{
		BuildSHA:         raw.App.BuildSHA,
		LostIdentityAxes: []string{"操作系统登录用户名", "主机名", "用户主目录绝对前缀", "本机检出目录层级", "设备指纹/内网地址"},
		SourceResolution: "模块相对路径 + 行号 + 函数名 + 构建 SHA/模块版本，可在对应源码提交上唯一定位到行",
	}

	rawFrames := flattenFrames(raw)
	redFrames := flattenFrames(red)
	p.FramesRaw = len(rawFrames)
	p.FramesRedacted = len(redFrames)
	if p.FramesRaw > 0 {
		p.FrameCountKeptPct = 100 * float64(p.FramesRedacted) / float64(p.FramesRaw)
	}

	var sumBefore, sumAfter float64
	for i, rf := range rawFrames {
		if i >= len(redFrames) {
			break
		}
		af := redFrames[i]
		// 轴保留计数（脱敏后仍在且与原值一致）。
		if af.Function != "" && af.Function == rf.Function {
			p.FunctionsKept++
		}
		if af.Line > 0 && af.Line == rf.Line {
			p.LinesKept++
		}
		if af.File != "" {
			p.CoordinatesKept++
		}
		if af.Offset != "" && af.Offset == rf.Offset {
			p.OffsetsKept++
		}
		// 加权定位分：脱敏前所有要素天然齐全；脱敏后逐项核对。
		before := 0.4*coordComplete(rf.File) + 0.3*lineComplete(rf.Line) + 0.2*funcComplete(rf.Function) + 0.1*moduleComplete(rf.Module)
		after := 0.4*coordComplete(af.File) + 0.3*lineComplete(af.Line) + 0.2*funcComplete(af.Function) + 0.1*moduleComplete(af.Module)
		sumBefore += before
		sumAfter += after
	}
	if n := len(rawFrames); n > 0 {
		p.SourcePrecisionBefore = round3(sumBefore / float64(n))
		p.SourcePrecisionAfter = round3(sumAfter / float64(n))
	}

	p.ModulesRaw = len(raw.Modules)
	p.ModulesRedacted = len(red.Modules)
	for i, rm := range raw.Modules {
		if i < len(red.Modules) && red.Modules[i].Name == rm.Name && red.Modules[i].Version == rm.Version && rm.Version != "" {
			p.ModuleVersionsKept++
		}
	}

	p.Axes = []AxisPrecision{
		{Axis: "栈帧数量", Kept: p.FramesRedacted, Total: p.FramesRaw, KeptPct: pct(p.FramesRedacted, p.FramesRaw), Meaning: "崩溃调用链完整，不丢帧"},
		{Axis: "函数名", Kept: p.FunctionsKept, Total: p.FramesRaw, KeptPct: pct(p.FunctionsKept, p.FramesRaw), Meaning: "符号化后的函数/方法全名原样保留"},
		{Axis: "源码行号", Kept: p.LinesKept, Total: p.FramesRaw, KeptPct: pct(p.LinesKept, p.FramesRaw), Meaning: "精确到行，是崩溃定位的主线索"},
		{Axis: "文件坐标", Kept: p.CoordinatesKept, Total: p.FramesRaw, KeptPct: pct(p.CoordinatesKept, p.FramesRaw), Meaning: "绝对路径归一为模块相对/GOROOT/模块缓存坐标，坐标仍可解析"},
		{Axis: "PC 偏移", Kept: p.OffsetsKept, Total: p.FramesRaw, KeptPct: pct(p.OffsetsKept, p.FramesRaw), Meaning: "指令偏移保留，可配合符号表复核"},
		{Axis: "模块名+版本", Kept: p.ModuleVersionsKept, Total: p.ModulesRaw, KeptPct: pct(p.ModuleVersionsKept, p.ModulesRaw), Meaning: "模块版本与构建 SHA 决定对应源码与符号表"},
	}
	return p
}

type flatFrame struct {
	ThreadID int
	Frame    Frame
}

func flattenFrames(r *Report) []Frame {
	var out []Frame
	for _, t := range r.Threads {
		out = append(out, t.Frames...)
	}
	return out
}

func coordComplete(f string) float64 {
	if strings.TrimSpace(f) == "" {
		return 0
	}
	return 1
}
func lineComplete(n int) float64 {
	if n > 0 {
		return 1
	}
	return 0
}
func funcComplete(s string) float64 {
	if strings.TrimSpace(s) != "" {
		return 1
	}
	return 0
}
func moduleComplete(s string) float64 {
	if strings.TrimSpace(s) != "" {
		return 1
	}
	return 0
}
func pct(kept, total int) float64 {
	if total == 0 {
		return 0
	}
	return round2(100 * float64(kept) / float64(total))
}
func round2(v float64) float64 { return float64(int(v*100+0.5)) / 100 }
func round3(v float64) float64 { return float64(int(v*1000+0.5)) / 1000 }
