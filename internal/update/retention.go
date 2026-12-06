// 保留窗口：整包与差分安装包的本地保留策略。
//
// 题面给出的锚点（跨度 k=1，即回滚到紧邻的上一个版本）：
//   - 差分包体积是整包的一成：DeltaRatioStep = 0.10
//   - 整包回滚成功率九成九：PFull = 0.99
//   - 差分回滚成功率七成：PDeltaStep = 0.70
//
// 跨度 k 表示当前坏版本与回滚目标之间隔了几个发布步。模型只把题面三个数当
// 硬锚点；跨度方向的体积按 0.10*k 线性插值（累计差分每跨一个发布步增加一成
// 整包体积，到 k=10 与整包平价），成功率用 0.70^k 的链式可靠性估计，窗口内的
// 策略曲线再在两端点之间按跨度线性插值。回滚时限 T 与本地/网络耗时是显式
// 标定参数，题面没有给数值，DefaultRetentionConfig 给一组工程默认值，
// 线上用真实遥测替换即可，公式不变。
package update

import (
	"fmt"
	"math"
	"strings"
)

// RetentionConfig 是保留窗口的全部可调参数。零值字段在 PlanRetention 里
// 用 DefaultRetentionConfig 的对应默认值补齐。
type RetentionConfig struct {
	// FullSizeMB 是整包体积 F（MB）。只用于把比例换算成 MB，所有窗口结论
	// （比值、跨度端点）与它无关；默认 120 让 0.10*k 的差分体积恰好是整数。
	FullSizeMB float64

	// DeltaRatioStep 是单跨度差分占整包的比例，题面锚点 0.10（一成）。
	DeltaRatioStep float64

	// PFull 是整包本地回滚成功率，题面锚点 0.99（九成九）。
	PFull float64

	// PDeltaStep 是单跨度差分回滚成功率，题面锚点 0.70（七成）。
	PDeltaStep float64

	// MaxSpan 是建模的最大版本跨度。默认 10：DeltaRatioStep*MaxSpan=1，
	// 累计差分体积与整包平价，再大的跨度差分不再有体积优势。
	MaxSpan int

	// DeadlineSec 是回滚时限 T（秒）：回滚必须在这个时间内生效。
	DeadlineSec int

	// FullInstallSec 是本地整包回滚（校验+安装+切换+重启）的标定耗时 tF。
	FullInstallSec int

	// PatchOverheadSec 是差分应用的固定开销（校验/切换/重启）。
	PatchOverheadSec int

	// PatchSecPerSpan 是每增加一个跨度，差分应用增加的耗时
	// （单跨度差分约 12MB，按 1.5MB/s 有效解压写入约 8 秒）。
	PatchSecPerSpan int

	// NetDownloadSec 是差分失败后从网络拉取整包的耗时
	// （120MB 按 2MB/s 约 60 秒）。差分-only 保留时本地没有整包，
	// 失败后的唯一补救就是这条网络链路。
	NetDownloadSec int
}

// DefaultRetentionConfig 返回题面锚点 + 一组显式标注的工程标定默认值。
// 基线时限取 180 秒（3 分钟）：本地整包回滚标定 120 秒，“立刻生效”的
// SLA 取约 1.5 倍整包耗时。
func DefaultRetentionConfig() RetentionConfig {
	return RetentionConfig{
		FullSizeMB:       120,
		DeltaRatioStep:   0.10,
		PFull:            0.99,
		PDeltaStep:       0.70,
		MaxSpan:          10,
		DeadlineSec:      180,
		FullInstallSec:   120,
		PatchOverheadSec: 12,
		PatchSecPerSpan:  8,
		NetDownloadSec:   60,
	}
}

func (c RetentionConfig) fillDefaults() RetentionConfig {
	d := DefaultRetentionConfig()
	if c.FullSizeMB <= 0 {
		c.FullSizeMB = d.FullSizeMB
	}
	if c.DeltaRatioStep <= 0 {
		c.DeltaRatioStep = d.DeltaRatioStep
	}
	if c.PFull <= 0 {
		c.PFull = d.PFull
	}
	if c.PDeltaStep <= 0 {
		c.PDeltaStep = d.PDeltaStep
	}
	if c.MaxSpan <= 0 {
		c.MaxSpan = d.MaxSpan
	}
	if c.DeadlineSec <= 0 {
		c.DeadlineSec = d.DeadlineSec
	}
	if c.FullInstallSec <= 0 {
		c.FullInstallSec = d.FullInstallSec
	}
	if c.PatchOverheadSec <= 0 {
		c.PatchOverheadSec = d.PatchOverheadSec
	}
	if c.PatchSecPerSpan <= 0 {
		c.PatchSecPerSpan = d.PatchSecPerSpan
	}
	if c.NetDownloadSec <= 0 {
		c.NetDownloadSec = d.NetDownloadSec
	}
	return c
}

