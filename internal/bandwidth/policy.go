package bandwidth

import (
	"fmt"
	"math"
	"strings"
)

// Config 是后台下载限速的全部可调参数。
//
// 题面只给了两个硬约束：不限速时会议卡顿时间占比约两成（AccidentStutterPct=20），
// 以及“更新下载必须让路给前台应用”。其余数值是显式标定的工程默认值，
// 线上用真实遥测替换即可，公式与测试结构不变。
type Config struct {
	// LinkMbps 是瓶颈下行带宽 C（Mbps）。
	LinkMbps float64

	// MediaNeedMbps 是会议/直播媒体的硬需求 R（Mbps）：低于它必然卡顿。
	MediaNeedMbps float64

	// SafetyMbps 是媒体抖动/重传余量，和硬需求一起构成“零卡顿所需带宽”。
	SafetyMbps float64

	// AccidentStutterPct 是不限速时会议卡顿时间占比，题面锚点 20（%）。
	// 度量口径是“下载正在竞争链路的那段时间”，不是整场会议摊薄。
	AccidentStutterPct float64

	// StutterBudgetFrac 是限速后允许的卡顿占比，相对事故值的比例。
	// 默认 0.25，即上沿最多 5%，相对事故的 20% 改善四倍。
	StutterBudgetFrac float64

	// PackageMB 是安装包体积 S（MB，按 10^6 字节计，与 Mbps 同为十进制）。
	PackageMB float64

	// DeadlineSec 是后台下载的时间预算 T（秒）：会议期间限速后仍须在
	// 该时限内完成，否则只能暂停等会议结束。
	DeadlineSec int

	// MeetingMinutes 是核算所用的会议时长（分钟），只用于把下载竞争窗口
	// 占会议的比例写进报告，不参与端点差值。
	MeetingMinutes int

	// EventSec 是一次卡顿事件的折算时长（秒），把卡顿时长换算成次数。
	EventSec int
}

// DefaultConfig 返回题面锚点 + 显式标定默认值。
func DefaultConfig() Config {
	return Config{
		LinkMbps:           20,
		MediaNeedMbps:      4,
		SafetyMbps:         2,
		AccidentStutterPct: 20,
		StutterBudgetFrac:  0.25,
		PackageMB:          120,
		DeadlineSec:        180,
		MeetingMinutes:     45,
		EventSec:           2,
	}
}

func (c Config) fillDefaults() Config {
	d := DefaultConfig()
	if c.LinkMbps <= 0 {
		c.LinkMbps = d.LinkMbps
	}
	if c.MediaNeedMbps <= 0 {
		c.MediaNeedMbps = d.MediaNeedMbps
	}
	if c.SafetyMbps <= 0 {
		c.SafetyMbps = d.SafetyMbps
	}
	if c.AccidentStutterPct <= 0 {
		c.AccidentStutterPct = d.AccidentStutterPct
	}
	if c.StutterBudgetFrac <= 0 || c.StutterBudgetFrac > 1 {
		c.StutterBudgetFrac = d.StutterBudgetFrac
	}
	if c.PackageMB <= 0 {
		c.PackageMB = d.PackageMB
	}
	if c.DeadlineSec <= 0 {
		c.DeadlineSec = d.DeadlineSec
	}
	if c.MeetingMinutes <= 0 {
		c.MeetingMinutes = d.MeetingMinutes
	}
	if c.EventSec <= 0 {
		c.EventSec = d.EventSec
	}
	return c
}

// ZeroStutterMbps 是零卡顿所需的媒体带宽：硬需求 + 抖动余量。
func (c Config) ZeroStutterMbps() float64 { return c.MediaNeedMbps + c.SafetyMbps }

// StutterBudgetPct 是限速后允许的卡顿占比（%）。
func (c Config) StutterBudgetPct() float64 {
	return c.AccidentStutterPct * c.StutterBudgetFrac
}

// StutterPct 返回给定下载上限 capMbps 下、下载竞争期间的会议卡顿时间占比（%）。
//
// 模型：会议可用带宽 = C − cap。上限越低，留给会议的越多。
//   - 剩余带宽 ≥ 硬需求 + 余量时，卡顿为 0；
//   - 剩余为 0（等于不限速）时，退化为事故锚点 20%；
//   - 中间线性插值。
//
// 只依赖“上限留出了多少带宽”，与下载瞬时速率无关——限速器保证的是上限。
func (c Config) StutterPct(capMbps float64) float64 {
	spare := c.LinkMbps - capMbps
	if spare < 0 {
		spare = 0
	}
	need := c.ZeroStutterMbps()
	if spare >= need {
		return 0
	}
	return c.AccidentStutterPct * (1 - spare/need)
}

