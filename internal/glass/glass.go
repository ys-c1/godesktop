// Package glass 做毛玻璃效果的能力探测、降级裁决与结果缓存。
//
// 设计要点：
//   - 毛玻璃要同时满足系统版本与接口可用性两个条件，缺一会在旧系统上
//     渲染成半透明灰块，所以不能只看版本号就调用新接口；
//   - 探测必须在一秒内给出结论，超时按不支持处理；
//   - 探测结果落盘缓存，首屏直接读缓存，不每次启动都重新探测；
//   - 降级后保留手动开关，允许用户强行开启或关闭。
package glass

import (
	"fmt"
	"time"

	"godesktop/internal/model"
)

// Capability 是毛玻璃链路上的一项能力。
type Capability string

const (
	// CapOSVersion 系统版本达到毛玻璃接口的最低门槛（条件一：版本）。
	CapOSVersion Capability = "os_version"
	// CapCompositionAPI 合成接口符号真实存在且可加载（条件二：接口可用性）。
	CapCompositionAPI Capability = "composition_api"
	// CapCompositionEnabled 桌面合成器已开启（DWM/窗口合成服务在跑）。
	CapCompositionEnabled Capability = "composition_enabled"
	// CapTransparentSurface 窗口可建立透明表面（alpha 通道可用）。
	CapTransparentSurface Capability = "transparent_surface"
	// CapGPUCompositor GPU 合成可用，驱动未被列入黑名单。
	CapGPUCompositor Capability = "gpu_compositor"
)

// capOrder 固定探测与落盘顺序，保证结果稳定可比对。
var capOrder = []Capability{
	CapOSVersion,
	CapCompositionAPI,
	CapCompositionEnabled,
	CapTransparentSurface,
	CapGPUCompositor,
}

// 各平台的版本门槛与接口符号。
const (
	// win10Redstone4 是 Windows 10 1803（build 17134），
	// SetWindowCompositionAttribute 模糊路径的最低版本。
	win10Redstone4 = 17134
	// win11Baseline 是 Windows 11 首版（build 22000），
	// DwmSetWindowAttribute 亚克力路径的最低版本。
	win11Baseline = 22000

	// 接口符号名，按平台与效果路径区分。
	SymDwmSetWindowAttribute         = "dwmapi.DwmSetWindowAttribute"
	SymSetWindowCompositionAttribute = "user32.SetWindowCompositionAttribute"
	SymNSVisualEffectView            = "appkit.NSVisualEffectView"
)

// macVibrancy 是 macOS 10.10 Yosemite，NSVisualEffectView 的引入版本。
// 数组不能声明为常量，单独放在 var 块。
var macVibrancy = [3]int{10, 10, 0}

// APIState 是一次接口可用性探测的结果。
type APIState struct {
	// Loaded 符号表是否成功加载（动态链接/反射拿到接口表）。
	Loaded bool
	// Err 加载失败原因，Loaded 为 true 时为空。
	Err string
	// Symbols 是成功加载的接口符号集合，Loaded 为 false 时为 nil。
	Symbols map[string]bool
}

// Has 报告指定符号是否可用。
func (a APIState) Has(symbol string) bool {
	if !a.Loaded || symbol == "" {
		return false
	}
	return a.Symbols[symbol]
}

// Env 是探测时收集到的运行环境。真实实现由平台层填充；
// 逻辑层只消费这个结构，保证判定可在任意平台上做单测。
type Env struct {
	Platform string // "windows" | "darwin" | "linux" | 其它
	// OSVer 是语义化版本号 [主, 次, 补丁]。
	OSVer [3]int
	// OSBuild 是 Windows 内部构建号，其它平台为 0。
	OSBuild int
	// APIs 是接口符号的加载状态。
	APIs APIState
	// CompositionOn 是桌面合成器是否开启。
	CompositionOn bool
	// TransparentSurface 是窗口透明表面是否可用。
	TransparentSurface bool
	// GPUOK 是 GPU 合成是否可用（驱动未黑名单）。
	GPUOK bool
	// HighContrast 是系统是否处于高对比度模式，
	// 该模式下毛玻璃会被系统强制关闭。
	HighContrast bool
}

