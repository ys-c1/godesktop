// Package api 是 godesktop 的对外入口。
package api

import (
	"time"

	"godesktop/internal/datastore"
	"godesktop/internal/ipc"
	"godesktop/internal/lifecycle"
	"godesktop/internal/migrate"
	"godesktop/internal/model"
	"godesktop/internal/rolllock"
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

	// 数据版本与回滚相关类型。
	Data           = datastore.Data
	Record         = datastore.Record
	RollbackPlan   = rolllock.Plan
	RollbackReport = rolllock.Report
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

// 回滚策略常量，转发到 rolllock，避免调用方直接依赖 internal 包。
const (
	RollbackDowngradeData = rolllock.StrategyDowngrade
	RollbackKeepCompat    = rolllock.StrategyCompat
)

// 数据版本错误别名，供调用方用 errors.Is 判定。
var (
	ErrDataVersionMismatch = datastore.ErrVersionMismatch
	ErrDataVersionTooNew   = datastore.ErrVersionTooNew
	ErrDataVersionTooOld   = datastore.ErrVersionTooOld
	ErrRollbackBlocked     = rolllock.ErrBlocked
)

// NewDataStore 建带版本号的数据存储，dir 是本地数据目录。
func NewDataStore(dir string) *datastore.Store {
	return datastore.New(dir)
}

// NewMigrateEngine 用内置的 v1<->v2 双向迁移建引擎。
func NewMigrateEngine() (*migrate.Engine, error) {
	return migrate.New(migrate.DemoSteps()...)
}

// NewRollback 装配回滚编排器：存储 + 迁移引擎。
func NewRollback(store *datastore.Store, engine *migrate.Engine) *rolllock.Orchestrator {
	return rolllock.New(store, engine)
}

// ReconcileRollback 核对实测启动失败占比，并摊开两种回滚策略的结果。
func ReconcileRollback(total, failed, reportedPct int) (int, []rolllock.StrategyOutcome, error) {
	return rolllock.Reconcile(rolllock.FailureSample{Total: total, Failed: failed}, reportedPct)
}
