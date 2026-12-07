package crashreport

import (
	"sort"
	"strconv"
	"strings"

	"godesktop/internal/redact"
)

// Options 控制脱敏行为。零值不可直接用，用 DefaultOptions。
type Options struct {
	// MainModule 是本应用的 Go 模块路径，用于把主模块栈帧还原为模块相对坐标。
	MainModule string
	// Salt 是设备假名盐；默认值仅保证演示确定性，部署应换成安装级随机盐。
	Salt string
	// ProjectRoots 是客户端已知的本机检出/安装根（绝对路径），
	// 其中的路径改写为 <MODULE_ROOT> 相对坐标。
	ProjectRoots []string
}

// DefaultOptions 返回与本仓库匹配的默认选项。
func DefaultOptions() Options {
	return Options{MainModule: "godesktop", Salt: "godesktop-redact-v1"}
}

// Sanitize 在客户端对原始转储做结构化脱敏，返回脱敏副本与审计结果。
// 原始报告不会被修改。
func Sanitize(in *Report, opt Options) (*Report, *Audit) {
	if opt.MainModule == "" {
		opt.MainModule = "godesktop"
	}
	if opt.Salt == "" {
		opt.Salt = "godesktop-redact-v1"
	}
	red := cloneReport(in)
	var changes []Change
	record := func(ref string, class Class, before, after, policy string) {
		if before != after {
			changes = append(changes, Change{Ref: ref, Class: class, Before: before, After: after, Policy: policy})
		}
	}

	// ---- 设备/用户环境：身份、主机、联系方式、网络、设备指纹 ----
	d := &red.Device
	if d.Hostname != "" {
		record("device.hostname", ClassHost, d.Hostname, redact.TokenHost, "字段值整体替换为占位令牌")
		d.Hostname = redact.TokenHost
	}
	if d.Username != "" {
		record("device.username", ClassIdentity, d.Username, redact.TokenUser, "登录名替换为 <USER>")
		d.Username = redact.TokenUser
	}
	if d.RealName != "" {
		record("device.real_name", ClassIdentity, d.RealName, redact.TokenUser, "真实姓名替换为 <USER>")
		d.RealName = redact.TokenUser
	}
	if d.Email != "" {
		record("device.email", ClassContact, d.Email, redact.TokenEmail, "邮箱替换为 <EMAIL>")
		d.Email = redact.TokenEmail
	}
	if d.HomeDir != "" {
		out := redact.TokenHome
		record("device.home_dir", ClassPath, d.HomeDir, out, "主目录替换为 <HOME>")
		d.HomeDir = out
	}
	if d.MachineID != "" {
		pseudo := redact.Pseudonym(d.MachineID, opt.Salt)
		record("device.machine_id", ClassDeviceID, d.MachineID, pseudo, "加盐 SHA-256 假名，稳定且不可逆")
		d.MachineID = pseudo
	}
	if d.LocalIP != "" {
		record("device.local_ip", ClassNetwork, d.LocalIP, redact.TokenIP, "内网地址替换为 <IP>")
		d.LocalIP = redact.TokenIP
	}

	// ---- 路径集合：已知项目根 -> 模块根坐标；其余主目录路径折叠到末段 ----
	p := &red.Paths
	scrubPathField := func(ref string, val string) string {
		out := redact.ScrubProjectPath(val, opt.ProjectRoots, opt.MainModule)
		record(ref, ClassPath, val, out, "用户前缀/项目根脱敏，保留项目内相对结构或文件末段")
		return out
	}
	p.Executable = scrubPathField("paths.executable", p.Executable)
	p.WorkingDir = scrubPathField("paths.working_dir", p.WorkingDir)
	p.InstallDir = scrubPathField("paths.install_dir", p.InstallDir)
	p.DataDir = scrubPathField("paths.data_dir", p.DataDir)
	p.ConfigDir = scrubPathField("paths.config_dir", p.ConfigDir)
	p.CacheDir = scrubPathField("paths.cache_dir", p.CacheDir)
	p.LogDir = scrubPathField("paths.log_dir", p.LogDir)
	p.TempDir = scrubPathField("paths.temp_dir", p.TempDir)
	p.CrashDir = scrubPathField("paths.crash_dir", p.CrashDir)
	p.ScreenshotDir = scrubPathField("paths.screenshot_dir", p.ScreenshotDir)

	// ---- 环境变量：按键名分类，PATH 类按分隔符逐段脱敏 ----
	envKeys := make([]string, 0, len(red.Env))
	for k := range red.Env {
		envKeys = append(envKeys, k)
	}
	sort.Strings(envKeys)
	for _, k := range envKeys {
		v := red.Env[k]
		ref := "env." + k
		out := scrubEnvValue(k, v, opt)
		record(ref, classifyEnvKey(k, out, v), v, out, envPolicy(k))
		red.Env[k] = out
	}

	// ---- 异常消息：文本内路径/密钥一并脱敏，错误类型与信号保留 ----
	if red.Exception.Message != "" {
		out := redact.ScrubText(red.Exception.Message)
		record("exception.message", ClassPath, red.Exception.Message, out, "自由文本模式替换：路径折叠为 <HOME>/基名")
		red.Exception.Message = out
	}

	// ---- 窗口标题与截图路径 ----
	tr := redact.ScrubTitle(red.Window.Title)
	if tr.Changed {
		record("window.title", ClassPath, red.Window.Title, tr.Text, "标题中的路径只保留文件基名，目录结构移除")
		red.Window.Title = tr.Text
	}
	if red.Window.Screenshot != "" {
		out := redact.ScrubProjectPath(red.Window.Screenshot, opt.ProjectRoots, opt.MainModule)
		record("window.screenshot", ClassPath, red.Window.Screenshot, out, "截图路径脱敏")
		red.Window.Screenshot = out
	}

	// ---- 面包屑消息 ----
	for i := range red.Breadcrumbs {
		b := &red.Breadcrumbs[i]
		if b.Message == "" {
			continue
		}
		out := redact.ScrubText(b.Message)
		ref := formatRef("breadcrumbs", i, "message")
		record(ref, ClassPath, b.Message, out, "事件留痕文本脱敏")
		b.Message = out
	}

	// ---- 栈帧：只归一化 File 坐标，其余定位要素原样保留 ----
	for ti := range red.Threads {
		for fi := range red.Threads[ti].Frames {
			f := &red.Threads[ti].Frames[fi]
			if f.File == "" {
				continue
			}
			out := redact.FrameCoordinate(f.File, f.Package, opt.MainModule, opt.ProjectRoots)
			ref := formatFrameRef(ti, fi, "file")
			record(ref, ClassPath, f.File, out, "绝对路径归一为模块相对/GOROOT/模块缓存坐标，函数与行号不动")
			f.File = out
		}
	}

	// ---- 模块：路径脱敏，名称/版本/调试 ID 全部保留 ----
	for mi := range red.Modules {
		m := &red.Modules[mi]
		if m.Path == "" {
			continue
		}
		out := redact.ScrubProjectPath(m.Path, opt.ProjectRoots, opt.MainModule)
		ref := formatModuleRef(mi, "path")
		record(ref, ClassPath, m.Path, out, "模块路径脱敏；name/version/debug_id 保留用于符号化")
		m.Path = out
	}

	audit := AuditReport(in, red)
	audit.Changes = changes
	audit.Preservation = ComputePreservation(in, red)
	return red, audit
}

