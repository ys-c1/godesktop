package activate

import (
	"errors"
	"math/rand"
	"time"
)

// 实验里的固定故障，只用于脚本化世界。
var (
	errScriptedStep   = errors.New("脚本注入：环节调用失败")
	errUnmappedWindow = errors.New("脚本注入：窗口尚未映射，无法激活")
)

// Params 是前置失败/二次点击仿真的环境与行为参数。
//
// 参数取值依据（骨架内无真实遥测，全部在代码中显式标定、可复算）：
//   - 点击发生时主窗口状态：10% 隐藏/最小化到托盘，5% 已在前台，其余 85%
//     可见但被其他窗口遮挡（本次故障的典型场景）；
//   - 各环节自身调用成功率来自桌面集成的常见量级（show 近乎必成；
//     raise 偶发失败；activate 调用本身几乎不失败）；
//   - WMGrant=0.80：用户手势触发的托盘点击，窗口管理器约 80% 放行前台，
//     其余触发焦点窃取防护，只给任务栏闪烁（正是题述现象）；
//   - PRaiseForeground：部分窗口系统里 raise 伴随一次前台化；
//   - PRetryAfterFail / PBaselineDouble 为用户行为参数，按题述 A/B 锚点
//     （只显示版二次点击占比约为完整链版的 2 倍）标定，见 DefaultParams
//     与 artifacts/activation-analysis.md 的复算。
type Params struct {
	Samples int   `json:"samples"` // 会话样本数
	Seed    int64 `json:"seed"`    // 固定随机种子，保证结果可复现

	PInitHidden       float64 `json:"pInitHidden"`       // 点击时主窗口隐藏/最小化占比
	PInitForeground   float64 `json:"pInitForeground"`   // 点击时主窗口已在前台占比
	PShowFail         float64 `json:"pShowFail"`         // show 环节调用失败概率
	PRaiseFail        float64 `json:"pRaiseFail"`        // raise 环节调用失败概率
	PActivateCallFail float64 `json:"pActivateCallFail"` // activate 调用本身失败概率
	PWMGrant          float64 `json:"pwmGrant"`          // WM 放行前台激活的概率
	PRaiseForeground  float64 `json:"pRaiseForeground"`  // raise 成功后附带获得前台的概率

	PRetryAfterFail float64 `json:"pRetryAfterFail"` // 前置失败后用户再次点击入口的概率
	PBaselineDouble float64 `json:"pBaselineDouble"` // 与成败无关的连点/抖动概率
}

// DefaultParams 返回核对实验的默认参数（N=20000，固定种子）。
func DefaultParams() Params {
	return Params{
		Samples:           20000,
		Seed:              20261207,
		PInitHidden:       0.10,
		PInitForeground:   0.05,
		PShowFail:         0.02,
		PRaiseFail:        0.08,
		PActivateCallFail: 0.01,
		PWMGrant:          0.80,
		PRaiseForeground:  0.30,
		PRetryAfterFail:   0.106,
		PBaselineDouble:   0.066,
	}
}

func (p Params) normalized() Params {
	if p.Samples <= 0 {
		p.Samples = DefaultParams().Samples
	}
	if p.PWMGrant <= 0 || p.PWMGrant > 1 {
		p.PWMGrant = DefaultParams().PWMGrant
	}
	clamp := func(v float64) float64 {
		if v < 0 {
			return 0
		}
		if v > 1 {
			return 1
		}
		return v
	}
	p.PInitHidden = clamp(p.PInitHidden)
	p.PInitForeground = clamp(p.PInitForeground)
	p.PShowFail = clamp(p.PShowFail)
	p.PRaiseFail = clamp(p.PRaiseFail)
	p.PActivateCallFail = clamp(p.PActivateCallFail)
	p.PWMGrant = clamp(p.PWMGrant)
	p.PRaiseForeground = clamp(p.PRaiseForeground)
	p.PRetryAfterFail = clamp(p.PRetryAfterFail)
	p.PBaselineDouble = clamp(p.PBaselineDouble)
	if p.PInitHidden+p.PInitForeground > 1 {
		p.PInitHidden = 1 - p.PInitForeground
	}
	return p
}

