package glass

import (
	"sync"
	"time"
)

// 默认探测时限：需求要求一秒内给出结论，超时按不支持处理。
const DefaultProbeTimeout = time.Second

// 默认缓存有效期。
const DefaultCacheTTL = 30 * 24 * time.Hour

// Detector 由平台层实现，分两层提供环境信息：
//   - Fingerprint 只取平台与版本，便宜且同步，用于判断缓存是否可用；
//   - DetectStable 做完整稳定探测（加载 dll、查符号），允许慢，结论可长期缓存；
//   - RuntimeCheck 复核合成器、透明表面、GPU、高对比度等易变条件，
//     每次启动都要跑，但要求是廉价查询。
type Detector interface {
	Fingerprint() (appVersion string, env Env)
	DetectStable() (Env, error)
	RuntimeCheck() (RuntimeEnv, error)
}

// 裁决结论的来源，用于审计与排障。
type Source string

const (
	// SourceOverride 用户手动开关覆盖了自动裁决。
	SourceOverride Source = "override"
	// SourceCache 稳定结论命中跨启动缓存，只补做了运行时复核。
	SourceCache Source = "cache"
	// SourceProbe 稳定条件本次实时探测成功。
	SourceProbe Source = "probe"
	// SourceTimeout 探测或运行时复核超过时限，按不支持处理。
	SourceTimeout Source = "timeout"
	// SourceError 探测流程报错，按不支持处理。
	SourceError Source = "error"
)

// Override 是用户的手动开关状态。
type Override string

const (
	// OverrideAuto 跟随系统能力自动裁决（默认）。
	OverrideAuto Override = "auto"
	// OverrideOn 强行开启毛玻璃，即使探测判不支持。
	OverrideOn Override = "on"
	// OverrideOff 强行关闭，永远走实心底。
	OverrideOff Override = "off"
)

// Decision 是一次样式裁决。
type Decision struct {
	Style     Style
	Supported bool
	Source    Source
	Result    Result
	// Overridden 表示最终样式来自手动开关而非能力裁决。
	Overridden bool
}

// Cached 是落盘的稳定探测结果，带失效判定所需的元数据。
// 只缓存版本与接口符号这类稳定事实，绝不缓存合成器/GPU 等易变条件。
type Cached struct {
	AppVersion  string
	Fingerprint string
	ProbedAt    time.Time
	// Stable 只含版本与接口两道闸的结论。
	Stable Result
}

// CacheStore 是跨启动的探测结果缓存。
type CacheStore interface {
	Load() (*Cached, bool)
	Save(*Cached) error
}

// OverrideStore 持久化用户的手动开关。
type OverrideStore interface {
	Load() Override
	Save(Override) error
}

// Service 串起缓存、限时探测与手动开关，是窗口取材质样式的唯一入口。
type Service struct {
	detector Detector
	cache    CacheStore
	prefs    OverrideStore
	timeout  time.Duration
	ttl      time.Duration
	now      func() time.Time

	mu  sync.Mutex
	mem *Cached // 进程内缓存，命中后本进程不再做稳定探测
}

// NewService 组装裁决器。cache 或 prefs 为 nil 时用内存实现，
// 进程重启即失效，主要给测试与无盘环境用。
func NewService(d Detector, cache CacheStore, prefs OverrideStore) *Service {
	if cache == nil {
		cache = NewMemCache()
	}
	if prefs == nil {
		prefs = NewMemPrefs()
	}
	return &Service{
		detector: d,
		cache:    cache,
		prefs:    prefs,
		timeout:  DefaultProbeTimeout,
		ttl:      DefaultCacheTTL,
		now:      time.Now,
	}
}

// SetTimeout 调整探测时限，<=0 入参返回参数错误。
func (s *Service) SetTimeout(d time.Duration) error {
	if d <= 0 {
		return ErrBadTimeout
	}
	s.timeout = d
	return nil
}

// Resolve 给出本次启动的材质裁决：
//  1. 手动开关优先，on/off 直接定样式，auto 才进入能力流程；
//  2. 稳定条件（版本+接口）走进程内/磁盘缓存，按版本、指纹、TTL 校验；
//  3. 易变运行时条件每次启动限时复核，不做长期缓存；
//  4. 稳定探测超时或报错按不支持处理且不写缓存，避免一次偶发慢调用
//     造成永久降级；运行时复核失败同样按不支持处理。
func (s *Service) Resolve() Decision {
	if ov := s.prefs.Load(); ov != OverrideAuto {
		return Decision{
			Style:      overrideStyle(ov),
			Supported:  ov == OverrideOn,
			Source:     SourceOverride,
			Overridden: true,
		}
	}

	appVer, env := s.detector.Fingerprint()
	fp := env.Fingerprint()

	stable, src := s.resolveStable(appVer, fp)
	if !stable.Supported {
		// 稳定条件不过，运行时复核没有意义，直接给降级结论。
		return Decision{Style: StyleSolid, Supported: false, Source: src, Result: stable}
	}

	rt, ok := s.timedRuntime()
	if !ok {
		r := unsupportedResult(s.timeout, true, "运行时条件复核超时，按不支持处理")
		return Decision{Style: StyleSolid, Supported: false, Source: SourceTimeout, Result: r}
	}
	final := MergeRuntime(stable, rt)
	return Decision{Style: final.Style(), Supported: final.Supported, Source: src, Result: final}
}

