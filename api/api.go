// Package api 是 godesktop 的对外入口。
package api

import (
	"os"
	"time"

	"godesktop/internal/ipc"
	"godesktop/internal/lifecycle"
	"godesktop/internal/model"
	"godesktop/internal/transfer"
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

	TransferResult   = transfer.Result
	TransferFailure  = transfer.Failure
	TransferProgress = window.Progress
)

// Options 是所有可调参数的唯一入口。
type Options struct {
	IPCTimeoutMS int
	ScreenW      int
	ScreenH      int
	MaxTrail     int
	MaxAttempts  int // 单文件入库尝试次数上限（含首次）
}

// DefaultOptions 返回默认参数。
func DefaultOptions() Options {
	return Options{IPCTimeoutMS: 800, ScreenW: 1920, ScreenH: 1080, MaxTrail: 3, MaxAttempts: transfer.DefaultMaxAttempts}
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

// ImportFiles 把一批拖入的文件复制入库，返回结果与窗口侧进度条。
// 单个文件的尝试次数取 Opt.MaxAttempts，失败保留原始路径。
func (a *App) ImportFiles(destDir string, paths []string) (TransferResult, *TransferProgress) {
	var total int64
	for _, p := range paths {
		if info, err := os.Stat(p); err == nil && info.Mode().IsRegular() {
			total += info.Size()
		}
	}
	prog := window.NewProgress(total)
	eng := &transfer.Engine{
		DestDir:     destDir,
		MaxAttempts: a.Opt.MaxAttempts,
		Progress:    prog,
	}
	return eng.Run(paths), prog
}

// RetryFiles 报告必须重试的文件集合（原始路径）。
func RetryFiles(r TransferResult) []string { return transfer.RetrySet(r) }

// ResidualTempFiles 返回目录里残留的入库临时文件条数。
func ResidualTempFiles(dir string) (int, error) { return transfer.ResidualTemps(dir) }
