package wake

import (
	"math/rand"
	"sort"
	"time"
)

// Config 是对照实验的参数（全部固定，保证 artifacts JSON 可重复）。
type Config struct {
	Seed          int64
	CloseSec      float64 // 合盖时刻（已运行时长）
	SleepSec      float64 // 休眠时长（事故观测：晚了十几秒 -> 15s）
	HorizonSec    float64 // 唤醒后观测窗
	CollisionMS   int64   // 任务级错峰碰撞窗 ε
	DrainSec      float64 // 推荐策略的有界错峰拉平窗口
	BinMS         int64   // 时间片口径桶宽
	StaggerN      int     // 错峰总体任务数
	CoalesceWinMS int64   // 多源信号汇聚窗
}

// DefaultConfig 返回与报告口径一致的默认参数（固定种子 20261207）。
func DefaultConfig() Config {
	return Config{
		Seed:          20261207,
		CloseSec:      10,
		SleepSec:      15,
		HorizonSec:    120,
		CollisionMS:   250,
		DrainSec:      12,
		BinMS:         1000,
		StaggerN:      40,
		CoalesceWinMS: 3000,
	}
}

// EventSetRow 是事件集合的机器可读行。
type EventSetRow struct {
	Kind         string `json:"kind"`
	Tier         string `json:"tier"`
	Title        string `json:"title"`
	PlatformMap  string `json:"platform_map"`
	FallbackOnly bool   `json:"fallback_only"`
}

// DriftRow 是一类定时器的漂移核对结果。
type DriftRow struct {
	Class               string  `json:"class"`
	Module              string  `json:"module"`
	ScaleMS             int64   `json:"scale_ms"`
	ScaleLabel          string  `json:"scale_label"`
	NominalFirstMS      int64   `json:"nominal_first_ms"`
	MissedSlots         int     `json:"missed_slots"`
	LegacyFirstActualMS int64   `json:"legacy_first_actual_ms"`
	LegacyDriftMS       int64   `json:"legacy_drift_ms"`
	DriftOverScalePct   float64 `json:"drift_over_scale_pct"`
	DriftOverSleepPct   float64 `json:"drift_over_sleep_pct"`
	PersistentShift     bool    `json:"persistent_shift"`
	LegacyFiresMS       []int64 `json:"legacy_post_wake_fires_ms"`
	FixedFiresMS        []int64 `json:"fixed_realigned_fires_ms"`
	FixedSteadyDriftMS  int64   `json:"fixed_steady_drift_ms"`
}

// RegistrationRow 是“模块是否登记唤醒”的消融。
type RegistrationRow struct {
	Module        string `json:"module"`
	Class         string `json:"class"`
	Registered    bool   `json:"registered"`
	SteadyDriftMS int64  `json:"steady_drift_ms"`
	UsesOldTime   bool   `json:"uses_old_time"`
}

// StaggerArm 是一种做法的错峰度量。
type StaggerArm struct {
	Policy         string  `json:"policy"`
	StaggerTasks   int     `json:"stagger_tasks"`
	StaggerShare   float64 `json:"stagger_share"`
	MaxConcurrency int     `json:"max_first_fire_cluster"`
	FirstOffsetsMS []int64 `json:"first_offsets_ms"`
}

// StaggerReport 是补齐 vs 不补齐的错峰对照。
type StaggerReport struct {
	N             int          `json:"n"`
	CollisionMS   int64        `json:"collision_ms"`
	DrainMS       int64        `json:"drain_ms"`
	Arms          []StaggerArm `json:"arms"`
	HeadlineRatio float64      `json:"headline_ratio"`
	HeadlinePair  string       `json:"headline_pair"`
	SeedSweep     []SeedPoint  `json:"seed_sweep"`
}

// SeedPoint 是换种子后的稳健性核对。
type SeedPoint struct {
	Seed           int64   `json:"seed"`
	LegacyShare    float64 `json:"legacy_share"`
	StaggeredShare float64 `json:"staggered_share"`
	Ratio          float64 `json:"ratio"`
}

