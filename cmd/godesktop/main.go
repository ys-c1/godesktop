package main

import (
	"fmt"
	"os"

	"godesktop/api"
	"godesktop/internal/focus"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: godesktop demo|focus")
		os.Exit(2)
	}
	if os.Args[1] == "focus" {
		runFocus()
		return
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
}

// runFocus 用同一段脚本跑“转移”与“不转移”两版，并排打印计数。
func runFocus() {
	in := focus.DefaultIntent()
	legacy, err := focus.RunSession(focus.LegacyPolicy, "legacy", in)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	transfer, err := focus.RunSession(focus.TransferPolicy, "transfer", in)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Println("三类焦点时机：进入（弹窗显示）/ 存续（弹窗打开期间）/ 离开（弹窗关闭）")
	fmt.Println()
	if err := focus.Table(os.Stdout, legacy, transfer); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
