package glass

import "path/filepath"

// HostDetector 是 Detector 的默认实现，把平台相关的两个探针
// （probeStableEnv / probeRuntime，见各 host_*.go）接到裁决器上。
// 逻辑层与系统调用因此完全解耦：单测用 fakeDetector，
// 生产环境用 HostDetector，裁决路径只有一条。
type HostDetector struct {
	appVersion string
}

// NewHostDetector 建平台探针，appVersion 用于缓存失效判定。
func NewHostDetector(appVersion string) *HostDetector {
	return &HostDetector{appVersion: appVersion}
}

// Fingerprint 同步取稳定环境（版本号查询本身很便宜），用于缓存校验。
func (h *HostDetector) Fingerprint() (string, Env) {
	return h.appVersion, probeStableEnv()
}

// DetectStable 做版本与接口符号探测。
func (h *HostDetector) DetectStable() (Env, error) {
	return probeStableEnv(), nil
}

// RuntimeCheck 复核合成器、透明表面、GPU、高对比度等易变条件。
func (h *HostDetector) RuntimeCheck() (RuntimeEnv, error) {
	return probeRuntime(), nil
}

// NewDefaultService 是开箱即用的装配：平台探针 + 配置目录下的
// 原子文件缓存与独立开关文件。configDir 通常是用户配置目录。
func NewDefaultService(appVersion, configDir string) *Service {
	return NewService(
		NewHostDetector(appVersion),
		NewFileCache(filepath.Join(configDir, "glass-cache.json")),
		NewFilePrefs(filepath.Join(configDir, "glass-prefs.json")),
	)
}