// Fingerprint 生成稳定环境指纹，指纹变化即缓存失效。
// 只纳入平台、系统版本与构建号这些不会在运行中变化的属性；
// 合成器开关、GPU 状态等易变项不进指纹，由 RuntimeCheck 每次启动复核。
func (e Env) Fingerprint() string {
	return fmt.Sprintf("%s|%d.%d.%d|build%d",
		e.Platform, e.OSVer[0], e.OSVer[1], e.OSVer[2], e.OSBuild)
}

// RuntimeEnv 是易变的运行时条件，每次启动都要廉价复核、不能长期缓存。
type RuntimeEnv struct {
	CompositionOn      bool
	TransparentSurface bool
	GPUOK              bool
	HighContrast       bool
}

// RuntimeFrom 从完整 Env 中抽出运行时部分。
func RuntimeFrom(e Env) RuntimeEnv {
	return RuntimeEnv{
		CompositionOn:      e.CompositionOn,
		TransparentSurface: e.TransparentSurface,
		GPUOK:              e.GPUOK,
		HighContrast:       e.HighContrast,
	}
}

// effectPath 按系统选出该走的毛玻璃路径与对应接口符号。
// 返回空串表示这个平台/版本没有毛玻璃路径。
func (e Env) effectPath() (path, symbol string) {
	switch e.Platform {
	case "windows":
		if e.OSBuild >= win11Baseline {
			return "acrylic", SymDwmSetWindowAttribute
		}
		if e.OSBuild >= win10Redstone4 {
			return "blur-behind", SymSetWindowCompositionAttribute
		}
	case "darwin":
		if cmpVer(e.OSVer, macVibrancy) >= 0 {
			return "vibrancy", SymNSVisualEffectView
		}
	}
	return "", ""
}

// cmpVer 比较两个三段版本，返回 -1/0/1。
func cmpVer(a, b [3]int) int {
	for i := 0; i < 3; i++ {
		if a[i] != b[i] {
			if a[i] < b[i] {
				return -1
			}
			return 1
		}
	}
	return 0
}

// Check 是单项能力的检查结果。
type Check struct {
	Cap    Capability
	OK     bool
	Reason string // 不通过原因，通过时为空
}

// Result 是一次完整探测的结论。
type Result struct {
	// Supported 为 true 时才允许调用毛玻璃接口。
	Supported bool
	// Effect 是选中的效果路径，不支持时为空。
	Effect string
	// Checks 按 capOrder 排列的逐项结果。
	Checks []Check
	// TimedOut 表示探测因超时被按不支持处理。
	TimedOut bool
	// Duration 是探测实际耗时。
	Duration time.Duration
}

// Missing 返回所有未通过的能力，顺序与 capOrder 一致。
func (r Result) Missing() []Capability {
	var out []Capability
	for _, c := range r.Checks {
		if !c.OK {
			out = append(out, c.Cap)
		}
	}
	return out
}

// Style 把探测结论映射成窗口样式：不支持就回到不透明实心底，
// 绝不能停在半透明状态（那正是灰块的成因）。
func (r Result) Style() Style {
	if r.Supported {
		return StyleGlass
	}
	return StyleSolid
}

// Probe 对给定环境做纯逻辑探测，不发起任何真实系统调用。
// 版本与接口可用性是双条件中的前两道闸，任一不过直接判不支持；
// 之后再依次确认合成器、透明表面与 GPU 三个运行时条件。
// 它是 ProbeStable + MergeRuntime 的便捷组合。
func Probe(e Env) Result {
	stable := ProbeStable(e)
	return MergeRuntime(stable, RuntimeFrom(e))
}

