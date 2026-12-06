package glass

import (
	"errors"
	"sync"
	"testing"
	"time"
)

// fakeDetector 是可控的平台层替身。字段加锁是因为超时裁决返回后，
// 旧探测 goroutine 可能仍在运行并访问这些字段。
type fakeDetector struct {
	mu           sync.Mutex
	appVer       string
	env          Env
	stableDelay  time.Duration
	runtimeDelay time.Duration
	stableErr    error
	runtimeErr   error
	stableCalls  int
	rtCalls      int
	// runtimeOverride 非 nil 时 RuntimeCheck 返回它而不是从 env 推导，
	// 用于模拟“稳定条件没变、但运行时条件变了”。
	runtimeOverride *RuntimeEnv
}

func (f *fakeDetector) Fingerprint() (string, Env) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.appVer, f.env
}

func (f *fakeDetector) DetectStable() (Env, error) {
	f.mu.Lock()
	f.stableCalls++
	delay, err, env := f.stableDelay, f.stableErr, f.env
	f.mu.Unlock()
	if delay > 0 {
		time.Sleep(delay)
	}
	return env, err
}

func (f *fakeDetector) RuntimeCheck() (RuntimeEnv, error) {
	f.mu.Lock()
	f.rtCalls++
	delay, err, env, override := f.runtimeDelay, f.runtimeErr, f.env, f.runtimeOverride
	f.mu.Unlock()
	if delay > 0 {
		time.Sleep(delay)
	}
	if err != nil {
		return RuntimeEnv{}, err
	}
	if override != nil {
		return *override, nil
	}
	return RuntimeFrom(env), nil
}

func (f *fakeDetector) setStableDelay(d time.Duration) {
	f.mu.Lock()
	f.stableDelay = d
	f.mu.Unlock()
}

func (f *fakeDetector) setRuntimeDelay(d time.Duration) {
	f.mu.Lock()
	f.runtimeDelay = d
	f.mu.Unlock()
}

func (f *fakeDetector) setStableErr(err error) {
	f.mu.Lock()
	f.stableErr = err
	f.mu.Unlock()
}

func (f *fakeDetector) setRuntimeErr(err error) {
	f.mu.Lock()
	f.runtimeErr = err
	f.mu.Unlock()
}

func (f *fakeDetector) setEnv(env Env) {
	f.mu.Lock()
	f.env = env
	f.mu.Unlock()
}

func (f *fakeDetector) setAppVer(v string) {
	f.mu.Lock()
	f.appVer = v
	f.mu.Unlock()
}

func (f *fakeDetector) setRuntimeOverride(rt *RuntimeEnv) {
	f.mu.Lock()
	f.runtimeOverride = rt
	f.mu.Unlock()
}

func (f *fakeDetector) stableCallCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.stableCalls
}

func (f *fakeDetector) runtimeCallCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.rtCalls
}

func newSvc(d Detector) *Service {
	return NewService(d, NewMemCache(), NewMemPrefs())
}

func TestServiceProbeAndCache(t *testing.T) {
	d := &fakeDetector{appVer: "1.0.0", env: win11Env()}
	s := newSvc(d)

	d1 := s.Resolve()
	if d1.Source != SourceProbe || d1.Style != StyleGlass || !d1.Supported {
		t.Fatalf("首次应实时探测并支持，实为 %+v", d1)
	}
	if d.stableCallCount() != 1 || d.runtimeCallCount() != 1 {
		t.Fatalf("首次稳定探测与运行时复核各一次，实为 %d/%d", d.stableCallCount(), d.runtimeCallCount())
	}

	// 第二次起稳定结论命中缓存，但运行时复核每次都要重跑。
	d2 := s.Resolve()
	if d2.Source != SourceCache || d2.Style != StyleGlass {
		t.Fatalf("二次应命中稳定缓存，实为 %+v", d2)
	}
	if d.stableCallCount() != 1 {
		t.Fatalf("缓存命中后不应再做稳定探测，实为 %d 次", d.stableCallCount())
	}
	if d.runtimeCallCount() != 2 {
		t.Fatalf("运行时复核必须每次启动重跑，实为 %d 次", d.runtimeCallCount())
	}

	// 换全新 Service（模拟重启），共享同一磁盘缓存，稳定探测仍不重跑。
	s2 := NewService(d, s.cache, s.prefs)
	d3 := s2.Resolve()
	if d3.Source != SourceCache {
		t.Fatalf("重启后应命中跨启动缓存，实为 %s", d3.Source)
	}
	if d.stableCallCount() != 1 || d.runtimeCallCount() != 3 {
		t.Fatalf("跨启动后稳定探测 1 次、运行时复核 3 次，实为 %d/%d",
			d.stableCallCount(), d.runtimeCallCount())
	}
}

