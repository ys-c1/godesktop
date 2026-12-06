// Package api 是 godesktop 的对外入口。
package api

import (
	"time"

	"godesktop/internal/activate"
	"godesktop/internal/ipc"
	"godesktop/internal/lifecycle"
	"godesktop/internal/model"
	"godesktop/internal/tray"
	"godesktop/internal/update"
	"godesktop/internal/window"
)

// MainWindowID 是托盘入口（菜单"打开"、气泡点击）要前置的主窗口编号。
const MainWindowID = "main"

// 类型别名。
type (
	Window   = model.Window
	Rect     = model.Rect
	TrayItem = model.TrayItem
	State    = lifecycle.State
	Plan     = update.Plan

	// 托盘气泡与激活链对外类型。
	Balloon          = tray.Balloon
	BalloonClick     = tray.ClickEvent
	ActivationSource = activate.Source
	ActivationResult = activate.Result
)

// 激活来源种类，与 activate 包常量一致。
const (
	SourceMenu    = activate.SourceMenu
	SourceBalloon = activate.SourceBalloon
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

// App 把各块能力装在一起。
type App struct {
	Opt       Options
	Windows   *window.Manager
	IPC       *ipc.Router
	Life      *lifecycle.Manager
	Activator *activate.Chain
	Balloons  *tray.BalloonCenter
	OS        *activate.MemoryOS
}

// New 建应用，激活链使用默认的内存窗口系统适配（放行激活）。
func New(opt Options) *App {
	return NewWithOS(opt, activate.NewMemoryOS())
}

// NewWithOS 建应用并注入窗口系统适配层，供故障注入与核对使用。
func NewWithOS(opt Options, os activate.OSPort) *App {
	wm := window.New(model.Rect{X: 0, Y: 0, W: opt.ScreenW, H: opt.ScreenH})
	return &App{
		Opt:       opt,
		Windows:   wm,
		IPC:       ipc.New(time.Duration(opt.IPCTimeoutMS) * time.Millisecond),
		Life:      lifecycle.New(),
		Activator: activate.New(wm, os),
		Balloons:  tray.NewBalloonCenter(),
		OS:        asMemoryOS(os),
	}
}

// asMemoryOS 在注入的恰好是 *MemoryOS 时保留其计数/开关，否则返回 nil
// （核对与测试可直接使用自己的 OSPort）。
func asMemoryOS(os activate.OSPort) *activate.MemoryOS {
	if m, ok := os.(*activate.MemoryOS); ok {
		return m
	}
	return nil
}

// NewTray 建托盘菜单。
func NewTray(items []TrayItem) *tray.Menu { return tray.New(items) }

// PublishBalloon 发布一条托盘气泡并返回带编号的气泡。
func (a *App) PublishBalloon(title, body string) Balloon {
	return a.Balloons.Publish(title, body)
}

// ActivateMain 是托盘菜单项与托盘气泡点击共用的【唯一】激活路径。
// 任何托盘入口要把主窗口拉到前台，都必须调用本方法，不得各自实现
// show/focus——两条实现迟早分叉。
func (a *App) ActivateMain(src ActivationSource) ActivationResult {
	return a.Activator.Run(MainWindowID, src)
}

// ClickMenuItem 处理托盘菜单项点击：未知或被启用规则禁用的项不触发；
// 启用项一律走 ActivateMain 这条与气泡相同的激活链。
// 返回的 ok 为 false 表示该项没有产生激活。
func (a *App) ClickMenuItem(menu *tray.Menu, itemID string) (ActivationResult, bool) {
	if menu == nil || itemID == "" {
		return ActivationResult{}, false
	}
	for _, it := range menu.Render() {
		if it.ID != itemID {
			continue
		}
		if !it.Enabled {
			return ActivationResult{}, false
		}
		return a.ActivateMain(ActivationSource{Kind: SourceMenu, ID: itemID}), true
	}
	return ActivationResult{}, false
}

// ClickBalloon 处理托盘气泡点击，顺序固定为：
//  1. 记录来源气泡编号（每次点击都落 Click 日志）；
//  2. 按气泡编号去重：同一条气泡连点两次，只有第一次放行；
//  3. 首次点击进入与菜单项完全相同的 ActivateMain 激活链。
//
// 返回事件记录、激活链结果（未放行时为零值）、以及链是否实际执行。
func (a *App) ClickBalloon(balloonID string) (BalloonClick, ActivationResult, bool) {
	ev := a.Balloons.Click(balloonID)
	if !ev.First {
		return ev, ActivationResult{}, false
	}
	res := a.ActivateMain(ActivationSource{Kind: SourceBalloon, ID: balloonID})
	return ev, res, true
}

// ActivationLog 返回全部激活链审计记录（菜单与气泡混在一起，带来源）。
func (a *App) ActivationLog() []ActivationResult {
	return a.Activator.Runs()
}

// DecideUpdate 做灰度判定。
func DecideUpdate(failPercent, limit int, p *Plan) string {
	if p == nil {
		return "skip"
	}
	return update.Decide(failPercent, limit, p)
}
