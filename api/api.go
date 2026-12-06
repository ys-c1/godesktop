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
)

// Options 是所有可调参数的唯一入口。
type Options struct {
	IPCTimeoutMS      int
	ScreenW           int
	ScreenH           int
	MaxTrail          int
	MaxHistoryRecords int           // 历史窗口记录条数上限，<=0 用 window 默认（200）
	MaxRecordAge      time.Duration // 历史/快照记录年龄上限，<=0 用 window 默认（365 天）
}

// DefaultOptions 返回默认参数。
func DefaultOptions() Options {
	return Options{
		IPCTimeoutMS:      800,
		ScreenW:           1920,
		ScreenH:           1080,
		MaxTrail:          3,
		MaxHistoryRecords: window.MaxHistoryRecords,
		MaxRecordAge:      window.DefaultMaxRecordAge,
	}
}

// App 把五块能力装在一起。
type App struct {
	Opt     Options
	Windows *window.Manager
	IPC     *ipc.Router
	Life    *lifecycle.Manager
	History *window.HistoryStore
}

// New 建应用。
func New(opt Options) *App {
	return &App{
		Opt:     opt,
		Windows: window.New(model.Rect{X: 0, Y: 0, W: opt.ScreenW, H: opt.ScreenH}),
		IPC:     ipc.New(time.Duration(opt.IPCTimeoutMS) * time.Millisecond),
		Life:    lifecycle.New(),
		History: window.NewHistoryStore(opt.MaxHistoryRecords, opt.MaxRecordAge),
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
