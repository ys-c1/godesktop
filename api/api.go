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
	Window   = model.Window
	Rect     = model.Rect
	TrayItem = model.TrayItem
	State    = lifecycle.State
	Plan     = update.Plan

	// RetentionConfig/RetentionPlan 是整包与差分保留窗口的配置与核算结果。
	RetentionConfig = update.RetentionConfig
	RetentionPlan   = update.RetentionPlan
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

// DefaultRetentionConfig 返回回滚包保留窗口的默认标定。
func DefaultRetentionConfig() RetentionConfig { return update.DefaultRetentionConfig() }

// PlanRetention 计算“必须保留整包”的版本窗口与逐跨度体积/成功率核对表。
// versions[0] 为当前坏版本，versions[k] 为跨度 k 的回滚目标版本。
func PlanRetention(cfg RetentionConfig, versions []string) *RetentionPlan {
	return update.PlanRetention(cfg, versions)
}

// RetentionVersionTrain 是演示用版本序列（索引即版本跨度）。
var RetentionVersionTrain = update.VersionTrain
