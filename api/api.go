// Package api 是 godesktop 的对外入口。
package api

import (
	"time"

	"godesktop/internal/ipc"
	"godesktop/internal/lifecycle"
	"godesktop/internal/model"
	"godesktop/internal/redraw"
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
	// TitleBar 是自绘标题栏的强制重绘入口；为空时主循环不接管主题重绘。
	TitleBar redraw.Surface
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
	Redraw  *redraw.Controller // 主题失效到自绘层强制重绘的统一入口，可能为空
}

// New 建应用。
func New(opt Options) *App {
	app := &App{
		Opt:     opt,
		Windows: window.New(model.Rect{X: 0, Y: 0, W: opt.ScreenW, H: opt.ScreenH}),
		IPC:     ipc.New(time.Duration(opt.IPCTimeoutMS) * time.Millisecond),
		Life:    lifecycle.New(),
	}
	if opt.TitleBar != nil {
		// 自绘层存在时才接管；构造参数已保证非空 surface 不会失败。
		app.Redraw, _ = redraw.NewController(opt.TitleBar)
	}
	return app
}

// OnThemeEvent 是主循环处理原生事件的统一入口：
// 先按平台把原生消息归一化，集合内事件触发自绘层强制重绘，
// 集合外事件原样跳过，返回值表示本次是否触发了重绘。
// 未接管自绘层（Redraw 为空）时恒返回 false。
func (a *App) OnThemeEvent(platform, native, signature string) (bool, error) {
	if a.Redraw == nil {
		return false, nil
	}
	kind := redraw.Normalize(platform, native)
	return a.Redraw.Dispatch(redraw.Event{Kind: kind, Signature: signature})
}

// ForceRedraw 主题切换确认后由主循环统一调用，绕过事件去重强制重绘。
// 未接管自绘层时返回 0。
func (a *App) ForceRedraw(windowID string) int {
	if a.Redraw == nil {
		return 0
	}
	return a.Redraw.ForceRedraw(windowID)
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