func TestServiceStableTimeout(t *testing.T) {
	d := &fakeDetector{appVer: "1.0.0", env: win11Env(), stableDelay: 50 * time.Millisecond}
	s := newSvc(d)
	if err := s.SetTimeout(5 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	d1 := s.Resolve()
	if d1.Source != SourceTimeout || d1.Supported || d1.Style != StyleSolid {
		t.Fatalf("稳定探测超时应判不支持并降级实心底，实为 %+v", d1)
	}
	if !d1.Result.TimedOut {
		t.Fatal("结论应带上超时标记")
	}
	if time.Since(start) > 40*time.Millisecond {
		t.Fatal("超时裁决必须在时限附近返回，不能等探测跑完")
	}

	// 超时不写缓存：下一次探测变快时应能重新得到支持结论。
	d.setStableDelay(0)
	d2 := s.Resolve()
	if d2.Source != SourceProbe || !d2.Supported {
		t.Fatalf("超时不应污染缓存，下次应正常探测，实为 %+v", d2)
	}
}

func TestServiceRuntimeTimeout(t *testing.T) {
	// 稳定条件先探测成功并缓存，之后让运行时复核超时。
	d := &fakeDetector{appVer: "1.0.0", env: win11Env()}
	s := newSvc(d)
	if err := s.SetTimeout(5 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if first := s.Resolve(); first.Source != SourceProbe {
		t.Fatalf("首次应探测成功，实为 %s", first.Source)
	}
	d.setRuntimeDelay(50 * time.Millisecond)
	got := s.Resolve()
	if got.Source != SourceTimeout || got.Style != StyleSolid {
		t.Fatalf("运行时复核超时应按不支持降级，实为 %+v", got)
	}
	// 稳定缓存仍在：运行时恢复后立刻回到毛玻璃，无需重新探测符号。
	d.setRuntimeDelay(0)
	recovered := s.Resolve()
	if recovered.Source != SourceCache || recovered.Style != StyleGlass {
		t.Fatalf("运行时恢复后应直接命中缓存恢复毛玻璃，实为 %+v", recovered)
	}
}

func TestServiceStableError(t *testing.T) {
	d := &fakeDetector{appVer: "1.0.0", env: win11Env(), stableErr: errors.New("dll 崩溃")}
	s := newSvc(d)
	d1 := s.Resolve()
	if d1.Source != SourceError || d1.Supported || d1.Style != StyleSolid {
		t.Fatalf("稳定探测报错应按不支持降级，实为 %+v", d1)
	}
	if _, ok := s.cache.Load(); ok {
		t.Fatal("探测报错不应写缓存")
	}
}

func TestServiceRuntimeErrorDegrades(t *testing.T) {
	d := &fakeDetector{appVer: "1.0.0", env: win11Env()}
	s := newSvc(d)
	if first := s.Resolve(); !first.Supported {
		t.Fatal("首次应支持")
	}
	d.setRuntimeErr(errors.New("合成器查询句柄失效"))
	got := s.Resolve()
	// 运行时复核无法确认条件，安全降级；来源仍标记为缓存命中后的失败。
	if got.Supported || got.Style != StyleSolid {
		t.Fatalf("运行时复核报错应安全降级，实为 %+v", got)
	}
}

func TestServiceRuntimeGateNotCached(t *testing.T) {
	// 这是两层缓存模型的核心保证：合成器被关掉后，
	// 即使稳定结论（版本+符号）已缓存为支持，也必须立刻降级。
	d := &fakeDetector{appVer: "1.0.0", env: win11Env()}
	s := newSvc(d)
	if first := s.Resolve(); first.Style != StyleGlass {
		t.Fatalf("初始应为毛玻璃，实为 %s", first.Style)
	}

	off := RuntimeFrom(win11Env())
	off.CompositionOn = false
	d.setRuntimeOverride(&off)

	got := s.Resolve()
	if got.Supported || got.Style != StyleSolid {
		t.Fatalf("合成器关闭后必须立即降级，不能吃旧缓存，实为 %+v", got)
	}
	if miss := got.Result.Missing(); len(miss) != 1 || miss[0] != CapCompositionEnabled {
		t.Fatalf("应只缺合成器能力，实为 %v", miss)
	}
	// 稳定探测没有重跑，重跑的只是廉价的运行时复核。
	if d.stableCallCount() != 1 {
		t.Fatalf("易变条件变化不应触发稳定重探，实为 %d 次", d.stableCallCount())
	}
}

func TestServiceCacheInvalidation(t *testing.T) {
	base := win11Env()
	d := &fakeDetector{appVer: "1.0.0", env: base}
	s := newSvc(d)
	if first := s.Resolve(); first.Source != SourceProbe {
		t.Fatalf("首次应探测，实为 %s", first.Source)
	}

	// 指纹变化（系统升级，build 号变了）缓存失效。
	upgraded := base
	upgraded.OSBuild = 26100
	d.setEnv(upgraded)
	if got := s.Resolve(); got.Source != SourceProbe {
		t.Fatalf("环境指纹变化应重新探测，实为 %s", got.Source)
	}

	// App 版本变化（接口集合可能变）缓存失效。
	d.setAppVer("2.0.0")
	if got := s.Resolve(); got.Source != SourceProbe {
		t.Fatalf("App 版本变化应重新探测，实为 %s", got.Source)
	}

	// TTL 过期缓存失效。
	oldClock := s.now
	s.now = func() time.Time { return oldClock().Add(DefaultCacheTTL + time.Hour) }
	if got := s.Resolve(); got.Source != SourceProbe {
		t.Fatalf("超过 TTL 应重新探测，实为 %s", got.Source)
	}
}

func TestServiceUnsupportedNotCached(t *testing.T) {
	// 客观不支持：接口符号缺失。不支持结论不写缓存，
	// 环境修复后下一次启动自动恢复，不需要用户清缓存。
	unsupported := win11Env()
	unsupported.APIs = APIState{Loaded: true, Symbols: map[string]bool{}}
	d := &fakeDetector{appVer: "1.0.0", env: unsupported}
	s := newSvc(d)

	if first := s.Resolve(); first.Supported || first.Source != SourceProbe {
		t.Fatalf("首次应探测并判不支持，实为 %+v", first)
	}
	if _, ok := s.cache.Load(); ok {
		t.Fatal("不支持结论不应写缓存")
	}
	// 系统修复：符号出现了，重新探测应立即支持。
	d.setEnv(win11Env())
	again := s.Resolve()
	if !again.Supported || again.Source != SourceProbe {
		t.Fatalf("环境修复后应重新探测并恢复支持，实为 %+v", again)
	}
}

func TestServiceOverride(t *testing.T) {
	// 客观不支持的环境：默认降级，手动 on 可以强行开启。
	unsupported := win11Env()
	unsupported.APIs = APIState{Loaded: false, Err: "无 dwmapi"}
	d := &fakeDetector{appVer: "1.0.0", env: unsupported}
	s := newSvc(d)

	auto := s.Resolve()
	if auto.Supported || auto.Style != StyleSolid {
		t.Fatalf("默认应降级实心底，实为 %+v", auto)
	}

	if err := s.SetOverride(OverrideOn); err != nil {
		t.Fatal(err)
	}
	on := s.Resolve()
	if on.Source != SourceOverride || !on.Overridden || on.Style != StyleGlass {
		t.Fatalf("手动 on 应强行开启毛玻璃，实为 %+v", on)
	}
	if d.stableCallCount() != 1 {
		t.Fatal("手动开关短路能力流程，不应再触发探测")
	}

	// 手动 off：即使环境支持也强制实心底。
	d.setEnv(win11Env())
	if err := s.SetOverride(OverrideOff); err != nil {
		t.Fatal(err)
	}
	off := s.Resolve()
	if off.Style != StyleSolid || off.Source != SourceOverride {
		t.Fatalf("手动 off 应强制实心底，实为 %+v", off)
	}

	// 回到 auto 后恢复能力裁决（此时环境已支持）。
	if err := s.SetOverride(OverrideAuto); err != nil {
		t.Fatal(err)
	}
	back := s.Resolve()
	if back.Overridden || back.Style != StyleGlass {
		t.Fatalf("回到 auto 应恢复自动裁决，实为 %+v", back)
	}

	if err := s.SetOverride(Override("bogus")); err == nil {
		t.Fatal("非法开关值应报错")
	}
}

func TestServiceOverridePersistsAcrossRestart(t *testing.T) {
	prefs := NewMemPrefs()
	d := &fakeDetector{appVer: "1.0.0", env: win11Env()}
	s1 := NewService(d, NewMemCache(), prefs)
	if err := s1.SetOverride(OverrideOff); err != nil {
		t.Fatal(err)
	}
	// 模拟重启：新 Service 复用同一份开关存储。
	s2 := NewService(d, NewMemCache(), prefs)
	if got := s2.Resolve(); got.Style != StyleSolid || got.Source != SourceOverride {
		t.Fatalf("手动开关应跨启动保留，实为 %+v", got)
	}
}

func TestDefaultTimeoutIsOneSecond(t *testing.T) {
	s := newSvc(&fakeDetector{env: win11Env()})
	if s.timeout != time.Second {
		t.Fatalf("默认探测时限应为 1s，实为 %s", s.timeout)
	}
	if err := s.SetTimeout(0); err == nil {
		t.Fatal("零时限应报参数错误")
	}
}
