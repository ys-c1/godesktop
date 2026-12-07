// Package crashreport 负责崩溃转储的客户端脱敏、字段审计、定位精度核对与上传前预览。
//
// 流水线（全部在客户端完成，原始转储不出本机）：
//
//	Sample 构造代表性原始转储（字段取值来自本机真实路径与仓库真实行号）
//	  -> Sanitize 结构化脱敏，保留栈帧/函数/行号/模块版本等定位坐标
//	  -> Audit 逐叶子字段分类计数，给出敏感字段占比与脱敏前后泄漏命中
//	  -> Preview 上传前闸门：栈帧与定位线索完整、残留泄漏为零才放行
//	  -> VerifyLocations 用本机源码核对脱敏后的坐标仍能落到真实文件与行
//	  -> WriteEvidence 把不脱敏版/脱敏版/审计/报告/预览摊开到 artifacts
package crashreport

// SchemaVersion 是转储结构版本，随证据一起记录。
const SchemaVersion = "godesktop-crash/1"

// Report 是一条崩溃转储。字段刻意覆盖真实崩溃报告里所有会携带环境信息的位置。
type Report struct {
	SchemaVersion string            `json:"schema_version"`
	ReportID      string            `json:"report_id"`
	OccurredAt    string            `json:"occurred_at"`
	App           AppInfo           `json:"app"`
	Device        DeviceInfo        `json:"device"`
	Paths         PathSet           `json:"paths"`
	Env           map[string]string `json:"env,omitempty"`
	Exception     Exception         `json:"exception"`
	Threads       []Thread          `json:"threads"`
	Modules       []Module          `json:"modules"`
	Window        WindowInfo        `json:"window"`
	Breadcrumbs   []Breadcrumb      `json:"breadcrumbs,omitempty"`
	Tags          map[string]string `json:"tags,omitempty"`
}

// AppInfo 是应用与工具链版本——核心定位线索，脱敏时原样保留。
type AppInfo struct {
	Name      string `json:"name"`
	Version   string `json:"version"`
	BuildSHA  string `json:"build_sha"`
	BuildTime string `json:"build_time"`
	Channel   string `json:"channel"`
	GoVersion string `json:"go_version"`
	OS        string `json:"os"`
	Arch      string `json:"arch"`
	Locale    string `json:"locale"`
}

// DeviceInfo 是设备与用户环境字段，绝大多数是敏感字段。
type DeviceInfo struct {
	Hostname  string `json:"hostname"`
	Username  string `json:"username"`
	RealName  string `json:"real_name"`
	Email     string `json:"email"`
	HomeDir   string `json:"home_dir"`
	MachineID string `json:"machine_id"`
	LocalIP   string `json:"local_ip"`
	OSVersion string `json:"os_version"`
	Kernel    string `json:"kernel"`
	Screen    string `json:"screen"`
}

// PathSet 汇总转储中出现的所有本机目录/可执行路径。
type PathSet struct {
	Executable    string `json:"executable"`
	WorkingDir    string `json:"working_dir"`
	InstallDir    string `json:"install_dir"`
	DataDir       string `json:"data_dir"`
	ConfigDir     string `json:"config_dir"`
	CacheDir      string `json:"cache_dir"`
	LogDir        string `json:"log_dir"`
	TempDir       string `json:"temp_dir"`
	CrashDir      string `json:"crash_dir"`
	ScreenshotDir string `json:"screenshot_dir"`
}

// Exception 是崩溃本身。Message 可能内嵌路径，需要做文本脱敏但保留错误语义。
type Exception struct {
	Type      string `json:"type"`
	Message   string `json:"message"`
	Signal    string `json:"signal"`
	Code      string `json:"code"`
	Address   string `json:"address"`
	Goroutine int    `json:"goroutine"`
}

// Thread 是一个 goroutine/线程及其栈。
type Thread struct {
	ID     int     `json:"id"`
	State  string  `json:"state"`
	Frames []Frame `json:"frames"`
}

// Frame 是一个栈帧。Function/Package/Line/Offset/Module 是定位线索，
// File 虽是绝对路径（含用户目录），脱敏后必须归一为源码坐标而不是删除。
type Frame struct {
	Index    int    `json:"index"`
	Function string `json:"function"`
	Package  string `json:"package"`
	File     string `json:"file"`
	Line     int    `json:"line"`
	Offset   string `json:"offset"`
	Module   string `json:"module"`
	InApp    bool   `json:"in_app"`
}

// Module 是加载的模块/运行时，Name+Version+DebugID 用于符号化，必须保留。
type Module struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	Path    string `json:"path"`
	Base    string `json:"base"`
	DebugID string `json:"debug_id"`
}

// WindowInfo 记录崩溃时的前台窗口；Title 可能直接是带目录的文件路径。
type WindowInfo struct {
	ID         string `json:"id"`
	Title      string `json:"title"`
	Kind       string `json:"kind"`
	Screenshot string `json:"screenshot"`
}

// Breadcrumb 是崩溃前的用户/系统事件留痕，Message 里也可能带路径。
type Breadcrumb struct {
	At      string `json:"at"`
	Level   string `json:"level"`
	Message string `json:"message"`
}
