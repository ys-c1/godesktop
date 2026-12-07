// 本文件实现按版本跨度分档的基线包选择。
//
// 跨度（span）定义为发布序列上 target 与 current 的版本序号差：
// 相邻版本 span=1，隔一个版本 span=2，以此类推。
//
// 分档规则（默认表，可用 JSON 配置覆盖，见 table.go）：
//
//	span=0        已是目标版本，不下发
//	span=1        相邻增量包（delta），锚点=上一版
//	span=2        跨度基线差分包（baseline），锚点=target-2，支持回退到相邻增量链
//	span>=3       直接全量包（full），不再尝试任何差分链
package update

import (
	"godesktop/internal/model"
)

// 包型。
const (
	KindNone     = "none"     // 无需更新
	KindDelta    = "delta"    // 相邻增量包，仅支持 span=1
	KindBaseline = "baseline" // 跨版本基线差分包
	KindFull     = "full"     // 全量包
)

// 选择结果的原因，便于埋点与排查。
const (
	ReasonUpToDate     = "up-to-date"
	ReasonDelta        = "span-1-delta"
	ReasonBaseline     = "span-2-baseline"
	ReasonDeltaChain   = "baseline-missing-delta-chain"
	ReasonFull         = "span-ge3-full"
	ReasonFullFallback = "primary-missing-full-fallback"
)

// 全量包强制阈值：跨度达到该值直接给全量包。
const FullThresholdSpan = 3

// AnchorRule 描述锚点如何在版本链上取值。
//
//	"prev"     上一版，即 target-1
//	"target-k" target 往前第 k 个版本，k>=1
type AnchorRule string

const (
	AnchorPrev    AnchorRule = "prev"
	AnchorTarget2 AnchorRule = "target-2"
)

// Step 是一次落地动作。单包场景只有一个 Step；相邻增量链有多个 Step。
type Step struct {
	Anchor    string // 该步起始版本
	ToVersion string // 该步目标版本
	SizeMB    int
	Available bool
}

// Package 是选择器最终给出的安装包方案。
type Package struct {
	Kind   string // delta | baseline | full | none
	Anchor string // 主锚点（首步锚点），单包即自身锚点
	SizeMB int    // 全部 Step 的体积合计
	Steps  []Step
	Reason string
}

// BaselineRow 是基线表中的一档，按 span 唯一索引。
type BaselineRow struct {
	Span       int        `json:"span"`
	Kind       string     `json:"kind"`
	AnchorRule AnchorRule `json:"anchorRule"`
	SizeMB     int        `json:"sizeMb"`
	// Required=true 时缺包直接判失败，不允许静默换档；
	// false 时缺包按 Fallback 顺序回退。
	Required bool `json:"required"`
}

// BaselineTable 是运维维护的分档基线表，可按跨度直接查询，无需现算。
type BaselineTable struct {
	// Versions 为发布序列，旧 -> 新。
	Versions []string `json:"versions"`
	// FullSizeMB 为全量包体积。
	FullSizeMB int `json:"fullSizeMb"`
	// Rows 按 span 分档。
	Rows []BaselineRow `json:"rows"`

	rowsBySpan map[int]BaselineRow
}

// AvailabilityFunc 判断某锚点->目标的包在制品库是否可用。
// 真实环境替换为制品库存在性检查；默认实现只校验版本与体积齐备。
type AvailabilityFunc func(anchor, target string, sizeMB int) bool

// Selector 按跨度选基线，持有一份可热更的基线表。
type Selector struct {
	table     *BaselineTable
	available AvailabilityFunc
}

// NewSelector 建选择器。table 为 nil 时使用内置默认表。
func NewSelector(table *BaselineTable) *Selector {
	if table == nil {
		table = DefaultTable()
	}
	t := table.index()
	return &Selector{table: t, available: defaultAvailability}
}

// WithAvailability 注入制品库可用性检查，返回自身以便链式构造。
func (s *Selector) WithAvailability(f AvailabilityFunc) *Selector {
	if f != nil {
		s.available = f
	}
	return s
}

func defaultAvailability(anchor, target string, sizeMB int) bool {
	return anchor != "" && target != "" && sizeMB > 0
}

// Table 返回底层表（已建索引），供按跨度查询与体积核对。
func (s *Selector) Table() *BaselineTable { return s.table }

// SpanOf 返回 target 相对 current 的版本跨度。
// current/target 必须都在发布序列内，且 target 不旧于 current，否则报错。
func (s *Selector) SpanOf(current, target string) (int, error) {
	ci, ok := s.indexVersion(current)
	if !ok {
		return 0, model.ErrNotFound
	}
	ti, ok := s.indexVersion(target)
	if !ok {
		return 0, model.ErrNotFound
	}
	span := ti - ci
	if span < 0 {
		return 0, model.ErrBadOption
	}
	return span, nil
}

// LookupSpan 按跨度查档，运维改配置时直接查、不用现算。
func (s *Selector) LookupSpan(span int) (BaselineRow, bool) {
	r, ok := s.table.rowsBySpan[span]
	return r, ok
}