// resolveStable 先查缓存，未命中再限时做稳定探测。
func (s *Service) resolveStable(appVer, fp string) (Result, Source) {
	if c, ok := s.lookupCache(appVer, fp); ok {
		return c, SourceCache
	}

	type probeMsg struct {
		env Env
		err error
	}
	done := make(chan probeMsg, 1)
	start := s.now()
	go func() {
		e, err := s.detector.DetectStable()
		done <- probeMsg{e, err}
	}()
	select {
	case msg := <-done:
		d := s.now().Sub(start)
		if msg.err != nil {
			return unsupportedResult(d, false, "稳定探测报错："+msg.err.Error()), SourceError
		}
		r := ProbeStable(msg.env)
		r.Duration = d
		if r.Supported {
			// 只缓存确定性的支持结论。不支持不缓存：接口缺失、合成器故障
			// 等情况可能在系统修复/驱动升级后恢复，每次启动重探能自动回到
			// 毛玻璃；而超时/错误在另一分支返回，本就不会走到这里。
			s.storeCache(&Cached{
				AppVersion:  appVer,
				Fingerprint: fp,
				ProbedAt:    s.now(),
				Stable:      r,
			})
		}
		return r, SourceProbe
	case <-time.After(s.timeout):
		return unsupportedResult(s.timeout, true,
			"稳定探测超过 "+s.timeout.String()+"，按不支持处理"), SourceTimeout
	}
}

// timedRuntime 在时限内完成易变条件复核。
func (s *Service) timedRuntime() (RuntimeEnv, bool) {
	type msg struct {
		rt  RuntimeEnv
		err error
	}
	done := make(chan msg, 1)
	go func() {
		rt, err := s.detector.RuntimeCheck()
		done <- msg{rt, err}
	}()
	select {
	case m := <-done:
		if m.err != nil {
			// 复核报错无法确认运行时条件，按不支持处理。
			return RuntimeEnv{}, false
		}
		return m.rt, true
	case <-time.After(s.timeout):
		return RuntimeEnv{}, false
	}
}

func unsupportedResult(d time.Duration, timedOut bool, reason string) Result {
	return Result{
		Supported: false,
		TimedOut:  timedOut,
		Duration:  d,
		Checks: []Check{{
			Cap:    CapOSVersion,
			OK:     false,
			Reason: reason,
		}},
	}
}

// lookupCache 先查进程内，再查磁盘，全部通过版本/指纹/TTL 校验才算命中。
func (s *Service) lookupCache(appVer, fp string) (Result, bool) {
	s.mu.Lock()
	mem := s.mem
	s.mu.Unlock()
	if mem != nil && valid(mem, appVer, fp, s.now(), s.ttl) {
		return mem.Stable, true
	}
	disk, ok := s.cache.Load()
	if !ok || !valid(disk, appVer, fp, s.now(), s.ttl) {
		return Result{}, false
	}
	s.mu.Lock()
	s.mem = disk
	s.mu.Unlock()
	return disk.Stable, true
}

func (s *Service) storeCache(c *Cached) {
	s.mu.Lock()
	s.mem = c
	s.mu.Unlock()
	_ = s.cache.Save(c) // 落盘失败不影响本次裁决，下次启动重探即可
}

// SetOverride 改变手动开关并持久化，非法值返回参数错误。
func (s *Service) SetOverride(o Override) error {
	switch o {
	case OverrideAuto, OverrideOn, OverrideOff:
	default:
		return ErrBadOverride
	}
	return s.prefs.Save(o)
}

// Override 读回当前手动开关。
func (s *Service) Override() Override {
	return s.prefs.Load()
}

func valid(c *Cached, appVer, fp string, now time.Time, ttl time.Duration) bool {
	if c == nil || c.AppVersion != appVer || c.Fingerprint != fp {
		return false
	}
	return now.Sub(c.ProbedAt) <= ttl
}

func overrideStyle(o Override) Style {
	if o == OverrideOn {
		return StyleGlass
	}
	return StyleSolid
}
