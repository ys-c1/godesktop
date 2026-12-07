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
	Window        = model.Window
	Rect          = model.Rect
	TrayItem      = model.TrayItem
	State         = lifecycle.State
	Plan          = update.Plan
	Selector      = update.Selector
	Package       = update.Package
	BaselineTable = update.BaselineTable
	Assumptions   = update.Assumptions
	Metrics       = update.Metrics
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

// NewUpdateSelector 建按跨度分档的基线选择器，table 传 nil 用默认表。
func NewUpdateSelector(table *BaselineTable) *Selector {
	return update.NewSelector(table)
}

// LoadBaselineTable 从 JSON 配置加载并校验基线表。
func LoadBaselineTable(path string) (*BaselineTable, error) {
	return update.LoadTable(path)
}

// DefaultBaselineTable 返回内置默认分档表。
func DefaultBaselineTable() *BaselineTable { return update.DefaultTable() }

// CompareUpdateStrategy 在同一组假设下核对两种策略的失败率与体积。
func CompareUpdateStrategy(table *BaselineTable, a Assumptions) (fixed, tiered Metrics) {
	return update.EvalFixedAdjacent(table, a), update.EvalTiered(table, a)
}

// DefaultAssumptions 返回核对用默认假设（span>=2 请求占 18%）。
func DefaultAssumptions() Assumptions { return update.DefaultAssumptions() }
