package main

import (
	"fmt"
	"os"

	"godesktop/api"
	"godesktop/internal/audit"
	"godesktop/internal/dropzone"
	"godesktop/internal/narration"
	"godesktop/internal/tray"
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

	demoSharedDrop()
	demoNarrationPolicy()
}

// demoSharedDrop 展示主窗口投放区与托盘投放目标登记在同一 Registry、
// 共用同一条 Criteria 判定管线，落点不同但判定结果一致。
func demoSharedDrop() {
	fmt.Println("\n--- 拖放：主窗口与托盘共用同一套判定 ---")
	criteria := dropzone.Criteria{
		AllowExt: []string{".png", ".jpg"},
		Magic:    []byte{0x89, 'P', 'N', 'G'},
		MaxDepth: 3,
	}
	reg := dropzone.NewRegistry(2)
	mainTarget, err := dropzone.NewTarget("main-drop", dropzone.ScopeMainWindow,
		api.Rect{X: 0, Y: 0, W: 1920, H: 1080}, criteria, 2)
	if err != nil {
		panic(err)
	}
	trayTarget, err := tray.NewDropTarget("tray-drop", api.Rect{X: 1900, Y: 1000, W: 120, H: 120}, criteria, 2)
	if err != nil {
		panic(err)
	}
	if err := reg.Register(mainTarget); err != nil {
		panic(err)
	}
	if err := reg.Register(trayTarget.Target); err != nil {
		panic(err)
	}

	paths := []string{"shot.PNG", "note.txt"}
	heads := map[string][]byte{"shot.PNG": {0x89, 'P', 'N', 'G', 0x0D, 0x0A}}
	_, vm := reg.HandleAt(500, 400, paths, heads)
	tg, vt := reg.HandleAt(1950, 1050, paths, heads)
	fmt.Printf("主窗口落点(500,400)：接受=%v 拒绝=%v（%s）\n", vm.Accepted, vm.Rejected, vm.Reason["note.txt"])
	fmt.Printf("托盘落点(1950,1050)->目标 %s：接受=%v 拒绝=%v（%s）\n", tg.ID, vt.Accepted, vt.Rejected, vt.Reason["note.txt"])
	fmt.Printf("同一套判定结果一致：%v；托盘包装直连判定：%v\n",
		equalVerdict(vm, vt), trayTarget.Judge(paths, heads).Accepted)
}

func equalVerdict(a, b *dropzone.Verdict) bool {
	if len(a.Accepted) != len(b.Accepted) || len(a.Rejected) != len(b.Rejected) {
		return false
	}
	for i := range a.Accepted {
		if a.Accepted[i] != b.Accepted[i] {
			return false
		}
	}
	return true
}

// demoNarrationPolicy 跑黄金展开片段：动画开始暂停、结束发带新行列的通知、
// 按动画后布局重建顺序恢复朗读；核对错读为 0。
func demoNarrationPolicy() {
	fmt.Println("\n--- 无障碍：展开动画期间暂停朗读，通知带新行列，按新布局重排恢复 ---")
	ep := audit.MandatoryEpisodes()[0] // gold-expand：3 列 -> 4 列，d 从 (2,1) 到 (1,4)
	res, heard := audit.RunTranscript(ep, narration.DefaultConfig())
	fmt.Printf("片段 %s（%s，动画 %dms）：读错=%d 打断旧句=%d 带位置通知=%d 通知开始=%dms 恢复开始=%dms\n",
		ep.ID, ep.Kind, ep.AnimMS, res.Wrong, res.Interrupted,
		res.PositionedNotices, res.NoticeStartMS, res.ResumeStartMS)
	for _, u := range heard {
		if u.Kind == narration.UtterNotice {
			fmt.Println("  通知:", u.Text)
		}
		if u.Kind == narration.UtterTraversal && u.ItemID == "d" && u.Start >= 0 {
			fmt.Printf("  恢复朗读 d：%s（新行列 %d,%d，开始于 %dms）\n", u.Text, u.Row, u.Col, u.Start.Milliseconds())
		}
	}
	fmt.Println("  对照基线（无通知无暂停）同一片段会念 d 为第2行第1列，与动画后第1行第4列不符。")
	fmt.Println("  完整两版对照与参数扫描：go run ./cmd/accesssim")
}
