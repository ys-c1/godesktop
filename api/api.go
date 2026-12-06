// Package api 是 godesktop 的对外入口。
package api

import (
	"time"

	"godesktop/internal/document"
	"godesktop/internal/ipc"
	"godesktop/internal/lifecycle"
	"godesktop/internal/model"
	"godesktop/internal/tray"
	"godesktop/internal/update"
	"godesktop/internal/window"
)

// 类型别名。
type (
	Window   = model.Window
	Rect     = model.Rect
	TrayItem = model.TrayItem
	State    = lifecycle.State
	Plan     = update.Plan

	// 文档层广播相关类型。
	DocHub   = document.Hub
	DocEvent = document.Event
	DocView  = document.View
	DocStats = document.Stats
	DocSlot  = document.Slot
	WinState = document.State
)

// 窗口可见与挂起两种状态。
const (
	Visible   = document.Visible
	Suspended = document.Suspended
)

// Options 是所有可调参数的唯一入口。
type Options struct {
	IPCTimeoutMS int
	ScreenW      int
	ScreenH      int
	MaxTrail     int
}

// DefaultOptions 返回默认参数。
func DefaultOptions() Options {
	return Options{IPCTimeoutMS: 800, ScreenW: 1920, ScreenH: 1080, MaxTrail: 3}
}

// App 把各块能力装在一起。
type App struct {
	Opt     Options
	Windows *window.Manager
	IPC     *ipc.Router
	Life    *lifecycle.Manager
	Docs    *document.Hub
}

// New 建应用。
func New(opt Options) *App {
	return &App{
		Opt:     opt,
		Windows: window.New(model.Rect{X: 0, Y: 0, W: opt.ScreenW, H: opt.ScreenH}),
		IPC:     ipc.New(time.Duration(opt.IPCTimeoutMS) * time.Millisecond),
		Life:    lifecycle.New(),
		Docs:    document.NewHub(),
	}
}

// NewDocHub 建文档层广播中心。
func NewDocHub() *DocHub { return document.NewHub() }

// DocSelfWatch 模拟旧方案（窗口各自监听文件变更）的残留统计。
func DocSelfWatch(fleet []DocSlot, savedDocs []string) DocStats {
	return document.SelfWatch(fleet, savedDocs)
}

// RunDocBroadcast 在同一舰队上跑文档层广播方案，返回广播中心与残留统计。
func RunDocBroadcast(fleet []DocSlot, savedDocs []string) (*DocHub, DocStats) {
	return document.RunBroadcast(fleet, savedDocs)
}

// DocBroadcastBeforeResume 跑到广播已发、挂起窗口尚未恢复的时点。
func DocBroadcastBeforeResume(fleet []DocSlot, savedDocs []string) *DocHub {
	return document.BroadcastBeforeResume(fleet, savedDocs)
}

// DemoFleet 返回 20 窗口（挂起 7、可见 13）的复现样本。
func DemoFleet() []DocSlot { return document.DemoFleet() }

// DemoSaves 返回样本期内的文档保存顺序。
func DemoSaves() []string { return document.DemoSaves() }

// NewTray 建托盘菜单。
func NewTray(items []TrayItem) *tray.Menu { return tray.New(items) }

// DecideUpdate 做灰度判定。
func DecideUpdate(failPercent, limit int, p *Plan) string {
	if p == nil {
		return "skip"
	}
	return update.Decide(failPercent, limit, p)
}
