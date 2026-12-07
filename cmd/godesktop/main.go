package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"godesktop/api"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: godesktop demo | rollback-demo")
		os.Exit(2)
	}
	switch os.Args[1] {
	case "rollback-demo":
		runRollbackDemo()
	default:
		runDemo()
	}
}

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

// runRollbackDemo 复现并修复“只回退程序、不回退数据”的事故。
func runRollbackDemo() {
	dir := filepath.Join(os.TempDir(), "godesktop-rollback-demo")
	store := api.NewDataStore(dir)
	engine, err := api.NewMigrateEngine()
	if err != nil {
		fail(err)
	}

	// 现场：新版已把本地数据迁移到 v2（含旧版读不懂的 usage 集合与 mode 字段）。
	err = store.Save(api.Data{
		Version: 2,
		Records: []api.Record{
			{ID: "p1", Kind: "prefs", Data: []byte(`{"theme":"dark","mode":"auto"}`)},
			{ID: "u1", Kind: "usage", Data: []byte(`{"events":3}`)},
		},
	})
	if err != nil {
		fail(err)
	}

	// 旧程序只认 v1：第一次（回滚前）版本校验就该判定“数据太新”。
	if err := store.CheckVersion(1); errors.Is(err, api.ErrDataVersionTooNew) {
		fmt.Printf("[回滚前校验] 如预期拦截：%v\n", err)
	} else {
		fail(fmt.Errorf("应判定数据版本过高，实得 %v", err))
	}

	// 摊开两版策略与 23% 启动失败。
	rate, outcomes, err := api.ReconcileRollback(100, 23, 23)
	if err != nil {
		fail(err)
	}
	fmt.Printf("[失败核对] 只回退程序不回退数据，启动失败占比 %d%%\n", rate)
	for _, oc := range outcomes {
		fmt.Printf("  - 策略 %s：失败 %d%%，拦截=%t（%s）\n", oc.Strategy, oc.FailRatePct, oc.Blocked, oc.Note)
	}

	// 执行“回退数据”策略：编排器内部回滚前后各校验一次版本，并置重启标记。
	rb := api.NewRollback(store, engine)
	rep, err := rb.Run(api.RollbackPlan{FromApp: 2, ToApp: 1, Strategy: api.RollbackDowngradeData})
	if err != nil {
		fail(err)
	}
	fmt.Printf("[执行回退] 版本 v%d->v%d，条数 %d->%d，丢失 %d 条，回退集合 %v\n",
		rep.BeforeVer, rep.AfterVer, rep.BeforeCount, rep.AfterCount, rep.Lost, rep.Reverted)

	// 回滚后必须重启一次，新进程再校验版本与重启标记。
	if err := rb.Restart().VerifyAfterRestart(true, 1); err != nil {
		fail(err)
	}
	if _, err := store.Load(1); err != nil {
		fail(err)
	}
	fmt.Println("[重启后校验] 已重启且版本为 v1，旧程序正常启动，闸门放行")
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "rollback-demo 失败:", err)
	os.Exit(1)
}
