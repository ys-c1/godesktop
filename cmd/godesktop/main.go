package main

import (
	"fmt"
	"os"

	"godesktop/api"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: godesktop demo")
		os.Exit(2)
	}
	app := api.New(api.DefaultOptions())
	app.Windows.Open(api.Window{ID: "main", Title: "主页", Bounds: api.Rect{X: 100, Y: 100, W: 800, H: 600}})
	app.Windows.Open(api.Window{ID: "prefs", Title: "设置", Bounds: api.Rect{X: 3000, Y: 2000, W: 400, H: 300}})
	fmt.Println("top:", app.Windows.Top())
	snap := app.Windows.Snapshot()
	for _, w := range snap {
		fmt.Printf("  %s z=%d bounds=%v\n", w.ID, w.Z, w.Bounds)
	}

	app.Topmost.Pin("main")
	app.Topmost.Pin("prefs")
	fmt.Println("必须让位窗口:", app.Topmost.MustYield(api.ModeExclusiveFullscreen))
	screen := api.Rect{X: 0, Y: 0, W: app.Opt.ScreenW, H: app.Opt.ScreenH}
	_ = app.Topmost.OnForeground(api.ModeExclusiveFullscreen, screen)
	fmt.Printf("独占全屏中置顶生效: main=%v prefs=%v\n",
		app.Topmost.EffectiveTopmost("main"), app.Topmost.EffectiveTopmost("prefs"))
	app.Topmost.OnExit()
	fmt.Printf("退出后自动恢复: main=%v prefs=%v 恢复失败=%d\n",
		app.Topmost.EffectiveTopmost("main"), app.Topmost.EffectiveTopmost("prefs"),
		app.Topmost.RestoreFailures())

	_ = app.IPC.Register("ping", func(p string) (string, error) { return "pong:" + p, nil })
	out, err := app.IPC.Call("ping", "hi")
	fmt.Println("ipc:", out, err)

	menu := api.NewTray([]api.TrayItem{{ID: "open", Label: "打开", Enabled: true}, {ID: "exit", Label: "退出", Enabled: true}})
	menu.Rule(func(it api.TrayItem) bool { return it.ID != "exit" })
	fmt.Println("tray enabled:", menu.Enabled(), "check:", menu.SetChecked("open", true))

	plan := api.Plan{Version: "1.2.0", Percent: 10}
	fmt.Println("offer:", plan.ShouldOffer("user-1"), "decide:", api.DecideUpdate(1, 5, &plan), "percent:", plan.Percent)
}