// RescueChainSec 是跨度 k 的差分-only 回滚在“首次差分失败 → 网络拉整包 →
// 整包安装”最坏情况下的耗时（秒）。差分本身的应用时间随跨度线性增长。
func (c RetentionConfig) RescueChainSec(k int) int {
	return c.PatchOverheadSec + c.PatchSecPerSpan*k + c.NetDownloadSec + c.FullInstallSec
}

// DeadlineKLo 给出时限折点：必须保留整包的窗口下沿 kLo。
//
// 规则：跨度 k 的差分-only 路径若连最坏补救链都能在 T 内走完
// （RescueChainSec(k) <= T），时限不强制该跨度留整包；第一个
// RescueChainSec(k) > T 的跨度就是窗口下沿。T 紧到连 k=1 的补救链
// 都来不及（T < RescueChainSec(1)）时，kLo=1，整个建模跨度都在窗口内。
func (c RetentionConfig) DeadlineKLo() int {
	base := c.PatchOverheadSec + c.NetDownloadSec + c.FullInstallSec
	step := c.PatchSecPerSpan
	if step <= 0 {
		return 1
	}
	// 最小的 k>=1 使 base+step*k > T。
	if base+step > c.DeadlineSec {
		return 1
	}
	return (c.DeadlineSec-base)/step + 1
}

// SpanPoint 是一个版本跨度上的体积/成功率/时限核算结果。
type SpanPoint struct {
	Span    int    // 版本跨度 k（1 = 紧邻的上一个发布步）
	Version string // Versions[k]，未提供时为空

	DeltaRatio  float64 // 差分体积 / 整包体积：min(1, 0.10*k)
	FullSizeMB  float64 // 整包体积
	DeltaSizeMB float64 // 差分体积
	SizeGapMB   float64 // 整包比差分多占的体积 F - Sd
	SizeGapFrac float64 // 体积差占整包的比例 (F-Sd)/F

	PFull float64 // 整包成功率（锚点 0.99）

	// PDeltaChain 是链式可靠性估计 0.70^k，k=1 严格等于题面锚点 0.70。
	PDeltaChain float64

	// PDeltaPolicy 是窗口两端点链式成功率之间按跨度线性插值的策略曲线；
	// 窗口外的点取链式值。这是题面要求的“按版本跨度插值”。
	PDeltaPolicy float64

	// SuccessGapPP 是按策略曲线计算的成功率差（百分点）：(PFull-PDeltaPolicy)*100。
	SuccessGapPP float64

	RescueChainSec int  // 差分失败后网络补救的最坏耗时
	DeadlineSafe   bool // 该跨度的补救链能否在 DeadlineSec 内走完
	InWindow       bool // 是否落在 [KLo, KHi] 必须保留整包的窗口内

	// Mandate 是窗口内整包保留强度的线性插值：下沿为 0、上沿为 1，
	// 跨度越大越该保留整包；单点窗口取 1。用于磁盘紧张时的保留优先级。
	Mandate float64
}

// DeadlineRow 是一个时限取值下的窗口敏感性行。
type DeadlineRow struct {
	DeadlineSec     int
	KLo             int
	KHi             int
	WindowSpans     []int
	WindowVersions  []string
	NonEmpty        bool
	FullWindowMB    float64 // 窗口内每个跨度都留整包的总占用
	DeltaWindowMB   float64 // 窗口内每个跨度只留累计差分的总占用
	StandingSpanOne bool    // k=1 上一版按“两份安装包”铁律始终留整包
}