// ExactlyOnceReport 记录多源汇聚与广播恰好一次的可执行核对。
type ExactlyOnceReport struct {
	RawSignals          int      `json:"raw_signals"`
	SignalKinds         []string `json:"signal_kinds"`
	Episodes            int      `json:"episodes"`
	EpisodeSources      []string `json:"episode_sources"`
	JumpsConstructed    int      `json:"jumps_constructed"`
	ModulesRegistered   int      `json:"modules_registered"`
	CallsPerModule      []int    `json:"calls_per_module"`
	TotalDeliveries     int      `json:"total_deliveries"`
	DuplicateSuppressed int      `json:"duplicate_jumps_suppressed"`
	DetectorEmitted     int64    `json:"detector_emitted"`
}

// RegistryReport 记录登记表注册/注销生命周期核对。
type RegistryReport struct {
	RegisteredModules    int  `json:"registered_modules"`
	UnloadedModules      int  `json:"unloaded_modules"`
	BusLenAfterUnload    int  `json:"bus_len_after_unload"`
	StaleCallsProper     int  `json:"stale_handler_calls_after_unload"`
	GrowOnlyStaleCalls   int  `json:"grow_only_stale_calls"`
	RepeatedUnregisterOK bool `json:"repeated_unregister_ok"`
}

// Report 是仿真台的完整机器可读结果。
type Report struct {
	Seed         int64             `json:"seed"`
	Params       Config            `json:"params"`
	EventSet     []EventSetRow     `json:"event_set"`
	ExactlyOnce  ExactlyOnceReport `json:"exactly_once"`
	Registry     RegistryReport    `json:"registry_lifecycle"`
	Drift        []DriftRow        `json:"drift_by_class"`
	Registration []RegistrationRow `json:"registration_ablation"`
	Stagger      StaggerReport     `json:"stagger_compare"`
	SleepSweep   []SleepPoint      `json:"sleep_sweep_drift"`
}

// SleepPoint 是休眠时长扫描（以 interval P=10s 为代表）。
type SleepPoint struct {
	SleepSec           float64 `json:"sleep_sec"`
	LegacyDriftMS      int64   `json:"legacy_drift_ms"`
	DriftOverPeriodPct float64 `json:"drift_over_period_pct"`
	Detected           bool    `json:"jump_detected_min_1s"`
}

// Run 执行全部对照实验并返回报告。
func Run(cfg Config) *Report {
	C := secs(cfg.CloseSec)
	S := secs(cfg.SleepSec)
	W := C + S
	H := secs(cfg.HorizonSec)
	eps := cfg.CollisionMS * int64(time.Millisecond)
	drain := secs(cfg.DrainSec)
	bin := cfg.BinMS * int64(time.Millisecond)
	coalesceWin := cfg.CoalesceWinMS * int64(time.Millisecond)

	r := &Report{Seed: cfg.Seed, Params: cfg}
	for _, e := range EventSet {
		tier := "required"
		if e.Tier == TierRecommended {
			tier = "recommended"
		}
		r.EventSet = append(r.EventSet, EventSetRow{
			Kind: string(e.Kind), Tier: tier, Title: e.Title,
			PlatformMap: e.PlatformMap, FallbackOnly: e.FallbackOnly,
		})
	}

	r.ExactlyOnce = runExactlyOnce(coalesceWin)
	r.Registry = runRegistryLifecycle()
	r.Drift = runDriftTable(C, S, W, H)
	r.Registration = runRegistrationAblation(C, S)
	r.Stagger = runStagger(cfg, C, S, W, eps, drain, bin)
	r.SleepSweep = runSleepSweep(C)
	return r
}

