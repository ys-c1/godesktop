package main

import (
	"fmt"
	"os"

	"godesktop/api"
	"godesktop/internal/table"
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

	demoTableAccess()
}

// demoTableAccess 端到端演示窗口表格的读屏语义：必关联集合、跨页重复表头、
// 两版朗读对照、按列跳转与键盘/焦点/朗读一致性。完整两版核对见 cmd/tablesim。
func demoTableAccess() {
	fmt.Println("\n--- 无障碍：表格表头关联、行列播报、跨页重复、按列跳转 ---")
	book := table.CanonicalBook()
	pages := book.Pages()
	mandatory := book.MandatoryCellIDs()
	fmt.Printf("标准表《%s》：%d 列 %d 行，每页 %d 行 -> %d 页；必须关联表头的单元格集合 = %d 个数据格；每页重复 %d 个表头实例\n",
		book.Caption, len(book.Columns), len(book.Rows), book.PageSize, len(pages), len(mandatory), len(book.Columns))

	p2 := pages[1]
	cell := p2.CellAt(3, 4) // 第二页第 3 网格行第 4 列：12-07 成交额
	fmt.Printf("核心格 %s（值 %s）：\n", cell.ID, cell.Text)
	fmt.Printf("  不关联版朗读：%q\n", p2.SpeakFlat(cell).Text)
	fmt.Printf("  关联版朗读：%q\n", p2.SpeakAssociated(cell).Text)

	legacy := table.RunSession(table.CanonicalSession(), table.ArmLegacy)
	linked := table.RunSession(table.CanonicalSession(), table.ArmAssociated)
	lw := 0
	for _, r := range legacy {
		if r.Wrong {
			lw++
		}
	}
	aw := 0
	for _, r := range linked {
		if r.Wrong {
			aw++
		}
	}
	fmt.Printf("标准书核对：不关联版读错列 %d/%d；关联后读错列 %d/%d\n", lw, len(legacy), aw, len(linked))

	script := []table.Step{
		{Key: table.KeyRight, WantCell: "metrics-p1-r01-c2"},
		{Key: table.ColumnJumpKey(5), WantCell: "metrics-p1-r01-c5"},
		{Key: table.KeyDown, WantCell: "metrics-p1-r02-c5"},
		{Key: table.KeyCtrlEnd, WantCell: "metrics-p1-r05-c5"},
	}
	rep := table.CheckKeyboardSpeech(pages[0], script)
	fmt.Printf("键盘脚本核对：AllOK=%v（Tab 顺序==行优先视觉顺序=%v，逐步行列/表头朗读一致=%v）\n",
		rep.AllOK, rep.OrderOK, rep.FocusOK && rep.SpeechOK)

	bn := table.NewBookNavigator(book)
	bn.GoToColumn(4)
	for i := 0; i < 4; i++ {
		bn.Move(table.KeyDown)
	}
	cross := bn.Move(table.KeyDown)
	fmt.Printf("跨页按列走位：第1页末行第4列再按 Down -> 第%d页 %s（%s）\n",
		bn.Page(), cross.ToID, cross.Speech.Text)
	fmt.Println("完整 48% 两版对照与 1625 事件核对：go run ./cmd/tablesim")
}
