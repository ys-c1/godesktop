//go:build windows

package glass

import (
	"syscall"
	"unsafe"
)

// Windows 上参与毛玻璃判定的系统库与导出符号。
var (
	modDwmAPI  = syscall.NewLazyDLL("dwmapi.dll")
	modUser32  = syscall.NewLazyDLL("user32.dll")
	procDwmSet = modDwmAPI.NewProc("DwmSetWindowAttribute")
	procSWCA   = modUser32.NewProc("SetWindowCompositionAttribute")
	modNtDLL   = syscall.NewLazyDLL("ntdll.dll")
	procRtlVer = modNtDLL.NewProc("RtlGetVersion")
)

// probeStableEnv 收集 Windows 上的稳定事实：系统构建号与接口符号。
// 任何一步失败都返回带错误状态的 Env，由逻辑层判不支持，绝不猜测放行。
func probeStableEnv() Env {
	build := rtlBuildNumber()
	env := Env{Platform: "windows", OSVer: [3]int{10, 0, build}, OSBuild: build}

	state := APIState{Symbols: map[string]bool{}}
	dwmErr := modDwmAPI.Load()
	userErr := modUser32.Load()
	if dwmErr != nil || userErr != nil {
		state.Loaded = false
		state.Err = "dwmapi/user32 加载失败"
		env.APIs = state
		return env
	}
	state.Loaded = true
	if procDwmSet.Find() == nil {
		state.Symbols[SymDwmSetWindowAttribute] = true
	}
	if procSWCA.Find() == nil {
		state.Symbols[SymSetWindowCompositionAttribute] = true
	}
	env.APIs = state
	return env
}

// osVersionInfo 完整对应 RTL_OSVERSIONINFOEXW，字段与尺寸必须与内核一致：
// 5 个 DWORD（20 字节）+ WCHAR[128]（256）+ 两个 WORD + WORD + 两个 BYTE（8），
// 共 284 字节。截短声明却按 284 传尺寸会造成越界写。
type osVersionInfo struct {
	OSVersionInfoSize uint32
	MajorVersion      uint32
	MinorVersion      uint32
	BuildNumber       uint32
	PlatformID        uint32
	CSDVersion        [128]uint16
	ServicePackMajor  uint16
	ServicePackMinor  uint16
	SuiteMask         uint16
	ProductType       uint8
	Reserved          uint8
}

// rtlBuildNumber 通过 RtlGetVersion 取真实构建号。
// 不用 GetVersionEx：后者在无 manifest 时会被兼容性垫片谎报为 6.2。
// 调用失败返回 0，版本闸自然判不支持。
func rtlBuildNumber() int {
	info := osVersionInfo{OSVersionInfoSize: uint32(unsafe.Sizeof(osVersionInfo{}))}
	r1, _, _ := procRtlVer.Call(uintptr(unsafe.Pointer(&info)))
	if r1 != 0 { // STATUS_SUCCESS == 0
		return 0
	}
	return int(info.BuildNumber)
}

// probeRuntime 复核 Windows 上的易变条件。查询失败的单项按 false 处理，
// 保证“查不到”等价于“不能确认安全”，最终走向降级。
func probeRuntime() RuntimeEnv {
	rt := RuntimeEnv{
		CompositionOn:      dwmCompositionEnabled(),
		TransparentSurface: dwmCompositionEnabled(), // 透明表面同样依赖 DWM
		GPUOK:              gpuCompositorOK(),
		HighContrast:       highContrastOn(),
	}
	return rt
}

// dwmCompositionEnabled 查桌面合成器状态，失败按未开启处理。
func dwmCompositionEnabled() bool {
	var enabled int32
	if err := modDwmAPI.Load(); err != nil {
		return false
	}
	proc := modDwmAPI.NewProc("DwmIsCompositionEnabled")
	if proc.Find() != nil {
		return false
	}
	r1, _, _ := proc.Call(uintptr(unsafe.Pointer(&enabled)))
	if r1 != 0 { // S_OK == 0
		return false
	}
	return enabled != 0
}

// gpuCompositorOK 判断 GPU 合成路径是否可用。
// 真实渲染层会把驱动黑名单结果通过 HostDetector 的可选回调注入；
// 平台层的保守默认是：DWM 能跑即认为 GPU 合成可用，
// 黑名单由渲染层在 RuntimeCheck 后继续把关。
func gpuCompositorOK() bool {
	return dwmCompositionEnabled()
}

// highContrastOn 通过 SystemParametersInfoW 查高对比度，失败按 false。
func highContrastOn() bool {
	const spiGetHighContrast = 0x0042
	// 完整对应 HIGHCONTRASTW：cbSize、dwFlags、lpszDefaultScheme。
	type highContrastW struct {
		CBSize        uint32
		Flags         uint32
		DefaultScheme *uint16
	}
	hc := highContrastW{CBSize: uint32(unsafe.Sizeof(highContrastW{}))}
	if modUser32.Load() != nil {
		return false
	}
	proc := modUser32.NewProc("SystemParametersInfoW")
	if proc.Find() != nil {
		return false
	}
	r1, _, _ := proc.Call(spiGetHighContrast, uintptr(hc.CBSize),
		uintptr(unsafe.Pointer(&hc)), 0)
	if r1 == 0 {
		return false
	}
	// HCF_HIGHCONTRASTON == 0x1
	return hc.Flags&0x1 != 0
}
