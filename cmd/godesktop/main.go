package main

import (
	"fmt"
	"os"
	"time"

	"godesktop/api"
	"godesktop/internal/window"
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

	demoSnapshotRecovery(app)

	_ = app.IPC.Register("ping", func(p string) (string, error) { return "pong:" + p, nil })
	out, err := app.IPC.Call("ping", "hi")
	fmt.Println("ipc:", out, err)

	menu := api.NewTray([]api.TrayItem{{ID: "open", Label: "打开", Enabled: true}, {ID: "exit", Label: "退出", Enabled: true}})
	menu.Rule(func(it api.TrayItem) bool { return it.ID != "exit" })
	fmt.Println("tray enabled:", menu.Enabled(), "check:", menu.SetChecked("open", true))

	plan := api.Plan{Version: "1.2.0", Percent: 10}
	fmt.Println("offer:", plan.ShouldOffer("user-1"), "decide:", api.DecideUpdate(1, 5, &plan), "percent:", plan.Percent)
}

// demoSnapshotRecovery 演示快照版本化、旧格式迁移、整体校验回退、
// 拔线后的恢复路径二次夹屏，以及历史记录的条数/年龄上限。
func demoSnapshotRecovery(app *api.App) {
	fmt.Println("\n-- 快照恢复治理 --")
	now := time.Now()

	// 1) 当前格式带版本号，编解码往返。
	s := window.NewSnapshot(app.Windows.Snapshot(), app.Windows.Screen(), now)
	data, err := window.EncodeSnapshot(s)
	if err != nil {
		panic(err)
	}
	loaded, err := window.DecodeSnapshot(data)
	fmt.Printf("v1 快照往返: version=%d records=%d decode_err=%v\n", loaded.Version, len(loaded.Records), err)

	// 2) 第一项：无版本号旧快照（裸数组 + 旧扁平字段）由一次迁移读出真实坐标。
	legacy := []byte(`[{"id":"old-main","title":"旧版主页","visible":true,"z":0,"x":120,"y":80,"w":700,"h":500}]`)
	old, err := window.DecodeSnapshot(legacy)
	if err != nil {
		fmt.Println("旧快照迁移失败:", err)
		return
	}
	fmt.Printf("旧快照迁移: id=%s bounds=%+v version=%d\n", old.Records[0].Window.ID, old.Records[0].Window.Bounds, old.Version)

	// 3) 第二项：损坏快照被整体拒绝，App 丢弃它并回默认布局。
	bad := []byte(`{"version":1,"windows":[{"id":"broken","visible":true,"bounds":{"x":10,"y":10,"w":0,"h":100}}]}`)
	res := app.RecoverLayout(bad, now)
	top := app.Windows.Snapshot()[0]
	fmt.Printf("坏快照恢复: used_default=%v reason=%s 默认窗口=%s bounds=%v\n",
		res.UsedDefault, res.Reason, top.ID, top.Bounds)

	// 4) 第三项：保存时是双屏（外接屏在右侧），恢复时只剩 1920x1080 单屏；
	//    恢复路径按当前屏幕完整夹屏，拔线后不再越界。
	dual := window.New(api.Rect{X: 0, Y: 0, W: 3840, H: 1080})
	dual.Open(api.Window{ID: "ext", Title: "外接屏窗口", Bounds: api.Rect{X: 2600, Y: 120, W: 800, H: 600}})
	dualData, err := window.EncodeSnapshot(window.NewSnapshot(dual.Snapshot(), dual.Screen(), now))
	if err != nil {
		panic(err)
	}
	dualSnap, err := window.DecodeSnapshot(dualData)
	if err != nil {
		panic(err)
	}
	small := window.New(api.Rect{X: 0, Y: 0, W: 1920, H: 1080})
	rep := window.RestoreSnapshot(small, dualSnap, now, 0)
	fmt.Printf("拔线恢复: restored=%d ext bounds=%v（应完整落在 1920x1080 内）\n",
		rep.Restored, small.Snapshot()[0].Bounds)

	// 5) 第四项：历史窗口记录有年龄上限，三年前的记录不再被开出。
	app.History.Upsert(api.Window{ID: "ancient", Visible: true, Bounds: api.Rect{X: 1, Y: 1, W: 100, H: 100}}, now.Add(-3*365*24*time.Hour))
	app.History.Upsert(api.Window{ID: "fresh", Visible: true, Bounds: api.Rect{X: 2, Y: 2, W: 100, H: 100}}, now.Add(-24*time.Hour))
	hrep := app.RestoreHistory(now)
	fmt.Printf("历史恢复: restored=%d top=%s（ancient 被年龄上限过滤）\n", hrep.Restored, app.Windows.Top())

	fmt.Println("有无校验两版对照: make snapshot（结果落盘 artifacts/snapshot/result.json）")
}
