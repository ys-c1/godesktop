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
	IPCTimeoutMS int
	ScreenW      int
	ScreenH      int
	MaxTrail     int
	LockPath     string // 单实例锁路径；空则用 lifecycle.DefaultLockPath
	LockTTLMS    int    // 锁过期时间；0 则用 lifecycle.DefaultTTL（仅无存活检测平台的兜底判据）
}

// DefaultOptions 返回默认参数。
func DefaultOptions() Options {
	return Options{
		IPCTimeoutMS: 800,
		ScreenW:      1920,
		ScreenH:      1080,
		MaxTrail:     3,
		LockTTLMS:    int(lifecycle.DefaultTTL / time.Millisecond),
	}
}

// App 把五块能力装在一起。
type App struct {
	Opt     Options
	Windows *window.Manager
	IPC     *ipc.Router
	Life    *lifecycle.Manager
}

// New 建应用。Life 持有跨进程单实例锁管理器；TryStart 之前不做任何文件 I/O。
func New(opt Options) *App {
	return &App{
		Opt:     opt,
		Windows: window.New(model.Rect{X: 0, Y: 0, W: opt.ScreenW, H: opt.ScreenH}),
		IPC:     ipc.New(time.Duration(opt.IPCTimeoutMS) * time.Millisecond),
		Life: lifecycle.NewWithLock(lifecycle.LockOptions{
			Path:      opt.LockPath,
			TTL:       time.Duration(opt.LockTTLMS) * time.Millisecond,
			Heartbeat: lifecycle.DefaultHeartbeat,
		}),
	}
}

// NewTray 建托盘菜单。
func NewTray(items []TrayItem) *tray.Menu { return tray.New(items) }

// LockStatus 返回锁文件当前状态的描述。
func LockStatus(path string) (string, error) { return lifecycle.Status(path) }

// ClearLock 手工清理残留锁文件。force=false 时拒绝清理仍有存活持有者的锁；
// 这是"应用崩溃后残留锁文件、又不想重启系统"时的出口，也可直接 rm 锁文件。
func ClearLock(path string, force bool) (string, error) {
	h, err := lifecycle.RemoveLock(path, force)
	if err != nil {
		return "", err
	}
	if h == nil {
		return "空闲（无锁文件）", nil
	}
	if force {
		return h.Describe() + "（已强制清理；若该进程仍在运行，会出现两个实例）", nil
	}
	return "已清理：" + h.Describe(), nil
}

// DecideUpdate 做灰度判定。
func DecideUpdate(failPercent, limit int, p *Plan) string {
	if p == nil {
		return "skip"
	}
	return update.Decide(failPercent, limit, p)
}
