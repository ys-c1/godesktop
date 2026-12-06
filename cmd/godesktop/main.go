package main

import (
	"fmt"
	"os"

	"godesktop/api"
	"godesktop/internal/redraw"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: godesktop demo")
		os.Exit(2)
	}
	// 自绘标题栏把强制重绘入口注入应用，主题切换后由主循环统一触发。
	opt := api.DefaultOptions()
	opt.TitleBar = redraw.FuncSurface(func(windowID string) int {
		fmt.Printf("titlebar force-redraw: window=%q\n", windowID)
		return 1
	})
	app := api.New(opt)
	app.Windows.Open(api.Window{ID: "main", Title: "主页", Bounds: api.Rect{X: 100, Y: 100, W: 800, H: 600}})
	app.Windows.Open(api.Window{ID: "prefs", Title: "设置", Bounds: api.Rect{X: 3000, Y: 2000, W: 400, H: 300}})
	fmt.Println("top:", app.Windows.Top())
	snap := app.Windows.Snapshot()
	for _, w := range snap {
		fmt.Printf("  %s z=%d bounds=%v\n", w.ID, w.Z, w.Bounds)
	}

	_ = app.IPC.Register("ping", func(p string) (string, error) { return "pong:" + p, nil })
	out, err := app.IPC.Call("ping", "hi")
	fmt.Println("ipc:", out, err)

	menu := api.NewTray([]api.TrayItem{{ID: "open", Label: "打开", Enabled: true}, {ID: "exit", Label: "退出", Enabled: true}})
	menu.Rule(func(it api.TrayItem) bool { return it.ID != "exit" })
	fmt.Println("tray enabled:", menu.Enabled(), "check:", menu.SetChecked("open", true))

	plan := api.Plan{Version: "1.2.0", Percent: 10}
	fmt.Println("offer:", plan.ShouldOffer("user-1"), "decide:", api.DecideUpdate(1, 5, &plan), "percent:", plan.Percent)

	// 主循环收到原生消息后走统一入口：主题事件强制重绘，移动事件跳过。
	r, _ := app.OnThemeEvent("windows", "wm_themechanged", "light")
	fmt.Println("theme event redrew:", r)
	r, _ = app.OnThemeEvent("windows", "wm_move", "")
	fmt.Println("move event redrew:", r, "stats:", app.Redraw.Stats())
}
