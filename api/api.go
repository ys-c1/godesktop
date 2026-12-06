// Package api 是 godesktop 的对外入口。
package api

import (
	"time"

	"godesktop/internal/glass"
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

	// 毛玻璃能力探测相关类型。
	GlassDecision = glass.Decision
	GlassStyle    = glass.Style
	GlassOverride = glass.Override
	GlassResult   = glass.Result
	GlassEnv      = glass.Env
)

// 毛玻璃手动开关与样式常量透传。
const (
	GlassOverrideAuto = glass.OverrideAuto
	GlassOverrideOn   = glass.OverrideOn
	GlassOverrideOff  = glass.OverrideOff
	GlassStyleSolid   = glass.StyleSolid
	GlassStyleGlass   = glass.StyleGlass
)

// Options 是所有可调参数的唯一入口。
type Options struct {
	IPCTimeoutMS int
	ScreenW      int
	ScreenH      int
	MaxTrail     int
	// AppVersion 用于毛玻璃探测缓存的失效判定，升级后自动重探。
	AppVersion string
	// ConfigDir 是探测缓存与手动开关的落盘目录，为空则只用内存存储。
	ConfigDir string
	// GlassProbeTimeoutMS 是毛玻璃探测时限，<=0 用默认的 1000ms。
	GlassProbeTimeoutMS int
}

// DefaultOptions 返回默认参数。
func DefaultOptions() Options {
	return Options{
		IPCTimeoutMS:        800,
		ScreenW:             1920,
		ScreenH:             1080,
		MaxTrail:            3,
		AppVersion:          "0.0.0",
		GlassProbeTimeoutMS: 1000,
	}
}

// App 把各块能力装在一起。
type App struct {
	Opt     Options
	Windows *window.Manager
	IPC     *ipc.Router
	Life    *lifecycle.Manager
	Glass   *glass.Service
}

// New 建应用。
func New(opt Options) *App {
	var gs *glass.Service
	if opt.ConfigDir != "" {
		gs = glass.NewDefaultService(opt.AppVersion, opt.ConfigDir)
	} else {
		gs = glass.NewService(glass.NewHostDetector(opt.AppVersion), nil, nil)
	}
	if opt.GlassProbeTimeoutMS > 0 {
		_ = gs.SetTimeout(time.Duration(opt.GlassProbeTimeoutMS) * time.Millisecond)
	}
	return &App{
		Opt:     opt,
		Windows: window.New(model.Rect{X: 0, Y: 0, W: opt.ScreenW, H: opt.ScreenH}),
		IPC:     ipc.New(time.Duration(opt.IPCTimeoutMS) * time.Millisecond),
		Life:    lifecycle.New(),
		Glass:   gs,
	}
}

// SetGlassOverride 设置毛玻璃手动开关，非法值返回错误。
func (a *App) SetGlassOverride(o GlassOverride) error {
	return a.Glass.SetOverride(o)
}

// ResolveGlass 给出本次启动的毛玻璃材质裁决。
func (a *App) ResolveGlass() GlassDecision {
	return a.Glass.Resolve()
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
