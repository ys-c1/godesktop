package glass

import (
	"strconv"
	"testing"
	"time"
)

// 构造环境的小工具，默认是一台完全合格的 Windows 11。
func win11Env() Env {
	return Env{
		Platform:           "windows",
		OSVer:              [3]int{10, 0, 22631},
		OSBuild:            22631,
		APIs:               APIState{Loaded: true, Symbols: map[string]bool{SymDwmSetWindowAttribute: true}},
		CompositionOn:      true,
		TransparentSurface: true,
		GPUOK:              true,
	}
}

func win10Env(build int) Env {
	e := win11Env()
	e.OSBuild = build
	e.OSVer = [3]int{10, 0, build}
	e.APIs = APIState{Loaded: true, Symbols: map[string]bool{
		SymSetWindowCompositionAttribute: true,
	}}
	return e
}

func macEnv(major, minor, patch int) Env {
	return Env{
		Platform:           "darwin",
		OSVer:              [3]int{major, minor, patch},
		APIs:               APIState{Loaded: true, Symbols: map[string]bool{SymNSVisualEffectView: true}},
		CompositionOn:      true,
		TransparentSurface: true,
		GPUOK:              true,
	}
}

func TestProbeDualCondition(t *testing.T) {
	// 完全合格：版本与接口双条件都满足。
	if r := Probe(win11Env()); !r.Supported || r.Effect != "acrylic" {
		t.Fatalf("合格环境应支持亚克力，实为 %+v", r)
	}

	// 版本够但接口符号缺失：必须判不支持，这是灰块事故的主场景。
	e := win11Env()
	e.APIs = APIState{Loaded: true, Symbols: map[string]bool{}}
	r := Probe(e)
	if r.Supported {
		t.Fatal("接口缺失时不应支持")
	}
	if got := r.Missing(); len(got) != 1 || got[0] != CapCompositionAPI {
		t.Fatalf("应只缺接口能力，实为 %v", got)
	}

	// 接口表整体加载失败。
	e = win11Env()
	e.APIs = APIState{Loaded: false, Err: "dwmapi 加载失败"}
	if Probe(e).Supported {
		t.Fatal("接口表加载失败时不应支持")
	}

	// 旧版本：版本闸先挂，接口探测被跳过。
	if r := Probe(win10Env(10240)); r.Supported {
		t.Fatal("build 10240 低于 17134 门槛，不应支持")
	} else if r.Checks[0].Cap != CapOSVersion || r.Checks[0].OK {
		t.Fatalf("第一项应为系统版本且不通过：%+v", r.Checks[0])
	}

	// Win10 1803+ 走另一条接口路径，符号也要对得上。
	if r := Probe(win10Env(17134)); !r.Supported || r.Effect != "blur-behind" {
		t.Fatalf("Win10 1803 应走 blur-behind，实为 %+v", r)
	}
	e = win10Env(17134)
	e.APIs = APIState{Loaded: true, Symbols: map[string]bool{SymDwmSetWindowAttribute: true}} // 只有新接口符号
	if Probe(e).Supported {
		t.Fatal("缺少 SetWindowCompositionAttribute 符号时不应支持")
	}
}

func TestProbeRuntimeGates(t *testing.T) {
	cases := []struct {
		name  string
		tweak func(*Env)
		want  Capability
	}{
		{"合成器关闭", func(e *Env) { e.CompositionOn = false }, CapCompositionEnabled},
		{"无透明表面", func(e *Env) { e.TransparentSurface = false }, CapTransparentSurface},
		{"GPU 黑名单", func(e *Env) { e.GPUOK = false }, CapGPUCompositor},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := win11Env()
			c.tweak(&e)
			r := Probe(e)
			if r.Supported {
				t.Fatalf("%s 应判不支持", c.name)
			}
			miss := r.Missing()
			if len(miss) != 1 || miss[0] != c.want {
				t.Fatalf("%s 应只缺 %s，实为 %v", c.name, c.want, miss)
			}
			if r.Style() != StyleSolid {
				t.Fatal("不支持时必须回到不透明实心底，不能停在半透明")
			}
		})
	}

	// 高对比度：五项能力都过也强制降级。
	e := win11Env()
	e.HighContrast = true
	r := Probe(e)
	if r.Supported || r.Style() != StyleSolid {
		t.Fatal("高对比度模式应强制降级为实心底")
	}
}

func TestProbeStableAndRuntimeSplit(t *testing.T) {
	e := win11Env()
	stable := ProbeStable(e)
	if !stable.Supported || len(stable.Checks) != 2 {
		t.Fatalf("稳定结论只含版本与接口两道闸，实为 %+v", stable)
	}

	// 稳定通过 + 运行时全部满足 => 完整支持。
	ok := MergeRuntime(stable, RuntimeFrom(e))
	if !ok.Supported || len(ok.Checks) != len(capOrder) {
		t.Fatalf("合并后应五项齐全且支持，实为 %+v", ok)
	}

	// 稳定通过 + 任一运行时闸失败 => 降级，且稳定两闸仍标记为通过。
	rt := RuntimeFrom(e)
	rt.GPUOK = false
	degraded := MergeRuntime(stable, rt)
	if degraded.Supported || degraded.Style() != StyleSolid {
		t.Fatalf("GPU 闸失败应降级，实为 %+v", degraded)
	}
	if !degraded.Checks[0].OK || !degraded.Checks[1].OK {
		t.Fatal("运行时失败不应改写稳定条件的结论")
	}

	// 稳定不支持时，运行时条件被短路，不会把结论救回来。
	bad := win11Env()
	bad.APIs = APIState{Loaded: true, Symbols: map[string]bool{}}
	stableBad := ProbeStable(bad)
	if MergeRuntime(stableBad, RuntimeFrom(bad)).Supported {
		t.Fatal("接口缺失时运行时条件再好也不能放行")
	}
}