func runExactlyOnce(coalesceWin int64) ExactlyOnceReport {
	// 一次合盖唤醒，六个规范事件在 3s 汇聚窗内先后到达。
	base := int64(25 * time.Second)
	offsets := []int64{0, 200, 400, 800, 1200, 1600} // ms
	kinds := AllEvents()
	signals := make([]Signal, 0, len(kinds))
	for i, k := range kinds {
		signals = append(signals, Signal{
			Kind: k, AtWall: base + offsets[i]*int64(time.Millisecond),
			AtMono: int64(10*time.Second) + offsets[i]*int64(time.Millisecond),
		})
	}
	eps := CoalesceSignals(signals, coalesceWin)

	bus := NewBus()
	calls := make([]int, 5)
	modules := []string{"window", "ipc", "tray", "update", "accessibility"}
	subs := make([]*Subscription, len(modules))
	for i, m := range modules {
		i := i
		subs[i] = bus.Register(m, func(Jump) { calls[i]++ })
	}

	rep := ExactlyOnceReport{
		RawSignals:        len(signals),
		Episodes:          len(eps),
		ModulesRegistered: len(modules),
	}
	for _, k := range kinds {
		rep.SignalKinds = append(rep.SignalKinds, string(k))
	}
	if len(eps) == 1 {
		for _, k := range eps[0].Sources {
			rep.EpisodeSources = append(rep.EpisodeSources, string(k))
		}
		j := Jump{Seq: 1, AtWall: base, Gap: int64(15 * time.Second),
			Sources: eps[0].Sources, ID: "jump-1"}
		n := bus.Broadcast(j)
		rep.JumpsConstructed = 1
		rep.TotalDeliveries = n
		// 重复广播同一 Jump：必须被 ID 去重压制。
		again := bus.Broadcast(j)
		_ = again
		rep.DuplicateSuppressed = int(bus.Stats().DuplicateJumps)
	}
	for _, c := range calls {
		rep.CallsPerModule = append(rep.CallsPerModule, c)
	}

	// 探测器路径：虚拟时钟经历 15s 休眠，验证无平台事件时也恰好发射一次。
	vc := NewVirtualClock()
	vc.AdvanceRunning(time.Duration(10 * time.Second))
	dbus := NewBus()
	det := NewDetector(dbus, vc, 0)
	det.Observe(EventClockJump) // 首次基线
	vc.Suspend(15 * time.Second)
	j, ok := det.Observe(EventClockJump)
	_ = j
	if ok {
		// 其余来源随后到达，时钟已重新基线，不得再发。
		vc.AdvanceRunning(2 * time.Second)
		det.Observe(EventSystemResume, EventUnlock, EventWindowVisible)
		det.Observe(EventWindowFocus, EventPageShow)
	}
	rep.DetectorEmitted = det.Emitted()
	_ = subs
	return rep
}

// growOnlyRegistry 是“登记表只增不减”的反面教材：注销是空操作。
type growOnlyRegistry struct {
	handlers map[string]Handler
}

func (g *growOnlyRegistry) register(name string, h Handler) { g.handlers[name] = h }
func (g *growOnlyRegistry) broadcast(j Jump) int {
	n := 0
	for _, h := range g.handlers {
		h(j)
		n++
	}
	return n
}

