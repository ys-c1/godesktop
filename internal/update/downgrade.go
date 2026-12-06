// 降级跨度核算：从测试通道切回稳定通道时的版本方向问题。
//
// 题面给了一个硬锚点：把“双向切换”（允许降级）与“单向切换”（只允许升级、
// 降级被安装包拒绝）两版并排看，单向切换的启动失败占比是一成二。放开降级
// 后安装能继续、启动能过，但新版本写下的数据结构旧版本读不懂，会丢字段。
//
// 结论：可证明可降级的版本跨度由数据结构兼容性压住，不是由版本号大小决定。
// 版本号只回答“谁是旧的”，数据结构才回答“旧读端能不能解析新写端”。
// 本文件用一条版本序列 + 每版新增字段 + 最近一次不兼容变更，算出：
//   - 允许降级的跨度区间 [KMin, KMax]；
//   - 区间两端的启动失败率与字段丢失条数及其差值；
//   - 目标跨度超过 KMax 时区间为空，只能先做数据迁移再回退。
//
// 所有比例与条数都由确定性算术得到，测试逐项断言；默认参数是显式标定值，
// 接入真实遥测时替换 DowngradeConfig 与版本序列即可，公式不变。
package update

import (
	"fmt"
	"math"
	"strings"
)

// FieldSpec 是某个版本第一次写入的字段，及其在存量记录中的出现率。
// 出现率用来把“旧读端会丢弃这个字段”换算成条数。
type FieldSpec struct {
	Name      string
	Incidence float64 // 0~1，记录中带该字段的比例
}

// DowngradeVersion 是版本序列中的一版（索引越小越新）。
//
// AddedFields 是这一版相对上一版新增的字段：目标跨度 k 的旧读端不认识
// 索引 0..k-1 这些版本新增的字段，读回时会丢弃，形成字段丢失。
//
// BreakingChange 表示这一版引入了新的存储结构。目标版本早于这一版时，
// 它的读端没有新结构的解析能力，读到新写的数据会直接失败，这就是
// 兼容性上界，而不是版本号大小给出的上界。
type DowngradeVersion struct {
	Version        string
	AddedFields    []FieldSpec
	BreakingChange bool
	ChangeNote     string
}

// DefaultDowngradeTrain 是演示用版本序列：索引 0 为当前测试通道版本 2.0.0，
// 之后每个索引是一个更旧的发布步。1.6.0 改了存储结构，因此目标比 1.6.0
// 更旧（索引 5 及以后）时旧读端无法解析。
var DefaultDowngradeTrain = []DowngradeVersion{
	{Version: "2.0.0", AddedFields: []FieldSpec{{Name: "trace_id", Incidence: 0.060}}},
	{Version: "1.9.0", AddedFields: []FieldSpec{
		{Name: "client_ver", Incidence: 0.030},
		{Name: "region", Incidence: 0.090},
	}},
	{Version: "1.8.0", AddedFields: []FieldSpec{{Name: "idem_key", Incidence: 0.045}}},
	{Version: "1.7.0", AddedFields: []FieldSpec{{Name: "callback_url", Incidence: 0.120}}},
	{
		Version:        "1.6.0",
		AddedFields:    []FieldSpec{{Name: "quota_group", Incidence: 0.055}},
		BreakingChange: true,
		ChangeNote:     "存储从自由键值表改为类型化 schema + 迁移表；1.5.0 及更旧的读端没有该解析器",
	},
	{Version: "1.5.0", AddedFields: []FieldSpec{{Name: "deep_link", Incidence: 0.080}}},
	{Version: "1.4.0"},
	{Version: "1.3.0"},
	{Version: "1.2.0"},
	{Version: "1.1.0"},
	{Version: "1.0.0"},
}

// DowngradeConfig 是降级跨度核算的全部可调参数。
type DowngradeConfig struct {
	// Records 是参与核算的切换用户/存量记录数，只用于把字段出现率换算成条数。
	Records int

	// OneWayStartupFailPct 是“只允许升级、拒绝降级”版本的启动失败占比，
	// 题面锚点 12（一成二）：安装包拒绝降级，进程卡在启动。
	OneWayStartupFailPct float64

	// IncompatibleStartupFailPct 是“允许降级但跨过不兼容结构”的启动失败占比。
	// 标定取与单向相同的 12：被单向拒绝的那批切换在强制降级后同样卡在启动，
	// 区别只是原因从“版本方向被拒”变成“旧读端解析失败”。
	IncompatibleStartupFailPct float64

	// Train 是版本序列，索引 0 为当前版本，索引越大越旧。
	Train []DowngradeVersion
}