// DownloadSec 返回在上限 capMbps 下下载完整包所需秒数。
func (c Config) DownloadSec(capMbps float64) float64 {
	if capMbps <= 0 {
		return math.Inf(1)
	}
	return c.PackageMB * 8 / capMbps
}

// StutterSec 返回一次完整下载过程中会议处于卡顿的秒数：
// 卡顿占比 × 下载竞争窗口时长。上限越低，占比越小但窗口越长。
func (c Config) StutterSec(capMbps float64) float64 {
	return c.StutterPct(capMbps) / 100 * c.DownloadSec(capMbps)
}

// StutterEvents 返回一次完整下载过程中折算的卡顿次数。
func (c Config) StutterEvents(capMbps float64) int {
	sec := c.StutterSec(capMbps)
	if math.IsInf(sec, 0) || sec <= 0 {
		return 0
	}
	return int(math.Round(sec / float64(c.EventSec)))
}

// Endpoint 是带宽上限区间一个端点上的核算结果。
type Endpoint struct {
	Label         string  // "下沿" / "上沿" / "不限速"
	CapMbps       float64 // 下载上限
	SpareMbps     float64 // 留给前台媒体的带宽 C - cap
	StutterPct    float64 // 下载竞争期间的卡顿占比 %
	StutterSec    float64 // 一次下载中的卡顿时长（秒）
	StutterEvts   int     // 一次下载中的卡顿次数
	DownloadSec   float64 // 下载完整包耗时
	MeetsDeadline bool
	WithinBudget  bool
}

// Plan 是带宽上限区间的推导结果。
type Plan struct {
	Config Config

	// CapMin 是区间下沿：由下载时限压出的最小速率。
	CapMin float64
	// CapMax 是区间上沿：由卡顿预算压出的最大速率。
	CapMax float64

	// StutterBudgetPct 是允许的卡顿占比（默认 5%）。
	StutterBudgetPct float64

	// NeedSpareMbps 是达到卡顿预算所需留给媒体的带宽。
	NeedSpareMbps float64

	// ZeroStutterCap 是卡顿恰好为 0 的最大上限（C − 零卡顿媒体带宽），仅作参照。
	ZeroStutterCap float64

	// Feasible 表示区间非空：既能按时下完，又能把卡顿压进预算。
	Feasible bool
	Reason   string

	// Lower/Upper 是区间两端；Unlimited 是对照的不限速端点。
	Lower     Endpoint
	Upper     Endpoint
	Unlimited Endpoint

	// Sweep 是区间内均匀取样的核算点，用于核对单调性。
	Sweep []Endpoint
}

func ceilTenth(x float64) float64  { return math.Ceil(x*10) / 10 }
func floorTenth(x float64) float64 { return math.Floor(x*10) / 10 }

// DerivePlan 推导后台下载带宽上限区间，并核对两端与不限速端的差值。
func DerivePlan(cfg Config) *Plan {
	cfg = cfg.fillDefaults()

	budget := cfg.StutterBudgetPct()
	zeroNeed := cfg.ZeroStutterMbps()
	needSpare := zeroNeed * (1 - cfg.StutterBudgetFrac)

	// 下沿：在 T 秒内下完 S 的最小速率。向上取到 0.1 Mbps，保证不超时。
	capMin := ceilTenth(cfg.PackageMB * 8 / float64(cfg.DeadlineSec))

	// 上沿：留给媒体 needSpare 后允许的最大下载速率。向下取到 0.1 Mbps，
	// 保证卡顿不越过预算。
	capMax := floorTenth(cfg.LinkMbps - needSpare)
	if capMax > cfg.LinkMbps {
		capMax = cfg.LinkMbps
	}
	if capMax < 0 {
		capMax = 0
	}

	zeroCap := floorTenth(cfg.LinkMbps - zeroNeed)
	if zeroCap < 0 {
		zeroCap = 0
	}

	p := &Plan{
		Config:           cfg,
		CapMin:           capMin,
		CapMax:           capMax,
		StutterBudgetPct: budget,
		NeedSpareMbps:    needSpare,
		ZeroStutterCap:   zeroCap,
	}

	switch {
	case capMin > cfg.LinkMbps:
		p.Feasible = false
		p.Reason = fmt.Sprintf(
			"时限 %ds 要求至少 %.1f Mbps，已超过链路 %.1f Mbps；会议期间无法达标，应暂停下载",
			cfg.DeadlineSec, capMin, cfg.LinkMbps)
	case capMax < capMin:
		p.Feasible = false
		p.Reason = fmt.Sprintf(
			"下沿 %.1f Mbps（时限）高于上沿 %.1f Mbps（卡顿预算）：按时完成与保护会议不可兼得，应暂停下载",
			capMin, capMax)
	default:
		p.Feasible = true
		p.Reason = fmt.Sprintf(
			"区间 [%.1f, %.1f] Mbps：下沿保时限，上沿保卡顿≤%.2f%%",
			capMin, capMax, budget)
	}

	p.Lower = cfg.endpoint("下沿", capMin)
	p.Upper = cfg.endpoint("上沿", capMax)
	p.Unlimited = cfg.endpoint("不限速", cfg.LinkMbps)

	if p.Feasible {
		p.Sweep = cfg.sweep(capMin, capMax, p.ZeroStutterCap)
	}
	return p
}