func runRegistryLifecycle() RegistryReport {
	bus := NewBus()
	calls := map[string]int{}
	mk := func(name string) Handler {
		return func(Jump) { calls[name]++ }
	}
	sA := bus.Register("module-a", mk("module-a"))
	sB := bus.Register("module-b", mk("module-b"))
	sC := bus.Register("module-c", mk("module-c"))

	j1 := Jump{Seq: 1, ID: "jump-1", Gap: int64(15 * time.Second)}
	bus.Broadcast(j1) // A/B/C 各 1

	// module-b 卸载：必须注销；重复注销必须幂等且不 panic。
	sB.Unregister()
	sB.Unregister()
	rep := RegistryReport{
		RegisteredModules:    3,
		UnloadedModules:      1,
		BusLenAfterUnload:    bus.Len(),
		RepeatedUnregisterOK: !sB.Active() && sA.Active() && sC.Active(),
	}

	j2 := Jump{Seq: 2, ID: "jump-2", Gap: int64(15 * time.Second)}
	bus.Broadcast(j2)                            // 只剩 A/C
	rep.StaleCallsProper = calls["module-b"] - 1 // 第一次广播的 1 次之外不应再有
	if rep.StaleCallsProper < 0 {
		rep.StaleCallsProper = 0
	}

	// 对照：只增不减的登记表里，卸载模块的旧回调仍被触发（误触发）。
	grow := &growOnlyRegistry{handlers: map[string]Handler{}}
	gcalls := map[string]int{}
	grow.register("module-b", func(Jump) { gcalls["module-b"]++ })
	grow.register("module-a", func(Jump) { gcalls["module-a"]++ })
	grow.broadcast(j1)
	// 模拟“卸载”但登记表不删除（错误做法）。
	grow.broadcast(j2)
	rep.GrowOnlyStaleCalls = gcalls["module-b"] - 1
	_ = sA
	_ = sC
	return rep
}

func runDriftTable(C, S, W, H int64) []DriftRow {
	sleepSec := float64(S) / float64(time.Second)
	horizonEnd := W + H
	specs := []Spec{
		{ID: "heartbeat", Module: "ipc", Class: ClassInterval, Period: secs(10), Phase: secs(3), Scale: secs(10), ScaleLabel: "period=10s"},
		{ID: "ipc-timeout", Module: "ipc", Class: ClassTimeout, Deadline: secs(12), Scale: secs(12), ScaleLabel: "timeout=12s"},
		{ID: "resize-debounce", Module: "window", Class: ClassDebounce, Deadline: ms(10300), Scale: ms(500), ScaleLabel: "debounce=0.5s"},
		{ID: "pointer-throttle", Module: "dropzone", Class: ClassThrottle, Period: secs(1), Phase: ms(200), Scale: secs(1), ScaleLabel: "period=1s"},
		{ID: "rollout-plan", Module: "update", Class: ClassSchedule, Period: secs(15), Phase: secs(5), Scale: secs(15), ScaleLabel: "period=15s"},
	}
	rows := make([]DriftRow, 0, len(specs))
	for _, sp := range specs {
		missed := MissedSlots(sp, C, W)
		g := NominalFirstAfterClose(sp, C)
		legacyFirst := LegacyActualFirst(sp, C, S)
		row := DriftRow{
			Class:               string(sp.Class),
			Module:              sp.Module,
			ScaleMS:             sp.Scale / int64(time.Millisecond),
			ScaleLabel:          sp.ScaleLabel,
			NominalFirstMS:      g / int64(time.Millisecond),
			MissedSlots:         len(missed),
			LegacyFirstActualMS: legacyFirst / int64(time.Millisecond),
			LegacyDriftMS:       S / int64(time.Millisecond),
			DriftOverScalePct:   float64(S) / float64(sp.Scale) * 100,
			DriftOverSleepPct:   100, // 漏监听时漂移量恰为整个休眠缺口
			PersistentShift:     sp.Class != ClassTimeout && sp.Class != ClassDebounce,
		}
		// 唤醒后观测窗内 legacy 的实际发射（平移网格）与固定重对齐后的发射。
		switch sp.Class {
		case ClassTimeout, ClassDebounce:
			row.LegacyFiresMS = []int64{legacyFirst / int64(time.Millisecond)}
			row.FixedFiresMS = []int64{W / int64(time.Millisecond)} // Jump 到达即回收补发
			row.FixedSteadyDriftMS = 0
		default:
			for _, gp := range GridPointsIn(sp.Phase, sp.Period, C, horizonEnd-S) {
				a := gp + S
				if a >= W && a <= horizonEnd {
					row.LegacyFiresMS = append(row.LegacyFiresMS, a/int64(time.Millisecond))
				}
			}
			for _, gp := range GridPointsIn(sp.Phase, sp.Period, W, horizonEnd) {
				row.FixedFiresMS = append(row.FixedFiresMS, gp/int64(time.Millisecond))
			}
			row.FixedSteadyDriftMS = 0
		}
		rows = append(rows, row)
	}
	_ = sleepSec
	return rows
}

