// Package api 是 godesktop 的对外入口。
package api

import (
	"time"

	"godesktop/internal/dropzone"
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
	// Drop 是主窗口投放区与托盘图标共用的唯一拖放管线：同一套规则、
	// 同一个接收端。托盘投放控制器由 NewTrayDrop 挂到它上面。
	Drop *dropzone.Pipeline
}

// New 建应用。
func New(opt Options) *App {
	return &App{
		Opt:     opt,
		Windows: window.New(model.Rect{X: 0, Y: 0, W: opt.ScreenW, H: opt.ScreenH}),
		IPC:     ipc.New(time.Duration(opt.IPCTimeoutMS) * time.Millisecond),
		Life:    lifecycle.New(),
		Drop:    dropzone.NewPipeline(dropzone.DefaultRules(), dropzone.NewRecordingSink()),
	}
}

// NewTray 建托盘菜单。
func NewTray(items []TrayItem) *tray.Menu { return tray.New(items) }

// NewTrayDrop 在 App 共享的 Drop 管线上注册托盘图标投放目标，
// 并返回可驱动悬停变色与投放的控制器。托盘与主窗口因此共用同一规则、
// 同一交付链路（注册记录里的规则指纹与 App.Drop.Rules 一致）。
func (a *App) NewTrayDrop(targetID string) *tray.DropController {
	c := tray.NewDropController(targetID, a.Drop, tray.NewMemoryRegistrar())
	_, _ = c.Register() // MemoryRegistrar.Register 不返回错误
	return c
}

// DropToMain 走主窗口投放区入口处理一批文件（与托盘入口共用 App.Drop）。
func (a *App) DropToMain(paths []string) *dropzone.Record {
	return a.Drop.Handle(dropzone.SourceMainWindow, paths)
}

// DecideUpdate 做灰度判定。
func DecideUpdate(failPercent, limit int, p *Plan) string {
	if p == nil {
		return "skip"
	}
	return update.Decide(failPercent, limit, p)
}