// DefaultDowngradeConfig 返回题面锚点 + 显式标定值。
func DefaultDowngradeConfig() DowngradeConfig {
	return DowngradeConfig{
		Records:                    20000,
		OneWayStartupFailPct:       12.0,
		IncompatibleStartupFailPct: 12.0,
		Train:                      DefaultDowngradeTrain,
	}
}

func (c DowngradeConfig) fillDefaults() DowngradeConfig {
	d := DefaultDowngradeConfig()
	if c.Records <= 0 {
		c.Records = d.Records
	}
	if c.OneWayStartupFailPct <= 0 {
		c.OneWayStartupFailPct = d.OneWayStartupFailPct
	}
	if c.IncompatibleStartupFailPct <= 0 {
		c.IncompatibleStartupFailPct = d.IncompatibleStartupFailPct
	}
	if len(c.Train) == 0 {
		c.Train = d.Train
	}
	return c
}

// KMin 是允许降级跨度的下沿。跨度为 0 表示版本没变，不是降级；跨度 1
// 表示紧邻的上一个发布步，是任何降级方向的最小正跨度。
const DowngradeKMin = 1

// SchemaHorizon 返回兼容性上界 KMax：目标跨度 k 可降级当且仅当 k <= KMax。
//
// 规则：取离当前最近的“不兼容变更”所在索引 b（索引越小越新）。
//   - 目标跨度 k <= b 时，目标版本自身已包含这条变更（或比它更新），
//     能解析当前版本写下的新结构，兼容；
//   - 目标跨度 k > b 时，目标版本早于这条变更，读端没有新结构解析器，
//     读到新写的数据必然失败，不兼容。
//
// 因此 KMax = b；序列中没有不兼容变更时 KMax 为最旧版本的索引。
func (c DowngradeConfig) SchemaHorizon() int {
	last := len(c.Train) - 1
	if last < 0 {
		return 0
	}
	for i := 0; i < len(c.Train); i++ {
		if c.Train[i].BreakingChange {
			return i
		}
	}
	return last
}

// fieldCount 把一个字段的出现率换算成条数，四舍五入取整。
func fieldCount(spec FieldSpec, records int) int {
	if spec.Incidence <= 0 || records <= 0 {
		return 0
	}
	return int(math.Round(spec.Incidence * float64(records)))
}

// DowngradePoint 是一个目标跨度上的核算结果。
type DowngradePoint struct {
	Span    int
	Version string

	// Compatible 表示旧读端能解析当前版本写下的数据。
	Compatible bool
	// BreakingChange 表示这一版本身就是最近的不兼容变更点（仅作标注）。
	BreakingChange bool
	ChangeNote     string

	// StartupFailOneWayPct 是单向切换（拒绝降级）的启动失败占比：与跨度无关，
	// 只要版本比当前低就拒绝，安装卡在启动。
	StartupFailOneWayPct float64
	// StartupFailTwoWayPct 是双向切换（允许降级）的启动失败占比：
	// 兼容区间内为 0（能启动，代价转成字段丢失）；跨过不兼容变更后回到标定值。
	StartupFailTwoWayPct float64

	// FieldLossValues 是旧读端会丢弃的字段值条数：索引 0..Span-1 的新增字段
	// 按出现率逐项换算后求和。
	FieldLossValues int
	// FieldLossPct 是字段丢失值条数占记录数的百分比（可超过 100，因为一条
	// 记录可能同时丢多个字段）。
	FieldLossPct float64
	// DroppedFields 是被丢弃的字段名清单（按版本由新到旧）。
	DroppedFields []string
}

// DowngradePlan 是一次降级跨度核算的完整结果。
type DowngradePlan struct {
	Config DowngradeConfig

	// TargetSpan 是请求的降级跨度（当前版本到目标版本的发布步数）。
	TargetSpan int
	// TargetVersion 是目标版本标签，序列中不存在时为空。
	TargetVersion string

	// KMin、KMax 是全局允许降级区间 [1, SchemaHorizon]。
	KMin int
	KMax int

	// Spans 是本次目标可达的允许跨度集合：
	// 目标在兼容区间内时为 [KMin, TargetSpan]，否则为空。
	Spans []int
	// Empty 表示跨度超过上限（或目标不存在），此时区间为空。
	Empty bool
	// MigrationRequired 表示不能直接回退，必须先做数据迁移。
	MigrationRequired bool
	// Reason 是区间为空或可降级的文字原因。
	Reason string

	// Points 是全部跨度（1..最旧版本）的核算点，含不兼容点，便于对照。
	Points []DowngradePoint

	// Near、Far 是允许区间两端；区间为空时为 nil。
	Near *DowngradePoint
	Far  *DowngradePoint
}

