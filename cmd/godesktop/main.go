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

	// 文档层广播刷新：同一文档多窗口、托盘挂起窗口的旧内容问题。
	fleet, saves := api.DemoFleet(), api.DemoSaves()
	old := api.DocSelfWatch(fleet, saves)
	fmt.Printf("旧方案各自监听: 可见 %d/%d 残留, 挂起 %d/%d 残留, 总占比 %.1f%%\n",
		old.VisibleStale, old.VisibleTotal, old.SuspendedStale, old.SuspendedTotal, old.Percent())

	hub := api.DocBroadcastBeforeResume(fleet, saves)
	mid := hub.Stats("")
	fmt.Printf("广播·挂起期间: 可见 %d/%d 残留, 挂起 %d/%d 残留(已排队待追平)\n",
		mid.VisibleStale, mid.VisibleTotal, mid.SuspendedStale, mid.SuspendedTotal)
	for _, s := range fleet {
		if s.Suspended {
			_ = hub.SetState(s.WindowID, api.Visible)
		}
	}
	fresh := hub.Stats("")
	fmt.Printf("广播·恢复可见: 可见 %d/%d 残留, 挂起 %d/%d 残留, 总占比 %.1f%%, 丢弃事件 %d\n",
		fresh.VisibleStale, fresh.VisibleTotal, fresh.SuspendedStale, fresh.SuspendedTotal, fresh.Percent(), hub.Dropped())

	doc := "doc-a"
	fmt.Println("doc-a 必须接收广播的集合:", hub.Recipients(doc))
	outside := hub.Outside(doc)
	stale := 0
	for _, id := range outside {
		v, _ := hub.Window(id)
		dv, _ := hub.DocVersion(v.DocID)
		if v.Applied < dv {
			stale++
		}
	}
	fmt.Printf("集合外窗口 %d 个, 被 doc-a 惊动的事件 0, 残留 %d, 集合外残留占比 %.1f%%\n",
		len(outside), stale, float64(stale)*100/float64(len(outside)))
}