// ProbeStable 只判定可长期缓存的稳定事实：系统版本（条件一）与
// 接口符号可加载性（条件二）。版本够但符号缺失（精简版系统、
// 旧 dll、接口被裁）是灰块事故的主要来源，必须独立判定。
func ProbeStable(e Env) Result {
	path, symbol := e.effectPath()
	checks := make([]Check, 0, len(capOrder))
	add := func(c Capability, ok bool, reason string) {
		checks = append(checks, Check{Cap: c, OK: ok, Reason: reason})
	}

	add(CapOSVersion, path != "", versionFailReason(e, path))
	apiOK := path != "" && e.APIs.Has(symbol)
	add(CapCompositionAPI, apiOK, apiFailReason(e, path, symbol, apiOK))

	stableOK := true
	for _, c := range checks {
		if !c.OK {
			stableOK = false
			break
		}
	}
	return Result{
		Supported: stableOK,
		Effect:    effectIf(stableOK, path),
		Checks:    checks,
	}
}

// MergeRuntime 把易变的运行时条件叠加到稳定结论上，产出完整裁决。
// 稳定条件不过时直接沿用，不再追加运行时检查（结果必然是不支持）；
// 稳定条件通过时，运行时三道闸加系统高对比度强制降级全部参与判定。
func MergeRuntime(stable Result, rt RuntimeEnv) Result {
	out := Result{
		Effect: stable.Effect,
		Checks: append([]Check(nil), stable.Checks...),
	}
	if !stable.Supported {
		out.Supported = false
		return out
	}
	runtimeChecks := []Check{
		{Cap: CapCompositionEnabled, OK: rt.CompositionOn, Reason: "桌面合成器未开启"},
		{Cap: CapTransparentSurface, OK: rt.TransparentSurface, Reason: "窗口不支持透明表面"},
		{Cap: CapGPUCompositor, OK: rt.GPUOK, Reason: "GPU 合成不可用或驱动在黑名单内"},
	}
	out.Checks = append(out.Checks, runtimeChecks...)

	supported := true
	for _, c := range runtimeChecks {
		if !c.OK {
			supported = false
			break
		}
	}
	// 高对比度是系统级强制降级，独立于五项能力之外。
	if supported && rt.HighContrast {
		supported = false
	}
	out.Supported = supported
	return out
}

func versionFailReason(e Env, path string) string {
	if path != "" {
		return ""
	}
	if e.Platform == "windows" {
		return fmt.Sprintf("Windows build %d 低于毛玻璃最低门槛 %d", e.OSBuild, win10Redstone4)
	}
	if e.Platform == "darwin" {
		return fmt.Sprintf("macOS %d.%d.%d 低于 %d.%d.%d", e.OSVer[0], e.OSVer[1], e.OSVer[2],
			macVibrancy[0], macVibrancy[1], macVibrancy[2])
	}
	return "平台不支持毛玻璃：" + e.Platform
}

func apiFailReason(e Env, path, symbol string, ok bool) string {
	if ok {
		return ""
	}
	if path == "" {
		return "版本不达标，跳过接口探测"
	}
	if !e.APIs.Loaded {
		return "接口表加载失败：" + e.APIs.Err
	}
	return "接口符号不存在：" + symbol
}

func effectIf(ok bool, path string) string {
	if ok {
		return path
	}
	return ""
}

// Style 是窗口最终采用的材质样式。
type Style string

const (
	// StyleGlass 毛玻璃。
	StyleGlass Style = "glass"
	// StyleSolid 不透明实心底，降级样式。
	StyleSolid Style = "solid"
)

// 配置类哨兵错误。
var (
	// ErrBadTimeout 超时配置非法。
	ErrBadTimeout = fmt.Errorf("%w: 探测时限必须为正", model.ErrBadOption)
	// ErrBadOverride 手动开关取值非法。
	ErrBadOverride = fmt.Errorf("%w: 手动开关只能是 auto/on/off", model.ErrBadOption)
)