func (c Config) endpoint(label string, capMbps float64) Endpoint {
	spare := c.LinkMbps - capMbps
	if spare < 0 {
		spare = 0
	}
	stutter := c.StutterPct(capMbps)
	return Endpoint{
		Label:         label,
		CapMbps:       capMbps,
		SpareMbps:     spare,
		StutterPct:    stutter,
		StutterSec:    c.StutterSec(capMbps),
		StutterEvts:   c.StutterEvents(capMbps),
		DownloadSec:   c.DownloadSec(capMbps),
		MeetsDeadline: c.DownloadSec(capMbps) <= float64(c.DeadlineSec)+1e-9,
		WithinBudget:  stutter <= c.StutterBudgetPct()+1e-9,
	}
}

// sweep 在区间内取 9 个等距上限；若零卡顿折点落在区间内，再补一个折点，
// 让“卡顿从 0 开始抬头”的位置在表里可见。
func (c Config) sweep(lo, hi, knee float64) []Endpoint {
	var caps []float64
	for i := 0; i < 9; i++ {
		t := float64(i) / 8
		cap := ceilTenth(lo + (hi-lo)*t)
		if cap > hi {
			cap = hi
		}
		if len(caps) == 0 || cap != caps[len(caps)-1] {
			caps = append(caps, cap)
		}
	}
	if knee >= lo && knee <= hi {
		inserted := false
		for i, v := range caps {
			if v == knee {
				inserted = true
				break
			}
			if v > knee {
				caps = append(caps[:i], append([]float64{knee}, caps[i:]...)...)
				inserted = true
				break
			}
		}
		if !inserted {
			caps = append(caps, knee)
		}
	}
	out := make([]Endpoint, 0, len(caps))
	for _, cap := range caps {
		out = append(out, c.endpoint("采样", cap))
	}
	return out
}

// EndpointDiff 返回区间两端的差值，方向统一为 上沿 − 下沿。
// 耗时差为负表示上沿更快；卡顿差为正表示上沿卡顿更多。
func (p *Plan) EndpointDiff() (durationSec, stutterPct, stutterSec float64, stutterEvents int, ok bool) {
	if !p.Feasible {
		return 0, 0, 0, 0, false
	}
	return p.Upper.DownloadSec - p.Lower.DownloadSec,
		p.Upper.StutterPct - p.Lower.StutterPct,
		p.Upper.StutterSec - p.Lower.StutterSec,
		p.Upper.StutterEvts - p.Lower.StutterEvts,
		true
}

// UnlimitedDiff 返回上沿相对不限速端的差值，方向为 不限速 − 上沿。
// 耗时差为负表示不限速更快；卡顿差为正表示不限速卡顿更多。
func (p *Plan) UnlimitedDiff() (durationSec, stutterPct float64, stutterEvents int, ok bool) {
	if !p.Feasible {
		return 0, 0, 0, false
	}
	return p.Unlimited.DownloadSec - p.Upper.DownloadSec,
		p.Unlimited.StutterPct - p.Upper.StutterPct,
		p.Unlimited.StutterEvts - p.Upper.StutterEvts,
		true
}

