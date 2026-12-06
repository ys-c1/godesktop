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
	app.Windows.Open(api.Window{ID: api.MainWindowID, Title: "主页", Bounds: api.Rect{X: 100, Y: 100, W: 800, H: 600}})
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

	// —— 托盘入口激活演示：菜单项与气泡走同一条激活链 ——
	fmt.Println("\n== 托盘菜单「打开」点击 ==")
	res, ok := app.ClickMenuItem(menu, "open")
	printChain("menu:open", ok, res)

	fmt.Println("\n== 托盘气泡点击（同一条气泡连点两次）==")
	b := app.PublishBalloon("更新提醒", "godesktop 1.2.0 已就绪，点击查看")
	for i := 1; i <= 2; i++ {
		ev, res, ran := app.ClickBalloon(b.ID)
		fmt.Printf("第 %d 次点击 气泡=%s 记录=%s 首次放行=%v 链执行=%v\n", i, b.ID, ev.BalloonID, ev.First, ran)
		if ran {
			printChain("balloon:"+b.ID, ran, res)
		}
	}

	fmt.Println("\n== 第二条气泡点击（不同编号，应再次激活）==")
	b2 := app.PublishBalloon("托盘提示", "有新的拖放模块可用")
	ev, res, ran := app.ClickBalloon(b2.ID)
	fmt.Printf("点击 气泡=%s 首次放行=%v 链执行=%v 前置=%v\n", ev.BalloonID, ev.First, ran, res.BroughtFront)

	fmt.Printf("\n激活链审计：共 %d 次运行；气泡点击日志 %d 条\n",
		app.Activator.Count(), len(app.Balloons.Clicks()))
	for _, r := range app.ActivationLog() {
		fmt.Printf("  source=%s/%s target=%s front=%s brought=%v flash=%v steps=%d\n",
			r.Source.Kind, r.Source.ID, r.Target, r.Foreground, r.BroughtFront, r.Flashed, len(r.Steps))
	}
}

// printChain 按调用顺序打印链上每一步的记录。
func printChain(label string, ok bool, res api.ActivationResult) {
	fmt.Printf("[%s] 触发=%v 前置成功=%v 前台=%q 闪烁兜底=%v\n",
		label, ok, res.BroughtFront, res.Foreground, res.Flashed)
	for _, s := range res.Steps {
		mark := "OK "
		if !s.OK {
			mark = "ERR"
		}
		extra := ""
		if s.Err != "" {
			extra = " " + s.Err
		} else if s.Note != "" {
			extra = " " + s.Note
		}
		fmt.Printf("  [%s] %-9s%s\n", mark, s.Name, extra)
	}
}
