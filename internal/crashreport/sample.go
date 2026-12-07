package crashreport

// 本文件是“可证明脱敏必要性”的规范样本：一条典型的桌面端崩溃转储。
//
// 样本刻意使用本机真实环境事实（用户 ys、/home/ys、WSL 内核、GOROOT、
// 仓库提交 SHA 771c3dc…）以及本仓库中真实存在的函数与行号，因此：
//   - 原始版里的路径/用户名泄露是具体、可核对的；
//   - 脱敏后的栈帧坐标能被 VerifyFrames 真正解析到磁盘文件与行。
// 样本中的调用链为演示编排（多个 goroutine 的栈取自各模块真实坐标）。

const (
	sampleUser   = "ys"
	sampleHome   = "/home/ys"
	sampleRepo   = "/home/ys/feedback/uidreczz28iVpXhOVcD"
	sampleGoRoot = "/usr/lib/go-1.26"
	sampleSHA    = "771c3dcb3ae4b9a002645d1a7d97ef6f04e559a4"
	sampleKernel = "6.18.54.1-microsoft-standard-WSL2"
	sampleDistro = "Ubuntu-26.04"
)

// Sample 返回规范原始转储（未脱敏）。
func Sample() *Report {
	return &Report{
		SchemaVersion: SchemaVersion,
		ReportID:      "cr-20261208-041233-9f3a",
		OccurredAt:    "2026-12-08T04:12:33+08:00",
		App: AppInfo{
			Name:      "godesktop",
			Version:   "1.2.0",
			BuildSHA:  sampleSHA,
			BuildTime: "2026-12-07T17:04:50Z",
			Channel:   "stable",
			GoVersion: "go1.26.8",
			OS:        "linux",
			Arch:      "amd64",
			Locale:    "zh-CN",
		},
		Device: DeviceInfo{
			Hostname:  "ys-wsl",
			Username:  sampleUser,
			RealName:  "ys-c1",
			Email:     "ys-c1@example.com",
			HomeDir:   sampleHome,
			MachineID: "b3f1c9a2-7d4e-4b6a-9c21-0f8e7d6c5b4a",
			LocalIP:   "172.28.16.42",
			OSVersion: sampleDistro,
			Kernel:    sampleKernel,
			Screen:    "1920x1080",
		},
		Paths: PathSet{
			Executable:    sampleRepo + "/build/godesktop",
			WorkingDir:    sampleRepo,
			InstallDir:    sampleRepo + "/build",
			DataDir:       sampleHome + "/.local/share/godesktop",
			ConfigDir:     sampleHome + "/.config/godesktop",
			CacheDir:      sampleHome + "/.cache/godesktop",
			LogDir:        sampleHome + "/.local/state/godesktop/logs",
			TempDir:       sampleHome + "/.tmp/godesktop",
			CrashDir:      sampleHome + "/.local/state/godesktop/crashes",
			ScreenshotDir: sampleHome + "/Pictures/Screenshots",
		},
		Env: map[string]string{
			"HOME":            sampleHome,
			"USER":            sampleUser,
			"LOGNAME":         sampleUser,
			"SHELL":           "/bin/bash",
			"LANG":            "zh_CN.UTF-8",
			"DISPLAY":         ":0",
			"WSL_DISTRO_NAME": sampleDistro,
			"PATH":            sampleHome + "/go/bin:" + sampleHome + "/.local/bin:/usr/local/bin:/usr/bin:/bin",
			"GOPATH":          sampleHome + "/go",
			"GOMODCACHE":      sampleHome + "/go/pkg/mod",
			"XDG_CONFIG_HOME": sampleHome + "/.config",
			"XDG_DATA_HOME":   sampleHome + "/.local/share",
			"XDG_CACHE_HOME":  sampleHome + "/.cache",
			"TMPDIR":          sampleHome + "/.tmp",
			"GITHUB_TOKEN":    "ghp_a1b2c3d4e5f6g7h8i9j0k1l2m3n4o5p6q7r8",
			"GODESKTOP_DSN":   "https://9f3a1c2e7b4d4a6f8c0e2d5b9a1f3c7e@o12345.ingest.example.com/456",
		},
		Exception: Exception{
			Type:      "runtime.Error",
			Message:   "runtime error: invalid memory address or nil pointer dereference while sharing screenshot " + sampleRepo + "/artifacts/shot-2026-12-08.png",
			Signal:    "SIGSEGV",
			Code:      "SEGV_MAPERR",
			Address:   "0x0000000000000051",
			Goroutine: 18,
		},
		Threads: []Thread{
			{
				ID:    18,
				State: "running",
				Frames: []Frame{
					{Index: 0, Function: "runtime.gopanic", Package: "runtime", File: sampleGoRoot + "/src/runtime/panic.go", Line: 809, Offset: "0x43a2c0", Module: "runtime", InApp: false},
					{Index: 1, Function: "godesktop/internal/window.(*Manager).Open", Package: "godesktop/internal/window", File: sampleRepo + "/internal/window/window.go", Line: 51, Offset: "0x4a13f2", Module: "godesktop", InApp: true},
					{Index: 2, Function: "godesktop/cmd/godesktop.main", Package: "godesktop/cmd/godesktop", File: sampleRepo + "/cmd/godesktop/main.go", Line: 16, Offset: "0x4b7e21", Module: "godesktop", InApp: true},
					{Index: 3, Function: "runtime.main", Package: "runtime", File: sampleGoRoot + "/src/runtime/proc.go", Line: 149, Offset: "0x44f9a0", Module: "runtime", InApp: false},
				},
			},
			{
				ID:    21,
				State: "select",
				Frames: []Frame{
					{Index: 0, Function: "godesktop/internal/update.Decide", Package: "godesktop/internal/update", File: sampleRepo + "/internal/update/update.go", Line: 43, Offset: "0x49c210", Module: "godesktop", InApp: true},
					{Index: 1, Function: "godesktop/api.DecideUpdate", Package: "godesktop/api", File: sampleRepo + "/api/api.go", Line: 62, Offset: "0x4a0884", Module: "godesktop", InApp: true},
					{Index: 2, Function: "godesktop/cmd/godesktop.main", Package: "godesktop/cmd/godesktop", File: sampleRepo + "/cmd/godesktop/main.go", Line: 33, Offset: "0x4b80d7", Module: "godesktop", InApp: true},
				},
			},
			{
				ID:    27,
				State: "running",
				Frames: []Frame{
					{Index: 0, Function: "godesktop/internal/tray.(*Menu).Render", Package: "godesktop/internal/tray", File: sampleRepo + "/internal/tray/tray.go", Line: 29, Offset: "0x49e55b", Module: "godesktop", InApp: true},
					{Index: 1, Function: "godesktop/internal/tray.(*Menu).Enabled", Package: "godesktop/internal/tray", File: sampleRepo + "/internal/tray/tray.go", Line: 38, Offset: "0x49e7a2", Module: "godesktop", InApp: true},
					{Index: 2, Function: "godesktop/cmd/godesktop.main", Package: "godesktop/cmd/godesktop", File: sampleRepo + "/cmd/godesktop/main.go", Line: 30, Offset: "0x4b7f4c", Module: "godesktop", InApp: true},
				},
			},
			{
				ID:    31,
				State: "running",
				Frames: []Frame{
					{Index: 0, Function: "godesktop/internal/dropzone.Parse", Package: "godesktop/internal/dropzone", File: sampleRepo + "/internal/dropzone/dropzone.go", Line: 27, Offset: "0x49d8a1", Module: "godesktop", InApp: true},
					{Index: 1, Function: "runtime.goexit", Package: "runtime", File: sampleGoRoot + "/src/runtime/stubs.go", Line: 300, Offset: "0x44fa10", Module: "runtime", InApp: false},
				},
			},
		},
		Modules: []Module{
			{Name: "godesktop", Version: "1.2.0+" + sampleSHA[:12], Path: sampleRepo, Base: "0x400000", DebugID: sampleSHA},
			{Name: "runtime", Version: "go1.26.8", Path: sampleGoRoot, Base: "0x430000", DebugID: "go1.26.8-linux-amd64"},
		},
		Window: WindowInfo{
			ID:         "main",
			Title:      sampleRepo + "/artifacts/shot-2026-12-08.png — godesktop",
			Kind:       "screenshot-share",
			Screenshot: sampleHome + "/Pictures/Screenshots/shot-2026-12-08.png",
		},
		Breadcrumbs: []Breadcrumb{
			{At: "2026-12-08T04:12:20+08:00", Level: "info", Message: "app start version=1.2.0 sha=" + sampleSHA[:12]},
			{At: "2026-12-08T04:12:29+08:00", Level: "info", Message: "drop accepted " + sampleRepo + "/artifacts/shot-2026-12-08.png"},
			{At: "2026-12-08T04:12:33+08:00", Level: "error", Message: "window title set from shared screenshot"},
		},
		Tags: map[string]string{
			"channel": "stable",
			"region":  "cn-north",
		},
	}
}
