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
	Window       = model.Window
	Rect         = model.Rect
	Screen       = model.Screen
	SnapSnapshot = model.SnapSnapshot
	TrayItem     = model.TrayItem
	State        = lifecycle.State
	Plan         = update.Plan

	// ScreenQuerier 实时查询系统屏幕列表，实现方不得缓存结果。
	ScreenQuerier = window.ScreenQuerier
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

// NewWithScreens 建应用，屏幕信息每次实时向 q 查询，不默认主屏。
func NewWithScreens(opt Options, q ScreenQuerier) *App {
	a := New(opt)
	a.Windows = window.NewWithScreens(q)
	return a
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
