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

	_ = app.IPC.Register("ping", func(p string) (string, error) { return "pong:" + p, nil })
	out, err := app.IPC.Call("ping", "hi")
	fmt.Println("ipc:", out, err)

	menu := api.NewTray([]api.TrayItem{{ID: "open", Label: "打开", Enabled: true}, {ID: "exit", Label: "退出", Enabled: true}})
	menu.Rule(func(it api.TrayItem) bool { return it.ID != "exit" })
	fmt.Println("tray enabled:", menu.Enabled(), "check:", menu.SetChecked("open", true))

	plan := api.Plan{Version: "1.2.0", Percent: 10}
	fmt.Println("offer:", plan.ShouldOffer("user-1"), "decide:", api.DecideUpdate(1, 5, &plan), "percent:", plan.Percent)

	// 打开 85 个项目目录：句柄预算 24，其余按最近访问退到轮询。
	for i := 0; i < 85; i++ {
		app.Watches.Open(fmt.Sprintf("project-%02d", i))
	}
	scope := app.Watches.Scope()
	fmt.Printf("watch: %s\n", app.Watches.String())
	fmt.Printf("  watched=%d cold=%d retrying=%d abandoned=%d\n",
		len(scope.Watched), len(scope.Cold), len(scope.Retrying), len(scope.Abandoned))
	for _, a := range app.Watches.Alerts() {
		fmt.Printf("  alert: %s 连续失败 %d 次（%s）\n", a.Dir, a.Failures, a.Reason)
	}
}