// RetentionPlan 是一次保留窗口规划的完整结果。
type RetentionPlan struct {
	Config   RetentionConfig
	Versions []string // Versions[0] 为当前坏版本，Versions[k] 为跨度 k 的回滚目标

	KLo int // 时限折点（窗口下沿）
	KHi int // 跨度上沿（默认 MaxSpan，体积平价点）

	// Standing 是 k=1 的常驻整包点：无论时限多松，紧邻上一版都按
	// “回滚要能立刻生效、本地留两份安装包”保留整包。
	Standing SpanPoint

	// All 是 k=1..MaxSpan 的全部核算点。
	All []SpanPoint

	// Window 是 [KLo,KHi] 内的点；KLo>KHi 时为空。
	Window []SpanPoint

	// Near 是窗口下沿端点（基线默认配置下即 k=1 题面锚点）。
	Near *SpanPoint
	// Far 是窗口上沿端点（k=MaxSpan 体积平价点）。
	Far *SpanPoint

	// Grid 是默认时限网格上的敏感性表。
	Grid []DeadlineRow
}

// DefaultDeadlineGrid 是敏感性表使用的回滚时限网格（秒）。
var DefaultDeadlineGrid = []int{120, 180, 240, 264, 272, 300, 420, 600}

// VersionTrain 是演示与报告使用的版本序列：索引 0 是当前坏版本 1.4.0，
// 之后每个索引是一个发布步。1.2.0 落在 k=4，与 cmd 演示里的版本线一致。
var VersionTrain = []string{
	"1.4.0", // k=0 当前（坏版本）
	"1.3.0", // k=1 紧邻上一版（题面锚点端点）
	"1.2.2", // k=2
	"1.2.1", // k=3
	"1.2.0", // k=4
	"1.1.0", // k=5
	"1.0.3", // k=6
	"1.0.2", // k=7（T=240s 的时限折点）
	"1.0.1", // k=8
	"1.0.0", // k=9
	"0.9.0", // k=10 体积平价上沿
}

// PlanRetention 按配置计算保留窗口、逐跨度核算点与时限敏感性表。
func PlanRetention(cfg RetentionConfig, versions []string) *RetentionPlan {
	cfg = cfg.fillDefaults()
	kLo := cfg.DeadlineKLo()
	kHi := cfg.MaxSpan

	plan := &RetentionPlan{Config: cfg, Versions: versions, KLo: kLo, KHi: kHi}

	chainAt := func(k int) float64 { return math.Pow(cfg.PDeltaStep, float64(k)) }
	versionAt := func(k int) string {
		if k >= 0 && k < len(versions) {
			return versions[k]
		}
		return ""
	}

	// 先算全部点的物理量。
	plan.All = make([]SpanPoint, 0, cfg.MaxSpan)
	for k := 1; k <= cfg.MaxSpan; k++ {
		ratio := cfg.DeltaRatioStep * float64(k)
		if ratio > 1 {
			ratio = 1
		}
		deltaMB := ratio * cfg.FullSizeMB
		gapMB := cfg.FullSizeMB - deltaMB
		chain := chainAt(k)
		p := SpanPoint{
			Span:           k,
			Version:        versionAt(k),
			DeltaRatio:     ratio,
			FullSizeMB:     cfg.FullSizeMB,
			DeltaSizeMB:    deltaMB,
			SizeGapMB:      gapMB,
			SizeGapFrac:    gapMB / cfg.FullSizeMB,
			PFull:          cfg.PFull,
			PDeltaChain:    chain,
			PDeltaPolicy:   chain, // 窗口外先取链式值
			RescueChainSec: cfg.RescueChainSec(k),
			DeadlineSafe:   cfg.RescueChainSec(k) <= cfg.DeadlineSec,
			InWindow:       k >= kLo && k <= kHi,
		}
		p.SuccessGapPP = (cfg.PFull - p.PDeltaPolicy) * 100
		plan.All = append(plan.All, p)
	}

	// 窗口内：成功率策略曲线在两端点链式值之间按跨度线性插值；
	// Mandate 同样按跨度线性从 0 到 1。
	if kLo >= 1 && kLo <= cfg.MaxSpan && kHi >= kLo {
		nearChain := chainAt(kLo)
		farChain := chainAt(kHi)
		spanCount := kHi - kLo
		plan.Window = make([]SpanPoint, 0, kHi-kLo+1)
		for i := range plan.All {
			p := plan.All[i]
			if !p.InWindow {
				continue
			}
			if spanCount == 0 {
				p.PDeltaPolicy = farChain
				p.Mandate = 1
			} else {
				t := float64(p.Span-kLo) / float64(spanCount)
				p.PDeltaPolicy = nearChain + (farChain-nearChain)*t
				p.Mandate = t
			}
			p.SuccessGapPP = (cfg.PFull - p.PDeltaPolicy) * 100
			plan.All[i] = p
			plan.Window = append(plan.Window, p)
		}
		if kLo >= 1 && kLo <= len(plan.All) {
			n := plan.All[kLo-1]
			plan.Near = &n
		}
		f := plan.All[kHi-1]
		plan.Far = &f
	}

	if len(plan.All) > 0 {
		s := plan.All[0]
		plan.Standing = s
	}

	plan.Grid = buildDeadlineGrid(cfg, versions)
	return plan
}