// Select 按 current->target 的跨度选安装包。
//
// 回退原则（只能回退到上一个可用跨度/更稳的包型，不能往更窄的档硬选）：
//
//	span=1  增量包缺失 -> 全量包
//	span=2  基线包缺失 -> span=1 相邻增量链 -> 全量包
//	span>=3 直接全量包；全量包缺失视为发布事故，返回错误而非静默降级
func (s *Selector) Select(current, target string) (Package, error) {
	span, err := s.SpanOf(current, target)
	if err != nil {
		return Package{}, err
	}
	if span == 0 {
		return Package{Kind: KindNone, Reason: ReasonUpToDate}, nil
	}

	// 跨三个版本及以上：直接全量，不构造任何差分链。
	if span >= FullThresholdSpan {
		return s.fullPackage(ReasonFull)
	}

	row, ok := s.table.rowsBySpan[span]
	if !ok {
		// 表缺档：按更稳的包型兜底。
		return s.fullPackage(ReasonFullFallback)
	}

	anchor, err := s.resolveAnchor(row, current, target, span)
	if err != nil {
		return Package{}, err
	}

	available := s.stepAvailable(anchor, target, row.SizeMB)
	if available {
		return Package{
			Kind:   row.Kind,
			Anchor: anchor,
			SizeMB: row.SizeMB,
			Steps:  []Step{{Anchor: anchor, ToVersion: target, SizeMB: row.SizeMB, Available: true}},
			Reason: s.primaryReason(span),
		}, nil
	}

	// 主档缺包。
	if row.Required {
		return Package{}, model.ErrNotFound
	}
	return s.fallback(span, current, target)
}

// fallback 只允许走向更稳的包型：相邻增量链 -> 全量。
func (s *Selector) fallback(span int, current, target string) (Package, error) {
	if span == 2 {
		// 上一个可用跨度：拆成两个 span=1 相邻增量。
		chain, ok := s.deltaChain(current, target)
		if ok {
			return chain, nil
		}
	}
	return s.fullPackage(ReasonFullFallback)
}

// deltaChain 构造 span=1 的相邻增量链；任一增量缺失则不可用。
func (s *Selector) deltaChain(current, target string) (Package, bool) {
	ci, _ := s.indexVersion(current)
	ti, _ := s.indexVersion(target)
	row, ok := s.table.rowsBySpan[1]
	if !ok || row.Kind != KindDelta {
		return Package{}, false
	}
	total := 0
	steps := make([]Step, 0, ti-ci)
	for i := ci; i < ti; i++ {
		from := s.table.Versions[i]
		to := s.table.Versions[i+1]
		if !s.stepAvailable(from, to, row.SizeMB) {
			return Package{}, false
		}
		total += row.SizeMB
		steps = append(steps, Step{Anchor: from, ToVersion: to, SizeMB: row.SizeMB, Available: true})
	}
	return Package{
		Kind:   KindDelta,
		Anchor: current,
		SizeMB: total,
		Steps:  steps,
		Reason: ReasonDeltaChain,
	}, true
}

func (s *Selector) fullPackage(reason string) (Package, error) {
	if s.table.FullSizeMB <= 0 {
		return Package{}, model.ErrNotFound
	}
	target := s.table.Versions[len(s.table.Versions)-1]
	return Package{
		Kind:   KindFull,
		Anchor: target,
		SizeMB: s.table.FullSizeMB,
		Steps:  []Step{{Anchor: target, ToVersion: target, SizeMB: s.table.FullSizeMB, Available: true}},
		Reason: reason,
	}, nil
}

func (s *Selector) primaryReason(span int) string {
	switch span {
	case 1:
		return ReasonDelta
	case 2:
		return ReasonBaseline
	default:
		return ReasonFull
	}
}

// stepAvailable 走注入的可用性检查；默认实现只看锚点/目标/体积齐备。
func (s *Selector) stepAvailable(anchor, target string, sizeMB int) bool {
	if _, ok := s.indexVersion(anchor); !ok {
		return false
	}
	if _, ok := s.indexVersion(target); !ok {
		return false
	}
	return s.available(anchor, target, sizeMB)
}

func (s *Selector) resolveAnchor(row BaselineRow, current, target string, span int) (string, error) {
	ci, _ := s.indexVersion(current)
	ti, _ := s.indexVersion(target)
	switch row.AnchorRule {
	case AnchorPrev:
		if span < 1 {
			return "", model.ErrBadOption
		}
		return s.table.Versions[ti-1], nil
	case AnchorTarget2:
		if ti-2 < 0 || ti-2 < ci {
			return "", model.ErrBadOption
		}
		return s.table.Versions[ti-2], nil
	default:
		return "", model.ErrBadOption
	}
}

func (s *Selector) indexVersion(v string) (int, bool) {
	for i, item := range s.table.Versions {
		if item == v {
			return i, true
		}
	}
	return 0, false
}