func runRegistrationAblation(C, S int64) []RegistrationRow {
	// 6 个模块各自拥有周期定时器；前 4 个登记 Jump，后 2 个漏登记。
	mods := []struct {
		module   string
		class    TimerClass
		period   float64
		phase    float64
		register bool
	}{
		{"window", ClassInterval, 10, 3, true},
		{"ipc", ClassInterval, 2, 0.4, true},
		{"tray", ClassInterval, 5, 1.2, true},
		{"update", ClassSchedule, 15, 5, true},
		{"accessibility", ClassInterval, 1, 0.2, false}, // 漏登记：一直用旧时间
		{"dropzone", ClassThrottle, 1, 0.7, false},      // 漏登记
	}
	rows := make([]RegistrationRow, 0, len(mods))
	for _, m := range mods {
		sp := Spec{ID: m.module, Module: m.module, Class: m.class,
			Period: secs(m.period), Phase: secs(m.phase), Scale: secs(m.period)}
		row := RegistrationRow{Module: m.module, Class: string(m.class), Registered: m.register}
		if m.register {
			// 已登记：Jump 驱动回到真实墙钟相位网格，唤醒后稳态漂移为 0。
			row.SteadyDriftMS = 0
			row.UsesOldTime = false
		} else {
			// 漏登记：legacy 模型下首次（及之后每次）发射相对名义网格的平移恰为 S。
			d := LegacyActualFirst(sp, C, S) - NominalFirstAfterClose(sp, C)
			row.SteadyDriftMS = d / int64(time.Millisecond)
			row.UsesOldTime = true
		}
		rows = append(rows, row)
	}
	return rows
}

// staggerTask 是错峰实验里的一个周期任务。
type staggerTask struct {
	id    string
	group string
	pos   int
	p     int64
	phi   int64
}

func buildStaggerTasks(seed int64, n int) []staggerTask {
	r := rand.New(rand.NewSource(seed))
	groups := []struct {
		name  string
		pool  []int64 // 纳秒
		count int
	}{
		{"interval", []int64{secs(1), secs(2), secs(5), secs(10)}, 14},
		{"throttle", []int64{ms(200), ms(500), secs(1), secs(2)}, 12},
		{"debounce", []int64{ms(250), ms(500), secs(1)}, 8},
		{"schedule", []int64{secs(15), secs(30), secs(60)}, 6},
	}
	tasks := make([]staggerTask, 0, n)
	idx := 0
	for _, g := range groups {
		for k := 0; k < g.count && idx < n; k++ {
			p := g.pool[r.Intn(len(g.pool))]
			phi := r.Int63n(p)
			tasks = append(tasks, staggerTask{
				id:    string(rune('A'+idx/26)) + string(rune('a'+idx%26)) + "-" + itoa(uint64(idx)),
				group: g.name, pos: idx, p: p, phi: phi,
			})
			idx++
		}
	}
	return tasks
}

func firstsForArm(tasks []staggerTask, arm Policy, C, S, W, eps, drain int64) []int64 {
	n := len(tasks)
	out := make([]int64, 0, n)
	for _, t := range tasks {
		sp := Spec{ID: t.id, Class: ClassInterval, Period: t.p, Phase: t.phi}
		switch arm {
		case PolicyLegacy:
			out = append(out, LegacyActualFirst(sp, C, S))
		case PolicyCatchAll:
			if len(MissedSlots(sp, C, W)) > 0 {
				out = append(out, W)
			} else {
				out = append(out, W+t.p)
			}
		case PolicyCoalesce:
			if len(MissedSlots(sp, C, W)) > 0 {
				out = append(out, W)
			} else {
				out = append(out, WallRealignFirst(sp, W))
			}
		case PolicyStaggered:
			// 推荐做法：Jump 驱动后，每个模块的唤醒重同步（合并补发或网格
			// 重对齐）都落入按登记序在 drain 窗口内均匀分配的错峰槽，
			// 步长 drain/n —— 这是唤醒惊群的标准削峰手段。
			off := int64(t.pos) * drain / int64(n)
			out = append(out, W+off)
		case PolicyWallGrid:
			out = append(out, WallRealignFirst(sp, W))
		}
	}
	return out
}

