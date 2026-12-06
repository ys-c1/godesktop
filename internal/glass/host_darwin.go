//go:build darwin

package glass

import (
	"strings"
	"syscall"
)

// darwinObjCClassExists 由 cgo/ObjC 桥接层注入：判断 AppKit 类是否存在。
// 默认保守返回 false，未接桥接时一律降级，绝不猜测。
// 桥接层的典型实现：objc_lookUpClass("NSVisualEffectView") != nil。
var darwinObjCClassExists = func(class string) bool { return false }

// darwinTransparentSurfaceOK 由渲染层注入：判断当前窗口能否建透明表面，
// 默认跟随 ObjC 桥接是否可用（保守 false）。
var darwinTransparentSurfaceOK = func() bool { return false }

// darwinGPUOK 由渲染层注入 GPU/驱动黑名单结果，默认保守 false。
var darwinGPUOK = func() bool { return false }

// probeStableEnv 收集 macOS 稳定事实：系统版本与 AppKit 接口类。
func probeStableEnv() Env {
	major, minor, patch := darwinVersion()
	env := Env{
		Platform: "darwin",
		OSVer:    [3]int{major, minor, patch},
	}
	env.APIs = APIState{Loaded: true, Symbols: map[string]bool{}}
	if darwinObjCClassExists("NSVisualEffectView") {
		env.APIs.Symbols[SymNSVisualEffectView] = true
	}
	return env
}

// probeRuntime 复核 macOS 易变条件。macOS 的窗口合成默认常驻，
// 但透明表面与 GPU 能力要由渲染层确认；高对比度（增强对比度）
// 通过系统辅助功能设置判断，桥接层可覆盖此钩子。
var darwinHighContrast = func() bool { return false }

func probeRuntime() RuntimeEnv {
	return RuntimeEnv{
		// 合成器在受支持的 macOS 版本上常驻；版本闸已在逻辑层保证。
		CompositionOn:      true,
		TransparentSurface: darwinTransparentSurfaceOK(),
		GPUOK:              darwinGPUOK(),
		HighContrast:       darwinHighContrast(),
	}
}

// darwinVersion 经 sysctl 取 kern.osrelease（Darwin 内核版本）并映射成
// macOS 产品版本。Darwin 主版本到 macOS 版本的固定偏移：
// Darwin 14 → 10.10，15 → 10.11，……，19 → 10.15；
// Darwin 20 → 11，21 → 12，22 → 13，23 → 14，内核次版本即产品次版本
// （如 Darwin 23.4 → macOS 14.4）。
func darwinVersion() (major, minor, patch int) {
	release := sysctlString("kern.osrelease") // 形如 "23.4.0"
	head, rest, _ := strings.Cut(release, ".")
	darwinMajor := atoiOrZero(head)
	minorStr, patchStr, _ := strings.Cut(rest, ".")
	minor, patch = atoiOrZero(minorStr), atoiOrZero(patchStr)

	switch {
	case darwinMajor >= 20:
		return darwinMajor - 9, minor, patch
	case darwinMajor >= 14:
		// OS X 10.10 起，产品次版本 = Darwin 主版本 - 4（14→10，19→15）。
		return 10, darwinMajor - 4, minor
	default:
		return 10, darwinMajor - 4, minor
	}
}

// sysctlString 读一个字符串型 sysctl，失败返回空串。
func sysctlString(name string) string {
	s, err := syscall.Sysctl(name)
	if err != nil {
		return ""
	}
	return s
}

func atoiOrZero(s string) int {
	n := 0
	for _, c := range s {
		if c < '0' || c > '9' {
			return 0
		}
		n = n*10 + int(c-'0')
	}
	return n
}
