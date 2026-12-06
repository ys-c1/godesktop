// Package wake 解决“笔记本合盖再打开”后的时间跳变问题：
//
//   - events.go  定出必须监听的唤醒事件集合（跨平台候选事件 -> 规范事件）；
//   - clock.go   墙钟/单调双时钟与可复现的虚拟时钟；
//   - bus.go     时间跳变事件的登记表：多模块各自登记、卸载时注销、只广播一次；
//   - detector.go 多源信号汇聚与“真实时间缺口”判定，保证一次休眠只产生一次 Jump；
//   - timers.go  各类定时器在两种做法（不补齐 / 补齐）下的调度数学；
//   - sim.go     固定种子的对照实验台，产出漂移占比与错峰占比。
//
// 核心不变量：休眠期间单调时钟冻结、墙钟继续前进，缺口 gap = Δwall − Δmono
// 即休眠时长。任何不监听 Jump 的定时器都把这个缺口永久平移进自己的墙钟调度，
// 表现为“所有定时器一起晚了十几秒”，且不会自行恢复。
package wake

// EventKind 是规范的唤醒候选事件类型。
//
// 平台原生事件千差万别（logind 的 PrepareForSleep、Windows 的
// WM_POWERBROADCAST、macOS 的 didWakeNotification、Web 层的
// visibilitychange），但它们在本包内都归并到这组规范事件。
type EventKind string

const (
	// EventSystemResume 系统级休眠结束：最权威的唤醒信号。
	// Linux: systemd-logind PrepareForSleep(false)（D-Bus）；
	// Windows: WM_POWERBROADCAST / PBT_APMRESUMEAUTOMATIC、PBT_APMRESUMESUSPEND；
	// macOS: NSWorkspace.didWakeNotification / kIOMessageSystemHasPoweredOn。
	EventSystemResume EventKind = "system-resume"

	// EventUnlock 会话解锁：合盖策略常为“合盖即锁屏”，部分桌面在 resume 时
	// 不向普通进程分发统一 resume，解锁是第二条权威恢复链路。
	// Linux: logind Session.Unlock 信号 / gnome-screensaver；
	// Windows: WM_WTSSESSION_CHANGE / WTS_SESSION_UNLOCK；
	// macOS: NSWorkspaceSessionDidBecomeActiveNotification / 屏幕解锁通知。
	EventUnlock EventKind = "unlock-screen"

	// EventWindowVisible 窗口/页面重新可见：进程收不到电源事件时
	// （容器、WSL2、远程桌面、部分 Linux 桌面环境）的窗口级兜底信号。
	// Web/Electron: document visibilitychange -> visible；
	// 原生: WM_SHOWWINDOW / X11 MapNotify / Wayland surface enter。
	EventWindowVisible EventKind = "window-visible"

	// EventClockJump 时钟缺口自检：不依赖任何平台电源 API。
	// 周期采样墙钟增量与单调增量，gap 超过阈值即判定一次时间跳变。
	// 这是“即使平台一个唤醒事件都不给，也必须能发现跳变”的可证明兜底。
	EventClockJump EventKind = "clock-jump"

	// EventWindowFocus 窗口重新获得焦点：alt-tab、合盖唤醒后焦点恢复的
	// 增强信号；单独出现可能只是普通切窗，必须经缺口校验才升级为 Jump。
	EventWindowFocus EventKind = "window-focus"

	// EventPageShow 文档从往返缓存恢复（WebView/浏览器壳）：
	// pageshow 且 persisted=true 时，JS 定时器在 bfcache 冻结期间同样停摆。
	EventPageShow EventKind = "pageshow"
)

// Tier 表示事件在唤醒集合中的层级。
type Tier int

const (
	// TierRequired 是必须监听的核心集合：少任何一个，都存在一类环境
	// 收不到唤醒、对应模块会一直使用旧时间。
	TierRequired Tier = iota
	// TierRecommended 是增强兜底：能更早/更稳地触发，但不能替代核心集合。
	TierRecommended
)

// EventSpec 描述一个规范事件及其平台映射。
type EventSpec struct {
	Kind        EventKind
	Tier        Tier
	Title       string
	PlatformMap string // 各平台原生事件/来源（文档化的接入契约）
	// FallbackOnly 为 true 表示该事件单独出现时不能直接广播 Jump，
	// 必须先通过真实时钟缺口校验（如 focus/visible 也会由普通切窗触发）。
	FallbackOnly bool
}

// EventSet 是“必须监听唤醒的事件集合”的唯一权威清单。
//
// 顺序即建议订阅顺序；测试与报告都遍历本清单，新增事件必须在这里登记，
// 否则 sim_test 的集合完整性核对会失败。
var EventSet = []EventSpec{
	{
		Kind: EventSystemResume, Tier: TierRequired, Title: "系统休眠恢复",
		PlatformMap: "linux: logind PrepareForSleep(false) | windows: WM_POWERBROADCAST PBT_APMRESUME* | darwin: NSWorkspace.didWakeNotification",
	},
	{
		Kind: EventUnlock, Tier: TierRequired, Title: "会话解锁",
		PlatformMap: "linux: logind Session.Unlock | windows: WM_WTSSESSION_CHANGE WTS_SESSION_UNLOCK | darwin: NSWorkspaceSessionDidBecomeActiveNotification",
	},
	{
		Kind: EventWindowVisible, Tier: TierRequired, Title: "窗口重新可见",
		PlatformMap:  "web: visibilitychange(visible) | win: WM_SHOWWINDOW | x11: MapNotify | wayland: wl_surface.enter",
		FallbackOnly: true,
	},
	{
		Kind: EventClockJump, Tier: TierRequired, Title: "时钟缺口自检",
		PlatformMap: "进程内看门狗：Δwall(UnixNano) − Δmono(since anchor) ≥ MinJump；WSL2/容器/无电源事件环境的最终兜底",
	},
	{
		Kind: EventWindowFocus, Tier: TierRecommended, Title: "窗口重新聚焦",
		PlatformMap:  "web: window focus | win: WM_ACTIVATE | x11: FocusIn",
		FallbackOnly: true,
	},
	{
		Kind: EventPageShow, Tier: TierRecommended, Title: "往返缓存恢复",
		PlatformMap:  "web: pageshow(persisted=true) | Electron: webContents didRestore",
		FallbackOnly: true,
	},
}

// RequiredEvents 返回必须监听的核心事件集合（拷贝，调用方可随意修改）。
func RequiredEvents() []EventKind {
	out := make([]EventKind, 0, len(EventSet))
	for _, e := range EventSet {
		if e.Tier == TierRequired {
			out = append(out, e.Kind)
		}
	}
	return out
}

// AllEvents 返回全部规范事件（含建议项）。
func AllEvents() []EventKind {
	out := make([]EventKind, 0, len(EventSet))
	for _, e := range EventSet {
		out = append(out, e.Kind)
	}
	return out
}

// IsRequired 报告某事件是否属于核心集合。
func IsRequired(k EventKind) bool {
	for _, e := range EventSet {
		if e.Kind == k && e.Tier == TierRequired {
			return true
		}
	}
	return false
}

// Signal 是平台适配层投递的一条原始唤醒候选信号。
type Signal struct {
	Kind EventKind
	// AtWall 是信号发生时的墙钟坐标（虚拟时钟下为相对纳秒；
	// 生产环境为 time.Now().UnixNano()）。
	AtWall int64
	// AtMono 是信号发生时的单调坐标。
	AtMono int64
}
