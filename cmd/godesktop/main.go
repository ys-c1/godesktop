package main

import (
	"fmt"
	"os"

	"godesktop/api"
	"godesktop/internal/dropzone"
)

func usage() {
	fmt.Fprintln(os.Stderr, "usage: godesktop <demo|drop|report>")
	fmt.Fprintln(os.Stderr, "  demo    原有骨架演示（窗口栈/IPC/托盘/更新）")
	fmt.Fprintln(os.Stderr, "  drop    同名策略端到端演示：三同名事故、询问与记忆、回收一键找回")
	fmt.Fprintln(os.Stderr, "  report  输出同名策略核对表（覆盖次数与确认率）")
}

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	switch os.Args[1] {
	case "demo":
		runDemo()
	case "drop":
		if err := runDropDemo(); err != nil {
			fmt.Fprintln(os.Stderr, "drop 演示失败：", err)
			os.Exit(1)
		}
	case "report":
		fmt.Print(dropzone.BuildReport().RenderMarkdown())
	case "help", "-h", "--help":
		usage()
	default:
		// 兼容旧用法：带任意参数仍运行骨架演示。
		runDemo()
	}
}

// runDemo 是最初的骨架演示。
func runDemo() {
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
