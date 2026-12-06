//go:build !windows && !darwin

package glass

// probeStableEnv 在未适配平台上返回不具备任何毛玻璃路径的环境。
// 平台闸（effectPath 返回空）会直接判不支持，窗口走不透明实心底。
func probeStableEnv() Env {
	return Env{
		Platform: "other",
		APIs:     APIState{Loaded: false, Err: "平台未适配毛玻璃"},
	}
}

// probeRuntime 在未适配平台上全部按不可用处理。
func probeRuntime() RuntimeEnv {
	return RuntimeEnv{}
}
