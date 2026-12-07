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

	// 托盘图标投放：注册目标 → 拖拽悬停图标变色 → 一次拖十个文件走同一套规则。
	trayDrop := app.NewTrayDrop("tray-main")
	reg := trayDrop.Registration()
	fmt.Printf("tray drop registered: surface=%s payloads=%v rules=%s allow=%v\n",
		reg.Surface, reg.Payloads, reg.RulesFingerprint, reg.AllowExt)
	hover := trayDrop.DragEnter()
	fmt.Printf("drag over tray icon: color=%s hex=%s a11y=%q\n", hover.Color, hover.Hex, hover.A11yText())
	tenFiles := []string{
		"drop/img01.png", "drop/img02.jpg", "drop/img03.jpeg",
		"drop/img04.gif", "drop/img05.webp", "drop/doc01.pdf",
		"drop/setup.exe", "drop/run.bat", "drop/README", "drop/invoice.pdf.exe",
	}
	ev := trayDrop.Drop(tenFiles)
	fmt.Printf("tray drop 10 files: kind=%s color=%s hex=%s accepted=%d rejected=%d\n",
		ev.Kind, ev.Color, ev.Hex, len(ev.Accepted), len(ev.Rejected))
	fmt.Printf("tray icon feedback: %s | a11y=%s\n", trayDrop.Icon().Message, trayDrop.Icon().A11yText())
	mainRec := app.DropToMain(tenFiles)
	fmt.Printf("main window same batch via shared pipeline: accepted=%d rejected=%d rules=%s\n",
		len(mainRec.Verdict.Accepted), len(mainRec.Verdict.Rejected), app.Drop.Rules().Fingerprint())

	plan := api.Plan{Version: "1.2.0", Percent: 10}
	fmt.Println("offer:", plan.ShouldOffer("user-1"), "decide:", api.DecideUpdate(1, 5, &plan), "percent:", plan.Percent)
}
