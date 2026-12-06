// Package api 是 godesktop 的对外入口。
package api

import (
	"time"

	"godesktop/internal/i18n"
	"godesktop/internal/ipc"
	"godesktop/internal/lifecycle"
	"godesktop/internal/menu"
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
	Lang     = i18n.Lang
	MenuNode = menu.Node
	MenuTree = menu.Node
)

// 语言标识别名，方便调用方不必直接引用 internal/i18n。
const (
	LangZH = i18n.LangZH
	LangEN = i18n.LangEN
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

// App 把五块能力装在一起，并持有多语言菜单刷新编排。
type App struct {
	Opt     Options
	Windows *window.Manager
	IPC     *ipc.Router
	Life    *lifecycle.Manager

	// Lang 是按语言分包的资源管理器（进程内切换，不重启）。
	Lang *i18n.Manager
	// Menus 是主菜单树（键控节点，启动时按初始语言解析一次）。
	Menus *menu.Node
	// Tray 是可选的托盘菜单，由 AttachTray 挂入刷新点集合。
	Tray *tray.Menu
	// Switcher 是语言切换刷新点协调器。
	Switcher *LangSwitcher

	winMenus   map[string]*menu.Node // 窗口 ID -> 该窗口自有菜单/右键菜单
	winRebuild map[string]int        // 窗口 ID -> 进程内重建次数
}

// New 建应用：默认加载中文包并按中文解析主菜单树，
// 注册三个进程级刷新点（主菜单树、窗口标题、窗口级菜单）；
// 托盘刷新点在 AttachTray 时追加。
func New(opt Options) *App {
	langMgr, err := i18n.NewManager(i18n.EmbeddedFetcher{}, i18n.LangZH)
	if err != nil {
		// embed 的中文包必然存在；此处失败属于构建/打包错误，直接暴露。
		panic(err)
	}
	a := &App{
		Opt:        opt,
		Windows:    window.New(model.Rect{X: 0, Y: 0, W: opt.ScreenW, H: opt.ScreenH}),
		IPC:        ipc.New(time.Duration(opt.IPCTimeoutMS) * time.Millisecond),
		Life:       lifecycle.New(),
		Lang:       langMgr,
		Menus:      menu.Catalog(),
		winMenus:   map[string]*menu.Node{},
		winRebuild: map[string]int{},
	}
	a.Menus.Refresh(a.Lang.T)
	a.Switcher = NewLangSwitcher(a.Lang,
		RefreshPoint{
			ID:       PointMenuBar,
			Category: "主菜单树（顶层菜单 + 全部子菜单，递归刷新）",
			Run: func(_ i18n.Lang, loc *i18n.Manager) int {
				return a.Menus.Refresh(loc.T)
			},
		},
		RefreshPoint{
			ID:       PointWindowTitle,
			Category: "所有窗口标题栏（标题按 TitleKey 重新取词）",
			Run: func(_ i18n.Lang, loc *i18n.Manager) int {
				return len(a.Windows.RetitleAll(loc.T))
			},
		},
		RefreshPoint{
			ID:       PointWindowMenu,
			Category: "各窗口自有菜单/右键菜单（按窗口重建）",
			Run: func(_ i18n.Lang, loc *i18n.Manager) int {
				n := 0
				for _, t := range a.winMenus {
					n += t.Refresh(loc.T)
				}
				return n
			},
		},
	)
	return a
}

// AttachTray 挂接托盘菜单，并把“托盘菜单重取文案”追加为一个必须触发的刷新点。
func (a *App) AttachTray(m *tray.Menu) {
	a.Tray = m
	a.Switcher.Add(RefreshPoint{
		ID:       PointTray,
		Category: "托盘菜单（TrayItem.Label 按 Key 重取）",
		Run: func(_ i18n.Lang, loc *i18n.Manager) int {
			return m.Relabel(loc.T)
		},
	})
}

// RegisterWindowMenu 登记某个窗口自有的菜单/右键菜单，并立即按当前语言解析一次。
func (a *App) RegisterWindowMenu(winID string, t *menu.Node) {
	a.winMenus[winID] = t
	t.Refresh(a.Lang.T)
}

// WindowMenu 返回某窗口登记的菜单树（测试与普查用）。
func (a *App) WindowMenu(winID string) *menu.Node { return a.winMenus[winID] }

// RebuildCount 返回某窗口在进程内被重建的次数。
func (a *App) RebuildCount(winID string) int { return a.winRebuild[winID] }

// NewTray 建托盘菜单。
func NewTray(items []TrayItem) *tray.Menu { return tray.New(items) }

// DecideUpdate 做灰度判定。
func DecideUpdate(failPercent, limit int, p *Plan) string {
	if p == nil {
		return "skip"
	}
	return update.Decide(failPercent, limit, p)
}