func buildDeadlineGrid(cfg RetentionConfig, versions []string) []DeadlineRow {
	rows := make([]DeadlineRow, 0, len(DefaultDeadlineGrid))
	base := cfg
	for _, T := range DefaultDeadlineGrid {
		base.DeadlineSec = T
		kLo := base.DeadlineKLo()
		kHi := base.MaxSpan
		row := DeadlineRow{DeadlineSec: T, KLo: kLo, KHi: kHi, StandingSpanOne: true}
		if kLo <= kHi && kLo >= 1 {
			row.NonEmpty = true
			for k := kLo; k <= kHi; k++ {
				row.WindowSpans = append(row.WindowSpans, k)
				if k < len(versions) {
					row.WindowVersions = append(row.WindowVersions, versions[k])
				}
				ratio := cfg.DeltaRatioStep * float64(k)
				if ratio > 1 {
					ratio = 1
				}
				row.FullWindowMB += cfg.FullSizeMB
				row.DeltaWindowMB += ratio * cfg.FullSizeMB
			}
		}
		rows = append(rows, row)
	}
	return rows
}

// EndpointGaps 返回窗口两端的体积差（MB 与比例）和成功率差（百分点）。
// 窗口为空时返回 nil。
func (p *RetentionPlan) EndpointGaps() (nearSizeMB, farSizeMB, nearPP, farPP float64, ok bool) {
	if p.Near == nil || p.Far == nil {
		return 0, 0, 0, 0, false
	}
	return p.Near.SizeGapMB, p.Far.SizeGapMB, p.Near.SuccessGapPP, p.Far.SuccessGapPP, true
}

// String 输出基线窗口的中文核算表，供 cmd 演示与人工核对。
func (p *RetentionPlan) String() string {
	var b strings.Builder
	c := p.Config
	fmt.Fprintf(&b, "回滚整包保留窗口（基线时限 T=%ds，整包 F=%.0fMB）\n", c.DeadlineSec, c.FullSizeMB)
	fmt.Fprintf(&b, "窗口跨度 k∈[%d,%d]；k=1 上一版 %s 为常驻整包（两份安装包铁律）\n",
		p.KLo, p.KHi, p.Standing.Version)
	if len(p.Window) == 0 {
		fmt.Fprintf(&b, "当前时限下建模跨度内无强制整包窗口（KLo=%d > MaxSpan=%d），仅保留 k=1 常驻整包\n", p.KLo, p.KHi)
	}
	b.WriteString("\n")
	fmt.Fprintf(&b, "%-3s %-7s %5s %8s %8s %9s %9s %10s %8s %7s\n",
		"k", "版本", "差分比", "差分MB", "体积差MB", "链式成功", "插值成功", "成功率差pp", "补救链s", "保留强度")
	for _, pt := range p.All {
		policy := pt.PDeltaPolicy
		gap := pt.SuccessGapPP
		mandate := pt.Mandate
		if !pt.InWindow {
			mandate = 0
		}
		fmt.Fprintf(&b, "%-3d %-7s %4.0f%% %8.0f %8.0f %8.2f%% %8.2f%% %9.2f %8d %7.2f\n",
			pt.Span, dash(pt.Version), pt.DeltaRatio*100, pt.DeltaSizeMB, pt.SizeGapMB,
			pt.PDeltaChain*100, policy*100, gap, pt.RescueChainSec, mandate)
	}
	b.WriteString("\n时限敏感性（T 越紧，强制整包窗口越宽）：\n")
	fmt.Fprintf(&b, "%-6s %-4s %-4s %-22s %10s %10s\n", "T秒", "KLo", "KHi", "窗口版本", "整包MB", "差分MB")
	for _, r := range p.Grid {
		wv := strings.Join(r.WindowVersions, ",")
		if wv == "" {
			wv = "（无，仅k=1常驻）"
		}
		fmt.Fprintf(&b, "%-6d %-4d %-4d %-22s %10.0f %10.0f\n",
			r.DeadlineSec, r.KLo, r.KHi, wv, r.FullWindowMB, r.DeltaWindowMB)
	}
	return b.String()
}

func dash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}