// Rate 是一个策略（两版之一或一条消融链）在 N 个会话上的统计。
type Rate struct {
	Name         string   `json:"name"`
	Steps        []string `json:"steps"`
	Samples      int      `json:"samples"`
	FrontFail    float64  `json:"frontFailRate"`    // 链结束时主窗口未前置占比
	SecondClick  float64  `json:"secondClickRate"`  // 发生二次点击的占比
	Flash        float64  `json:"flashRate"`        // 触发任务栏闪烁兜底的占比
	ActivationOK float64  `json:"activationOKRate"` // 链核验 BroughtFront 的占比（与 FrontFail 互补，供对照）
}

// AblationRow 是"完整链去掉一个环节"的消融结果。
type AblationRow struct {
	Removed   string  `json:"removed"`
	FrontFail float64 `json:"frontFailRate"`
	DeltaPP   float64 `json:"deltaVsFullPP"` // 相对完整链前置失败率的增量（百分点）
	Flash     float64 `json:"flashRate"`
}

// Report 是一次核对实验的完整结果。
type Report struct {
	Params           Params        `json:"params"`
	ShowOnly         Rate          `json:"showOnly"`
	FullChain        Rate          `json:"fullChain"`
	SecondClickRatio float64       `json:"secondClickRatio"` // ShowOnly.SecondClick / FullChain.SecondClick
	Ablation         []AblationRow `json:"ablation"`
}

// sample 是单个会话的一组配对随机抽样：同一组抽样会喂给所有策略，
// 保证策略间差值是配对比较，不受样本构成波动影响。
type sample struct {
	initHidden  bool
	initFG      bool
	showFail    bool
	raiseFail   bool
	actCallFail bool
	wmDeny      bool
	raiseFG     bool
	retry       bool
	dbl         bool
}

// scriptedWorld 同时实现 Stack 与 OSPort，把一次会话的抽样结果变成
// 链上各环节可观测的状态转移。它与生产用的 window.Manager + MemoryOS
// 遵循同一套语义：Show 改可见性、Focus 改栈顶、Activate 受 WM 策略约束、
// Foreground 回读真实前台、Flash 只计数。
type scriptedWorld struct {
	s          sample
	foreground string
	mapped     bool
	top        bool
	flashes    int
}

func newScriptedWorld(s sample) *scriptedWorld {
	w := &scriptedWorld{s: s}
	switch {
	case s.initFG:
		w.foreground = "main"
		w.mapped = true
		w.top = true
	case s.initHidden:
		w.mapped = false
	default:
		w.mapped = true
		w.top = false
	}
	return w
}

func (w *scriptedWorld) Show(id string) error {
	if w.s.showFail {
		return errScriptedStep
	}
	w.mapped = true
	return nil
}

func (w *scriptedWorld) Focus(id string) (string, error) {
	if w.s.raiseFail {
		return "", errScriptedStep
	}
	w.top = true
	if w.s.raiseFG {
		// 部分窗口系统在 raise 时顺带把窗口激活到前台。
		w.foreground = id
	}
	return id, nil
}

func (w *scriptedWorld) Activate(id string) error {
	if w.s.actCallFail {
		return errScriptedStep
	}
	if !w.mapped {
		return errUnmappedWindow
	}
	if w.s.wmDeny {
		// 焦点窃取防护：请求到达 WM，但前台不授予；链的 verify 会读到旧前台，
		// 随后 attend 触发闪烁——即线上看到的"任务栏图标闪一下"。
		return nil
	}
	w.foreground = id
	w.top = true
	return nil
}

func (w *scriptedWorld) Foreground() string { return w.foreground }
func (w *scriptedWorld) Flash(string)       { w.flashes++ }

// strategy 描述一个待评估的环节集合：active 为执行的环节名集合。
type strategy struct {
	name   string
	active map[string]bool
}

func variantStrategies() []strategy {
	all := map[string]bool{}
	for _, s := range Order() {
		all[s] = true
	}
	showOnly := map[string]bool{StepShow: true}
	return []strategy{
		{name: "show-only", active: showOnly},
		{name: "full-chain", active: all},
	}
}

