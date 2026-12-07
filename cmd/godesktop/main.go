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

	if len(os.Args) > 1 && os.Args[1] == "baseline" {
		demoBaseline()
	}
}

func demoBaseline() {
	sel := api.NewUpdateSelector(nil)
	cases := [][2]string{
		{"1.3.0", "1.4.0"}, // span=1
		{"1.2.0", "1.4.0"}, // span=2
		{"1.1.0", "1.4.0"}, // span=3
		{"1.0.0", "1.4.0"}, // span=4
	}
	fmt.Println("== 按跨度分档 ==")
	for _, c := range cases {
		span, _ := sel.SpanOf(c[0], c[1])
		pkg, err := sel.Select(c[0], c[1])
		if err != nil {
			fmt.Printf("%s->%s span=%d 错误: %v\n", c[0], c[1], span, err)
			continue
		}
		fmt.Printf("%s->%s span=%d kind=%s anchor=%s size=%dMB steps=%d reason=%s\n",
			c[0], c[1], span, pkg.Kind, pkg.Anchor, pkg.SizeMB, len(pkg.Steps), pkg.Reason)
	}

	fmt.Println("== 策略核对（默认假设：span>=2 请求占 18%） ==")
	fixed, tiered := api.CompareUpdateStrategy(api.DefaultBaselineTable(), api.DefaultAssumptions())
	fmt.Printf("固定相邻 失败率=%.1f%% 平均体积=%.1fMB (蒙特卡洛 %.1f%%)\n",
		fixed.FailRate*100, fixed.AvgSizeMB, fixed.MCFailRate*100)
	fmt.Printf("按跨度档 失败率=%.1f%% 平均体积=%.1fMB (蒙特卡洛 %.1f%%)\n",
		tiered.FailRate*100, tiered.AvgSizeMB, tiered.MCFailRate*100)
}
