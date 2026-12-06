package main

import (
	"fmt"
	"os"
	"path/filepath"

	"godesktop/internal/autostart"
	"godesktop/internal/tray"
)

// runAutostartDemo 在临时目录里走一遍完整生命周期：
// 开启 → 模拟重启 → 系统设置禁用（一成五主场景）→ 对账回执与去重
// → 托盘/设置同源状态 → 托盘点击修复 → 打扰率模型算例。
// 不触碰真实 ~/.config。
func runAutostartDemo() {
	root, err := os.MkdirTemp("", "godesktop-autostart-*")
	if err != nil {
		panic(err)
	}
	defer os.RemoveAll(root)

	cfgRoot := filepath.Join(root, "config")
	intentPath := filepath.Join(root, "state", "intent.json")
	deskPath := filepath.Join(cfgRoot, "autostart", "godesktop.desktop")

	newMgr := func() *autostart.Manager {
		return autostart.New(autostart.Config{
			AppName:  "godesktop",
			Backend:  autostart.NewXDG("godesktop", cfgRoot),
			Store:    autostart.NewFileStore(intentPath),
			Notifier: autostart.NewSliceNotifier(),
		})
	}
	printTray := func(m *autostart.Manager) {
		menu := tray.New(autostart.TrayItems(m.Snapshot().Status))
		for _, it := range menu.Render() {
			fmt.Printf("   托盘菜单 %-16s checked=%-5v enabled=%-5v label=%s\n",
				it.ID, it.Checked, it.Enabled, it.Label)
		}
	}

	fmt.Println("== 1) 用户在设置/托盘打开自启 ==")
	m := newMgr()
	r := m.SetWanted(true)
	fmt.Printf("   归类=%s 通知=%v 系统生效=%v\n", r.Status.Scenario, r.Decision.Notify, r.Status.EffectiveOn())
	printTray(m)

	fmt.Println("== 2) 模拟重启：新进程读取同一意图文件与同一系统项 ==")
	m2 := newMgr()
	notes := m2.Observe()
	fmt.Printf("   恢复意图 wanted=%v，重启对账通知数=%d，归类=%s\n",
		m2.Snapshot().Wanted, len(notes), m2.Snapshot().Scenario)

	fmt.Println("== 3) 系统设置把同一启动项禁用（题面：禁用占一成五）==")
	f, err := os.OpenFile(deskPath, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		panic(err)
	}
	if _, err := f.WriteString("Hidden=true\nX-GNOME-Autostart-enabled=false\n"); err != nil {
		panic(err)
	}
	f.Close()
	notes = m2.Observe()
	fmt.Printf("   对账产生通知数=%d\n", len(notes))
	for _, n := range notes {
		fmt.Printf("   [%s] %s\n     %s\n     动作=%s 指纹=%s\n", n.Scenario, n.Title, n.Body, n.Action, n.Fingerprint)
	}

	fmt.Println("== 4) 同一 episode 再次对账：去重，不重复打扰 ==")
	again := m2.Observe()
	fmt.Printf("   再次对账通知数=%d，累计通知=%d\n", len(again), m2.NotificationCount())
	printTray(m2)

	fmt.Println("== 5) 托盘勾选位与设置快照同源；点击未勾选开关即重试修复 ==")
	snap := m2.Snapshot()
	items := autostart.TrayItems(snap.Status)
	fmt.Printf("   设置快照 effectiveOn=%v；托盘勾选 Checked=%v；两者一致=%v\n",
		snap.EffectiveOn(), items[0].Checked, snap.EffectiveOn() == items[0].Checked)
	tr := m2.Toggle()
	fmt.Printf("   托盘点击后归类=%s 通知=%v 系统生效=%v\n",
		tr.Status.Scenario, tr.Decision.Notify, tr.Status.EffectiveOn())
	printTray(m2)

	fmt.Println("== 6) 打扰率模型：边界策略 vs 集合外也提示（每千名意图开启用户/30 天）==")
	pc := autostart.ModelPromptCounts(autostart.DefaultDisturbanceParams())
	fmt.Printf("   边界策略提示 %.1f 条（全部为首次必须提示 episode，精度 100%%）\n", pc.BoundaryTotal)
	fmt.Printf("   全提示策略提示 %.1f 条，其中集合外增量 %.1f 条，倍数 %.1fx，提示精度 %.1f%%\n",
		pc.OverTotal, pc.OutsideExtra, pc.Ratio, pc.OverPrecision*100)
	fmt.Printf("   静默跳过策略下，15%% 系统禁用用户的错误感知率 = %.0f%% 且无回执通道\n",
		autostart.FalseBeliefRateUnderSilent(0.15)*100)
}
