// Package api 是 godesktop 的对外入口。
package api

import (
	"time"

	"godesktop/internal/ipc"
	"godesktop/internal/lifecycle"
	"godesktop/internal/model"
	"godesktop/internal/topmost"
	"godesktop/internal/tray"
	"godesktop/internal/update"
	"godesktop/internal/window"
)

// 类型别名。
type (
	Window         = model.Window
	Rect           = model.Rect
	TrayItem       = model.TrayItem
	State          = lifecycle.State
	Plan           = update.Plan
	FullscreenMode = topmost.Mode
	TopmostStats   = topmost.ModeStats
)

// 前台呈现方式别名。
const (
	ModeWindowed             = topmost.Windowed
	ModeBorderlessFullscreen = topmost.BorderlessFullscreen
	ModeExclusiveFullscreen  = topmost.ExclusiveFullscreen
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
	Topmost *topmost.Manager
	IPC     *ipc.Router
	Life    *lifecycle.Manager
}

// New 建应用。
func New(opt Options) *App {
	wm := window.New(model.Rect{X: 0, Y: 0, W: opt.ScreenW, H: opt.ScreenH})
	tm, _ := topmost.New(wm)
	return &App{
		Opt:     opt,
		Windows: wm,
		Topmost: tm,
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