func maxCluster(firsts []int64, eps int64) int {
	// 贪心最近邻簇（排序后与簇尾距离 < eps 同簇），返回最大簇大小。
	sorted := append([]int64(nil), firsts...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })
	maxc, cur := 1, 1
	for i := 1; i < len(sorted); i++ {
		if sorted[i]-sorted[i-1] < eps {
			cur++
			if cur > maxc {
				maxc = cur
			}
		} else {
			cur = 1
		}
	}
	return maxc
}

func runStagger(cfg Config, C, S, W, eps, drain, bin int64) StaggerReport {
	tasks := buildStaggerTasks(cfg.Seed, cfg.StaggerN)
	arms := []Policy{PolicyLegacy, PolicyCatchAll, PolicyCoalesce, PolicyStaggered, PolicyWallGrid}
	rep := StaggerReport{N: len(tasks), CollisionMS: cfg.CollisionMS, DrainMS: int64(cfg.DrainSec * 1000)}
	shares := map[Policy]float64{}
	for _, arm := range arms {
		firsts := firstsForArm(tasks, arm, C, S, W, eps, drain)
		iso, share := NearestIsolation(firsts, eps)
		offs := make([]int64, len(firsts))
		for i, x := range firsts {
			offs[i] = (x - W) / int64(time.Millisecond)
		}
		sort.Slice(offs, func(i, j int) bool { return offs[i] < offs[j] })
		rep.Arms = append(rep.Arms, StaggerArm{
			Policy: string(arm), StaggerTasks: iso, StaggerShare: share,
			MaxConcurrency: maxCluster(firsts, eps), FirstOffsetsMS: offs,
		})
		shares[arm] = share
	}
	legacy := shares[PolicyLegacy]
	rec := shares[PolicyStaggered]
	if legacy > 0 {
		rep.HeadlineRatio = rec / legacy
	}
	rep.HeadlinePair = "staggered-catchup / legacy-no-listener"

	// 种子稳健性扫描：同样的设计换种子，结论方向与量级不变。
	for _, seed := range []int64{1, 2, 3, 4, 5} {
		ts := buildStaggerTasks(seed, cfg.StaggerN)
		lf := firstsForArm(ts, PolicyLegacy, C, S, W, eps, drain)
		sf := firstsForArm(ts, PolicyStaggered, C, S, W, eps, drain)
		_, ls := NearestIsolation(lf, eps)
		_, ss := NearestIsolation(sf, eps)
		sp := SeedPoint{Seed: seed, LegacyShare: ls, StaggeredShare: ss}
		if ls > 0 {
			sp.Ratio = ss / ls
		}
		rep.SeedSweep = append(rep.SeedSweep, sp)
	}
	_ = bin
	return rep
}

func runSleepSweep(C int64) []SleepPoint {
	out := make([]SleepPoint, 0, 6)
	for _, s := range []float64{5, 10, 15, 20, 30, 60} {
		S := secs(s)
		sp := Spec{Class: ClassInterval, Period: secs(10), Phase: secs(3), Scale: secs(10)}
		d := LegacyActualFirst(sp, C, S) - NominalFirstAfterClose(sp, C)
		out = append(out, SleepPoint{
			SleepSec:           s,
			LegacyDriftMS:      d / int64(time.Millisecond),
			DriftOverPeriodPct: float64(S) / float64(sp.Period) * 100,
			Detected:           S >= MinJump,
		})
	}
	return out
}
