// Package api 是 godesktop 的对外入口。
package api

import (
	"time"

	"godesktop/internal/ipc"
	"godesktop/internal/lifecycle"
	"godesktop/internal/model"
	"godesktop/internal/tray"
	"godesktop/internal/update"
	"godesktop/internal/window"
)

// 类型别名。
type (
	Window          = model.Window
	Rect            = model.Rect
	TrayItem        = model.TrayItem
	State           = lifecycle.State
	Plan            = update.Plan
	DowngradePlan   = update.DowngradePlan
	DowngradeConfig = update.DowngradeConfig
	DowngradePoint  = update.DowngradePoint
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

// DefaultDowngradeConfig 返回降级跨度核算的默认参数（题面锚点 + 标定值）。
func DefaultDowngradeConfig() DowngradeConfig { return update.DefaultDowngradeConfig() }

// PlanDowngrade 从测试通道切回稳定通道时，按数据结构兼容性算出允许降级的
// 跨度区间；targetSpan 超过上限时区间为空并要求先做数据迁移。
func PlanDowngrade(cfg DowngradeConfig, targetSpan int) *DowngradePlan {
	return update.PlanDowngrade(cfg, targetSpan)
}