func TestProbeDarwinAndLinux(t *testing.T) {
	if r := Probe(macEnv(10, 15, 0)); !r.Supported || r.Effect != "vibrancy" {
		t.Fatalf("macOS 10.15 应支持 vibrancy，实为 %+v", r)
	}
	if r := Probe(macEnv(10, 9, 0)); r.Supported {
		t.Fatal("macOS 10.9 低于 10.10 门槛，不应支持")
	}
	linux := Env{Platform: "linux", CompositionOn: true, TransparentSurface: true, GPUOK: true}
	r := Probe(linux)
	if r.Supported {
		t.Fatal("未适配平台不应支持")
	}
	// 未适配平台在版本闸即失败，运行时三道闸被短路，只有稳定两项。
	if len(r.Checks) != 2 || r.Checks[0].Cap != CapOSVersion {
		t.Fatalf("未适配平台应在版本闸拦下，实为 %d 项 %v", len(r.Checks), r.Checks)
	}
}

// TestAuditReproduces18Percent 用 100 台机器的样本复现线上观测：
// 不探测版本界面异常占比 18%，探测版降级成功率必须为 100%。
func TestAuditReproduces18Percent(t *testing.T) {
	samples := buildFieldSamples()
	if len(samples) != 100 {
		t.Fatalf("样本数应为 100，实为 %d", len(samples))
	}
	rep := Audit(samples)

	if rep.AnomalyRate != 0.18 {
		t.Fatalf("不探测版异常占比应为 0.18，实为 %.4f（异常 %d 台）", rep.AnomalyRate, rep.Anomalies)
	}
	if rep.FallbackSuccessRate != 1.0 {
		t.Fatalf("探测版降级成功率应为 1.0，实为 %.4f", rep.FallbackSuccessRate)
	}
	if rep.Anomalies != 18 || rep.Unsupported != 18 || rep.Degraded != 18 {
		t.Fatalf("统计口径不对：异常 %d 不支持 %d 降级 %d", rep.Anomalies, rep.Unsupported, rep.Degraded)
	}
	// 每一台异常机器在探测版里都必须被正确拦下。
	for _, o := range rep.Outcomes {
		if o.Anomaly && o.Probe.Supported {
			t.Fatalf("%s 在旧逻辑下异常，探测版却放行", o.Name)
		}
	}
}

// TestTimedAuditTimeoutCountsAsDegraded 超时按不支持处理，
// 对不支持的机器仍是正确降级，不能算界面异常。
func TestTimedAuditTimeoutCountsAsDegraded(t *testing.T) {
	samples := buildFieldSamples()
	// 让其中一台不支持机器的探测必然超时。
	slow := -1
	for i := range samples {
		if !Probe(samples[i]).Supported {
			slow = i
			break
		}
	}
	if slow < 0 {
		t.Fatal("样本里应有不支持机器")
	}
	rep := TimedAudit(samples, func(e Env) (Env, error) {
		if e.OSBuild == samples[slow].OSBuild && e.Platform == samples[slow].Platform {
			time.Sleep(50 * time.Millisecond)
		}
		return e, nil
	}, 5*time.Millisecond)

	if rep.Anomalies != 0 {
		t.Fatalf("超时按不支持处理，不应出现界面异常，实为 %d", rep.Anomalies)
	}
	if rep.FallbackSuccessRate != 1.0 {
		t.Fatalf("超时计入安全降级后成功率仍应为 1.0，实为 %.4f", rep.FallbackSuccessRate)
	}
}

// buildFieldSamples 构造 100 台机器的线上样本：
// 82 台完全合格，18 台在旧逻辑下会被误开毛玻璃（界面异常），
// 其中覆盖符号缺失、接口表加载失败、合成器关闭、无透明表面、
// GPU 黑名单、版本不足六类根因。
func buildFieldSamples() []Env {
	samples := make([]Env, 0, 100)
	for i := 0; i < 82; i++ {
		samples = append(samples, win11Env())
	}
	broken := []Env{}
	// 6 台：版本够但 dwm 接口符号被裁（精简版/LTSC）。
	for i := 0; i < 6; i++ {
		e := win11Env()
		e.APIs = APIState{Loaded: true, Symbols: map[string]bool{}}
		broken = append(broken, e)
	}
	// 3 台：接口表整体加载失败（旧 dll / 安全软件拦截）。
	for i := 0; i < 3; i++ {
		e := win11Env()
		e.APIs = APIState{Loaded: false, Err: "dwmapi 加载失败"}
		broken = append(broken, e)
	}
	// 3 台：用户关了桌面合成或远程会话无合成。
	for i := 0; i < 3; i++ {
		e := win11Env()
		e.CompositionOn = false
		broken = append(broken, e)
	}
	// 2 台：显卡驱动不支持透明表面。
	for i := 0; i < 2; i++ {
		e := win11Env()
		e.TransparentSurface = false
		broken = append(broken, e)
	}
	// 2 台：GPU 驱动在黑名单内。
	for i := 0; i < 2; i++ {
		e := win11Env()
		e.GPUOK = false
		broken = append(broken, e)
	}
	// 2 台：版本不足的旧 Win10（build 10240/15063），旧版本判断仍放行。
	broken = append(broken, win10Env(10240), win10Env(15063))
	if len(broken) != 18 {
		panic("坏机器构造数应为 18，实为 " + strconv.Itoa(len(broken)))
	}
	return append(samples, broken...)
}

func BenchmarkProbe(b *testing.B) {
	e := win11Env()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = Probe(e)
	}
}

func BenchmarkProbeStable(b *testing.B) {
	e := win11Env()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = ProbeStable(e)
	}
}
