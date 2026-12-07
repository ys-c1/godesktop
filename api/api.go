// Package api 是 godesktop 的对外入口。
package api

import (
	"time"

	"godesktop/internal/bandwidth"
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

	// 后台下载限速相关类型。
	ThrottleConfig     = bandwidth.Config
	ThrottlePlan       = bandwidth.Plan
	ThrottleController = bandwidth.Controller
	ThrottleDecision   = bandwidth.Decision
	ThrottleJob        = bandwidth.Job
	ProcessInfo        = bandwidth.Process
	ForegroundSnapshot = bandwidth.Snapshot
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

// App 把五块能力装在一起。
type App struct {
	Opt     Options
	Windows *window.Manager
	IPC     *ipc.Router
	Life    *lifecycle.Manager
}

// New 建应用。
func New(opt Options) *App {
	return &App{
		Opt:     opt,
		Windows: window.New(model.Rect{X: 0, Y: 0, W: opt.ScreenW, H: opt.ScreenH}),
		IPC:     ipc.New(time.Duration(opt.IPCTimeoutMS) * time.Millisecond),
		Life:    lifecycle.New(),
	}
}

// NewTray 建托盘菜单。
func NewTray(items []TrayItem) *tray.Menu { return tray.New(items) }

// DecideUpdate 做灰度判定。
func DecideUpdate(failPercent, limit int, p *Plan) string {
	if p == nil {
		return "skip"
	}
	return update.Decide(failPercent, limit, p)
}

// 限速状态别名。
const (
	ThrottleUnthrottled = bandwidth.StateUnthrottled
	ThrottleThrottled   = bandwidth.StateThrottled
	ThrottleLifted      = bandwidth.StateLifted
	ThrottlePaused      = bandwidth.StatePaused
)

// DefaultThrottleConfig 返回后台下载限速的默认标定（题面锚点 + 工程值）。
func DefaultThrottleConfig() ThrottleConfig { return bandwidth.DefaultConfig() }

// DeriveThrottlePlan 推导后台下载带宽上限区间，并核对两端差值。
func DeriveThrottlePlan(cfg ThrottleConfig) *ThrottlePlan {
	return bandwidth.DerivePlan(cfg)
}

// NewThrottleController 建限速控制器（持有临时解除与手动暂停状态）。
func NewThrottleController(p *ThrottlePlan) *ThrottleController {
	return bandwidth.NewController(p)
}

// NewThrottleJob 建可暂停的安装包下载任务。
func NewThrottleJob(totalMB float64) *ThrottleJob { return bandwidth.NewJob(totalMB) }
