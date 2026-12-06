package api

import "godesktop/internal/menu"

// NewShowcaseApp 组装一个带完整多语言菜单面的演示/取证应用，
// 也是刷新点集合的标准接线样板：
//
//   - 主菜单树：New 已装入 40 节点标准目录（menu.Catalog）；
//   - 窗口：main/prefs/logs 带 TitleKey（切语言要重新取标题），
//     splash 是无 key 的字面标题窗口（不受语言切换影响）；
//   - 托盘：4 个带 Key 的托盘项，挂入 menu.tray 刷新点；
//   - 窗口菜单：main 3 项、prefs 2 项，登记为 window.menu 刷新点的重建对象。
func NewShowcaseApp(opt Options) *App {
	a := New(opt)
	a.Windows.Open(Window{ID: "main", TitleKey: "title.main", Title: a.Lang.T("title.main"), Kind: "main", Bounds: Rect{X: 100, Y: 100, W: 800, H: 600}})
	a.Windows.Open(Window{ID: "prefs", TitleKey: "title.prefs", Title: a.Lang.T("title.prefs"), Kind: "prefs", Bounds: Rect{X: 200, Y: 200, W: 400, H: 300}})
	a.Windows.Open(Window{ID: "logs", TitleKey: "title.logs", Title: a.Lang.T("title.logs"), Kind: "logs", Bounds: Rect{X: 300, Y: 300, W: 600, H: 400}})
	a.Windows.Open(Window{ID: "splash", Title: "godesktop", Kind: "splash", Bounds: Rect{X: 400, Y: 400, W: 320, H: 200}})

	tray := NewTray([]TrayItem{
		{ID: "tray-show", Key: "tray.show", Label: a.Lang.T("tray.show"), Enabled: true},
		{ID: "tray-pause", Key: "tray.pause", Label: a.Lang.T("tray.pause"), Enabled: true},
		{ID: "tray-update", Key: "tray.checkupdate", Label: a.Lang.T("tray.checkupdate"), Enabled: true},
		{ID: "tray-quit", Key: "tray.quit", Label: a.Lang.T("tray.quit"), Enabled: true},
	})
	tray.Rule(func(it TrayItem) bool { return it.ID != "tray-quit" })
	a.AttachTray(tray)

	a.RegisterWindowMenu("main", menu.ContextMain())
	a.RegisterWindowMenu("prefs", menu.ContextPrefs())
	return a
}
