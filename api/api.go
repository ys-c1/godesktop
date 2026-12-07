// Package api 是 godesktop 的对外入口。
package api

import (
	"time"

	"godesktop/internal/dropzone"
	"godesktop/internal/ipc"
	"godesktop/internal/lifecycle"
	"godesktop/internal/model"
	"godesktop/internal/recycle"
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
	// DataDir 非空时，New 自动装配同名策略记忆与回收目录
	//（<DataDir>/drop-policy.json、<DataDir>/recycle）。
	DataDir string
	// DropDir 是默认投放目标目录；为空时用 <DataDir>/inbox。
	DropDir string
	// CaseMode 同名判定大小写规则：auto/sensitive/insensitive，空为 auto。
	CaseMode dropzone.CaseMode
}

// DefaultOptions 返回默认参数。
func DefaultOptions() Options {
	return Options{IPCTimeoutMS: 800, ScreenW: 1920, ScreenH: 1080, MaxTrail: 3, CaseMode: dropzone.CaseAuto}
}

// App 把各块能力装在一起。
type App struct {
	Opt     Options
	Windows *window.Manager
	IPC     *ipc.Router
	Life    *lifecycle.Manager
	// Drop 是文件投放与同名策略服务；DataDir 为空时为 nil。
	Drop *dropzone.Service
	// Recycle 是覆盖前旧文件的回收目录；DataDir 为空时为 nil。
	Recycle *recycle.Bin
	// DropErr 记录自动装配投放能力时的错误（如 DataDir 不可写）。
	DropErr error
}

// New 建应用。
func New(opt Options) *App {
	app := &App{
		Opt:     opt,
		Windows: window.New(model.Rect{X: 0, Y: 0, W: opt.ScreenW, H: opt.ScreenH}),
		IPC:     ipc.New(time.Duration(opt.IPCTimeoutMS) * time.Millisecond),
		Life:    lifecycle.New(),
	}
	if opt.DataDir != "" {
		svc, bin, err := NewDropService(DropConfig{
			DataDir:  opt.DataDir,
			DropDir:  opt.DropDir,
			CaseMode: opt.CaseMode,
		})
		if err != nil {
			app.DropErr = err
		} else {
			app.Drop = svc
			app.Recycle = bin
		}
	}
	return app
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