func scrubEnvValue(key, v string, opt Options) string {
	uk := strings.ToUpper(key)
	switch {
	case isSecretKey(key):
		return redact.TokenSecret
	case uk == "HOME":
		return redact.TokenHome
	case uk == "USER" || uk == "LOGNAME" || uk == "USERNAME":
		return redact.TokenUser
	case uk == "HOSTNAME":
		return redact.TokenHost
	case uk == "PATH":
		return scrubPathList(v)
	case strings.Contains(uk, "DIR") || strings.Contains(uk, "HOME") || uk == "GOPATH" || uk == "GOMODCACHE":
		return redact.ScrubProjectPath(v, opt.ProjectRoots, opt.MainModule)
	default:
		return redact.ScrubText(v)
	}
}

func scrubPathList(v string) string {
	sep := ":"
	if strings.Contains(v, ";") && !strings.Contains(v, ":") {
		sep = ";"
	}
	parts := strings.Split(v, sep)
	for i, p := range parts {
		if strings.TrimSpace(p) != "" {
			parts[i] = redact.ScrubPath(strings.TrimSpace(p))
		}
	}
	return strings.Join(parts, sep)
}

func classifyEnvKey(key, out, raw string) Class {
	if isSecretKey(key) {
		return ClassSecret
	}
	uk := strings.ToUpper(key)
	switch {
	case uk == "USER" || uk == "LOGNAME" || uk == "USERNAME":
		return ClassIdentity
	case uk == "HOSTNAME":
		return ClassHost
	case redact.FindLeaks(raw) != nil && len(redact.FindLeaks(raw)) > 0:
		return classFromLeaks(redact.FindLeaks(raw))
	default:
		return ClassTelemetry
	}
}

func envPolicy(key string) string {
	if isSecretKey(key) {
		return "密钥/令牌值整体替换"
	}
	uk := strings.ToUpper(key)
	switch {
	case uk == "HOME":
		return "主目录替换为 <HOME>"
	case uk == "USER" || uk == "LOGNAME" || uk == "USERNAME":
		return "用户名替换为 <USER>"
	case uk == "HOSTNAME":
		return "主机名替换为 <HOST>"
	case uk == "PATH":
		return "路径列表逐段脱敏"
	case strings.Contains(uk, "DIR") || strings.Contains(uk, "HOME") || uk == "GOPATH" || uk == "GOMODCACHE":
		return "目录变量路径脱敏"
	default:
		return "自由文本模式脱敏"
	}
}

func cloneReport(in *Report) *Report {
	cp := *in
	if in.Env != nil {
		cp.Env = make(map[string]string, len(in.Env))
		for k, v := range in.Env {
			cp.Env[k] = v
		}
	}
	if in.Tags != nil {
		cp.Tags = make(map[string]string, len(in.Tags))
		for k, v := range in.Tags {
			cp.Tags[k] = v
		}
	}
	cp.Threads = make([]Thread, len(in.Threads))
	for i, t := range in.Threads {
		cp.Threads[i] = t
		cp.Threads[i].Frames = append([]Frame(nil), t.Frames...)
	}
	cp.Modules = append([]Module(nil), in.Modules...)
	cp.Breadcrumbs = append([]Breadcrumb(nil), in.Breadcrumbs...)
	return &cp
}

func countFrames(r *Report) int {
	n := 0
	for _, t := range r.Threads {
		n += len(t.Frames)
	}
	return n
}

func formatFrameRef(ti, fi int, key string) string {
	return "threads[" + itoa(ti) + "].frames[" + itoa(fi) + "]." + key
}

func formatModuleRef(mi int, key string) string {
	return "modules[" + itoa(mi) + "]." + key
}

func formatRef(section string, i int, key string) string {
	return section + "[" + itoa(i) + "]." + key
}

func itoa(n int) string { return strconv.Itoa(n) }
