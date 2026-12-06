// Package api 是 godesktop 的对外入口。
package api

import (
	"time"

	"godesktop/internal/installer"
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

	Account    = installer.Account
	PathPlan   = installer.PathPlan
	Receipt    = installer.Receipt
	Installer  = installer.Installer
	InstallRes = installer.Result
	Platform   = installer.Platform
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

// Checklist 返回必须降级到用户目录的安装路径集合。
func Checklist(platform Platform, home, app string) ([]PathPlan, error) {
	return installer.Checklist(platform, home, app)
}

// Tally 统计两条权限路径与两种账户下的失败、静默失败。
func Tally(results []InstallRes) installer.AccountMetrics {
	return installer.Tallies(results)
}

// CompareInstall 核对降级前后的失败占比。
func CompareInstall(before, after []InstallRes) installer.Comparison {
	return installer.Compare(before, after)
}

// DecideUpdate 做灰度判定。
func DecideUpdate(failPercent, limit int, p *Plan) string {
	if p == nil {
		return "skip"
	}
	return update.Decide(failPercent, limit, p)
}