// MeetingSharePct 返回下载竞争窗口占一场会议的比例（%），只作上下文。
func (p *Plan) MeetingSharePct(capMbps float64) float64 {
	meeting := float64(p.Config.MeetingMinutes) * 60
	if meeting <= 0 {
		return 0
	}
	return p.Config.DownloadSec(capMbps) / meeting * 100
}

// String 输出中文核算表，供 cmd 演示与人工核对。
func (p *Plan) String() string {
	var b strings.Builder
	c := p.Config
	fmt.Fprintf(&b, "后台下载带宽上限区间（链路 C=%.1f Mbps，媒体需求 R=%.1f + 余量 %.1f Mbps，包 S=%.0f MB，时限 T=%ds）\n",
		c.LinkMbps, c.MediaNeedMbps, c.SafetyMbps, c.PackageMB, c.DeadlineSec)
	fmt.Fprintf(&b, "卡顿预算：不限速锚点 %.1f%% × %.2f = %.2f%%（口径：下载竞争期间）；上沿需留给媒体 %.1f Mbps；零卡顿上限 %.1f Mbps\n",
		c.AccidentStutterPct, c.StutterBudgetFrac, p.StutterBudgetPct, p.NeedSpareMbps, p.ZeroStutterCap)
	if p.Feasible {
		fmt.Fprintf(&b, "区间：[%.1f, %.1f] Mbps（限速取上沿：预算内最快的下载）\n", p.CapMin, p.CapMax)
	} else {
		fmt.Fprintf(&b, "区间：空 —— %s\n", p.Reason)
	}

	b.WriteString("\n")
	fmt.Fprintf(&b, "%-8s %10s %10s %10s %10s %10s %10s %10s %6s\n",
		"端点", "上限Mbps", "留媒体", "耗时s", "卡顿%", "卡顿s", "卡顿次", "占会议%", "达标")
	writeEndpoint := func(e Endpoint) {
		ok := "是"
		if !e.MeetsDeadline || !e.WithinBudget {
			ok = "否"
		}
		fmt.Fprintf(&b, "%-8s %10.1f %10.1f %10.1f %9.2f%% %10.1f %10d %9.1f%% %6s\n",
			e.Label, e.CapMbps, e.SpareMbps, e.DownloadSec, e.StutterPct, e.StutterSec,
			e.StutterEvts, p.MeetingSharePct(e.CapMbps), ok)
	}
	writeEndpoint(p.Lower)
	writeEndpoint(p.Upper)
	writeEndpoint(p.Unlimited)

	if len(p.Sweep) > 0 {
		b.WriteString("\n区间内取样（上限越高下载越快、卡顿越多）：\n")
		fmt.Fprintf(&b, "%-4s %10s %10s %10s %10s %8s\n", "#", "上限Mbps", "耗时s", "卡顿%", "卡顿次", "位置")
		for i, e := range p.Sweep {
			pos := 0.0
			if p.CapMax > p.CapMin {
				pos = (e.CapMbps - p.CapMin) / (p.CapMax - p.CapMin)
			}
			fmt.Fprintf(&b, "%-4d %10.1f %10.1f %9.2f%% %10d %8.2f\n",
				i, e.CapMbps, e.DownloadSec, e.StutterPct, e.StutterEvts, pos)
		}
	}

	if d, sp, ss, ev, ok := p.EndpointDiff(); ok {
		b.WriteString("\n")
		fmt.Fprintf(&b, "区间两端差值（上沿 − 下沿）：耗时 %+.1f s（上沿快 %.1f 分钟），卡顿 %+.2fpp / %+.1f s，卡顿次数 %+d 次\n",
			d, -d/60, sp, ss, ev)
	}
	if d, sp, ev, ok := p.UnlimitedDiff(); ok {
		fmt.Fprintf(&b, "不限速 vs 上沿：不限速快 %.1f s，但卡顿 %+.2fpp、卡顿次数 %+d 次\n", -d, sp, ev)
	}
	return b.String()
}

func humanDuration(sec float64) string {
	if math.IsInf(sec, 0) {
		return "无限久"
	}
	if sec < 60 {
		return fmt.Sprintf("%.0f 秒", sec)
	}
	m := sec / 60
	if m < 60 {
		return fmt.Sprintf("%.1f 分钟", m)
	}
	return fmt.Sprintf("%.1f 小时", m/60)
}