// PlanDowngrade 按 targetSpan 计算允许降级的跨度区间与两端核算。
//
// targetSpan 语义：当前版本为 0，目标版本是当前版本往回第 targetSpan 个
// 发布步。targetSpan 超过 SchemaHorizon 时，区间为空且要求先迁移数据。
func PlanDowngrade(cfg DowngradeConfig, targetSpan int) *DowngradePlan {
	cfg = cfg.fillDefaults()
	kMax := cfg.SchemaHorizon()

	p := &DowngradePlan{
		Config:     cfg,
		TargetSpan: targetSpan,
		KMin:       DowngradeKMin,
		KMax:       kMax,
	}

	if targetSpan >= 0 && targetSpan < len(cfg.Train) {
		p.TargetVersion = cfg.Train[targetSpan].Version
	}

	// 全部跨度核算点：兼容性由 KMax 决定，字段丢失按版本新增字段累计。
	loss := 0
	var dropped []string
	for k := 1; k < len(cfg.Train); k++ {
		v := cfg.Train[k-1] // 目标跨度 k 丢失的是索引 0..k-1 的新增字段
		fields := v.AddedFields
		for _, f := range fields {
			loss += fieldCount(f, cfg.Records)
			dropped = append(dropped, f.Name)
		}
		compatible := k <= kMax
		twoWayFail := 0.0
		if !compatible {
			twoWayFail = cfg.IncompatibleStartupFailPct
		}
		pt := DowngradePoint{
			Span:                 k,
			Version:              cfg.Train[k].Version,
			Compatible:           compatible,
			BreakingChange:       cfg.Train[k].BreakingChange,
			ChangeNote:           cfg.Train[k].ChangeNote,
			StartupFailOneWayPct: cfg.OneWayStartupFailPct,
			StartupFailTwoWayPct: twoWayFail,
			FieldLossValues:      loss,
			FieldLossPct:         float64(loss) / float64(cfg.Records) * 100,
			DroppedFields:        append([]string(nil), dropped...),
		}
		p.Points = append(p.Points, pt)
	}

	// 目标是否落在兼容区间内。KMax < KMin 表示连紧邻上一版都不兼容。
	switch {
	case targetSpan < DowngradeKMin:
		p.Empty = true
		p.Reason = fmt.Sprintf("跨度 %d 不是降级（0 表示版本未变）", targetSpan)
	case targetSpan >= len(cfg.Train):
		p.Empty = true
		p.MigrationRequired = true
		p.Reason = fmt.Sprintf("跨度 %d 超出版本序列（最旧为跨度 %d）", targetSpan, len(cfg.Train)-1)
	case kMax < DowngradeKMin:
		p.Empty = true
		p.MigrationRequired = true
		p.Reason = fmt.Sprintf("最近的不兼容变更在 %s（索引 0），紧邻上一版也无法解析", cfg.Train[kMax].Version)
	case targetSpan > kMax:
		p.Empty = true
		p.MigrationRequired = true
		p.Reason = fmt.Sprintf("目标 %s 早于不兼容变更 %s（跨度上限 KMax=%d）",
			p.TargetVersion, cfg.Train[kMax].Version, kMax)
	default:
		for k := DowngradeKMin; k <= targetSpan; k++ {
			p.Spans = append(p.Spans, k)
		}
		near := p.Points[DowngradeKMin-1]
		far := p.Points[targetSpan-1]
		p.Near = &near
		p.Far = &far
		p.Reason = fmt.Sprintf("目标 %s 在兼容区间内：跨度 k∈[%d,%d]",
			p.TargetVersion, DowngradeKMin, targetSpan)
	}
	return p
}

