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

	// 合盖唤醒：多个模块各自登记时间跳变事件，一次 Jump 只广播一次；
	// tray 模块卸载时注销，之后的广播不再触发它。
	var wakeHits [3]int
	modules := []string{"window", "ipc", "tray"}
	subs := make([]*api.WakeSubscription, len(modules))
	for i, name := range modules {
		i := i
		subs[i] = app.Wake.Register(name, func(api.WakeJump) { wakeHits[i]++ })
	}
	app.Wake.Broadcast(api.WakeJump{Seq: 1, ID: "demo-wake-1", Gap: 15_000_000_000})
	subs[2].Unregister() // tray 卸载：必须注销
	app.Wake.Broadcast(api.WakeJump{Seq: 2, ID: "demo-wake-2", Gap: 15_000_000_000})
	fmt.Printf("wake: hits(window,ipc,tray)=%v active-registrations=%d\n", wakeHits, app.Wake.Len())
}