func ablationStrategies() []strategy {
	out := make([]strategy, 0, len(Order()))
	for _, removed := range Order() {
		active := map[string]bool{}
		for _, s := range Order() {
			if s != removed {
				active[s] = true
			}
		}
		out = append(out, strategy{name: removed, active: active})
	}
	return out
}

func skipSet(active map[string]bool) map[string]bool {
	skip := map[string]bool{}
	for _, s := range Order() {
		if !active[s] {
			skip[s] = true
		}
	}
	return skip
}

// outcome 是一个会话在某策略下的核对结果。
type outcome struct {
	front       bool
	flashed     bool
	secondClick bool
	chainOK     bool
}

func evaluateSample(s sample, st strategy) outcome {
	w := newScriptedWorld(s)
	ch := &Chain{stack: w, os: w, now: time.Now}
	res := ch.run("main", Source{Kind: SourceCheck, ID: st.name}, skipSet(st.active))
	front := w.foreground == "main"
	return outcome{
		front:       front,
		flashed:     w.flashes > 0,
		chainOK:     res.BroughtFront,
		secondClick: s.dbl || (!front && s.retry),
	}
}

// RunExperiment 跑两版并排 + 五个单步缺失消融，返回全部占比。
// 同一批样本配对喂给所有策略；固定种子使结果逐位可复现。
func RunExperiment(p Params) Report {
	p = p.normalized()
	rng := rand.New(rand.NewSource(p.Seed))

	drawSample := func() sample {
		u := rng.Float64()
		s := sample{}
		switch {
		case u < p.PInitHidden:
			s.initHidden = true
		case u < p.PInitHidden+p.PInitForeground:
			s.initFG = true
		default:
		}
		s.showFail = rng.Float64() < p.PShowFail
		s.raiseFail = rng.Float64() < p.PRaiseFail
		s.actCallFail = rng.Float64() < p.PActivateCallFail
		s.wmDeny = rng.Float64() > p.PWMGrant
		s.raiseFG = rng.Float64() < p.PRaiseForeground
		s.retry = rng.Float64() < p.PRetryAfterFail
		s.dbl = rng.Float64() < p.PBaselineDouble
		return s
	}

	// 先把 N 个样本全部抽出，再让每个策略复用同一批样本，
	// 保证策略间差值是配对比较，不受样本构成波动影响。
	samples := make([]sample, p.Samples)
	for i := range samples {
		samples[i] = drawSample()
	}

	tallyPaired := func(st strategy) Rate {
		r := Rate{Name: st.name, Samples: p.Samples, Steps: activeSteps(st.active)}
		var fail, second, flash, ok int
		for _, s := range samples {
			o := evaluateSample(s, st)
			if !o.front {
				fail++
			}
			if o.secondClick {
				second++
			}
			if o.flashed {
				flash++
			}
			if o.chainOK {
				ok++
			}
		}
		n := float64(p.Samples)
		r.FrontFail = float64(fail) / n
		r.SecondClick = float64(second) / n
		r.Flash = float64(flash) / n
		r.ActivationOK = float64(ok) / n
		return r
	}

	variants := variantStrategies()
	showOnly := tallyPaired(variants[0])
	full := tallyPaired(variants[1])

	rep := Report{
		Params:    p,
		ShowOnly:  showOnly,
		FullChain: full,
		Ablation:  make([]AblationRow, 0, len(Order())),
	}
	if full.SecondClick > 0 {
		rep.SecondClickRatio = showOnly.SecondClick / full.SecondClick
	}
	for _, st := range ablationStrategies() {
		r := tallyPaired(st)
		rep.Ablation = append(rep.Ablation, AblationRow{
			Removed:   st.name,
			FrontFail: r.FrontFail,
			DeltaPP:   (r.FrontFail - full.FrontFail) * 100,
			Flash:     r.Flash,
		})
	}
	return rep
}

// activeSteps 按 Order 的固定顺序返回策略实际执行的环节。
func activeSteps(active map[string]bool) []string {
	out := make([]string, 0, len(Order()))
	for _, s := range Order() {
		if active[s] {
			out = append(out, s)
		}
	}
	return out
}