// EndpointDiff 返回允许区间两端的启动失败率差与字段丢失条数差；区间为空时
// ok=false。差值方向统一为 Far - Near。
func (p *DowngradePlan) EndpointDiff() (startupTwoWayPP, startupOneWayPP float64, fieldLoss int, ok bool) {
	if p.Near == nil || p.Far == nil {
		return 0, 0, 0, false
	}
	return p.Far.StartupFailTwoWayPct - p.Near.StartupFailTwoWayPct,
		p.Far.StartupFailOneWayPct - p.Near.StartupFailOneWayPct,
		p.Far.FieldLossValues - p.Near.FieldLossValues,
		true
}

// MigrationFieldSet 返回目标跨度过大时、回退前必须迁移/丢弃的字段清单。
func (p *DowngradePlan) MigrationFieldSet() []string {
	if !p.MigrationRequired {
		return nil
	}
	n := p.TargetSpan
	if n > len(p.Config.Train) {
		n = len(p.Config.Train)
	}
	var out []string
	for i := 0; i < n; i++ {
		for _, f := range p.Config.Train[i].AddedFields {
			out = append(out, f.Name)
		}
	}
	return out
}

// MigrationFieldValues 返回迁移集合对应的字段值条数。
func (p *DowngradePlan) MigrationFieldValues() int {
	if !p.MigrationRequired {
		return 0
	}
	n := p.TargetSpan
	if n > len(p.Config.Train) {
		n = len(p.Config.Train)
	}
	total := 0
	for i := 0; i < n; i++ {
		for _, f := range p.Config.Train[i].AddedFields {
			total += fieldCount(f, p.Config.Records)
		}
	}
	return total
}

// String 输出中文核算表，供 cmd 演示与人工核对。
func (p *DowngradePlan) String() string {
	var b strings.Builder
	fmt.Fprintf(&b, "降级跨度核算：当前 %s → 目标 %s（跨度 k=%d）\n",
		p.Config.Train[0].Version, dash(p.TargetVersion), p.TargetSpan)
	if p.Empty {
		fmt.Fprintf(&b, "允许区间：空（KMin=%d, KMax=%d）——%s\n", p.KMin, p.KMax, p.Reason)
		if p.MigrationRequired {
			fields := p.MigrationFieldSet()
			fmt.Fprintf(&b, "不得直接回退：先迁移 %d 个字段（%s）共 %d 条字段值，把新结构改写为旧读端可解析的结构，再回退\n",
				len(fields), strings.Join(fields, ","), p.MigrationFieldValues())
		}
	} else {
		fmt.Fprintf(&b, "允许区间：k∈[%d,%d]（%s … %s），上界由数据结构兼容性压住（%s 起为新存储结构）\n",
			p.KMin, p.KMax, dash(p.Near.Version), dash(p.Far.Version), p.Config.Train[p.KMax].Version)
	}

	b.WriteString("\n")
	fmt.Fprintf(&b, "%-3s %-7s %-4s %10s %10s %8s %8s %s\n",
		"k", "目标版本", "兼容", "双向失败%", "单向失败%", "字段丢失", "占记录%", "丢弃字段")
	limit := len(p.Points)
	if p.TargetSpan > limit {
		limit = p.TargetSpan
	}
	for i := 0; i < limit && i < len(p.Points); i++ {
		pt := p.Points[i]
		compat := "是"
		if !pt.Compatible {
			compat = "否"
		}
		fields := "-"
		if len(pt.DroppedFields) > 0 {
			fields = strings.Join(pt.DroppedFields, ",")
		}
		fmt.Fprintf(&b, "%-3d %-7s %-4s %9.2f%% %9.2f%% %8d %7.2f%% %s\n",
			pt.Span, dash(pt.Version), compat, pt.StartupFailTwoWayPct,
			pt.StartupFailOneWayPct, pt.FieldLossValues, pt.FieldLossPct, fields)
	}

	if tw, ow, fl, ok := p.EndpointDiff(); ok {
		b.WriteString("\n")
		fmt.Fprintf(&b, "区间两端差值（Far k=%d − Near k=%d）：双向启动失败 %.2fpp，单向启动失败 %.2fpp，字段丢失 %+d 条\n",
			p.Far.Span, p.Near.Span, tw, ow, fl)
		fmt.Fprintf(&b, "两版对照：双向在两端各比单向少 %.2fpp 启动失败，代价是近端 %d 条、远端 %d 条字段丢失\n",
			p.Near.StartupFailOneWayPct-p.Near.StartupFailTwoWayPct,
			p.Near.FieldLossValues, p.Far.FieldLossValues)
	}
	return b.String()
}

func dash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}
