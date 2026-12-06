// Command godesktop 是桌面骨架的命令行演示与语言刷新取证入口。
//
//	godesktop demo        原骨架能力演示 + 语言切换刷新全过程
//	godesktop langcensus  打印“缓存 vs 刷新”对照、60% 普查与遗漏矩阵，
//	                      并对关键结论做断言，不符则退出码 1。
package main

import (
	"fmt"
	"os"
	"sort"

	"godesktop/api"
	"godesktop/internal/i18n"
	"godesktop/internal/menu"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: godesktop [demo|langcensus]")
		os.Exit(2)
	}
	switch os.Args[1] {
	case "langcensus":
		runLangCensus()
	default:
		runDemo()
	}
}

// runDemo 保留原骨架演示，并追加语言切换刷新的端到端走查。
func runDemo() {
	app := api.NewShowcaseApp(api.DefaultOptions())

	fmt.Println("top:", app.Windows.Top())
	snap := app.Windows.Snapshot()
	for _, w := range snap {
		fmt.Printf("  %s z=%d bounds=%v title=%q\n", w.ID, w.Z, w.Bounds, w.Title)
	}

	_ = app.IPC.Register("ping", func(p string) (string, error) { return "pong:" + p, nil })
	out, err := app.IPC.Call("ping", "hi")
	fmt.Println("ipc:", out, err)

	fmt.Println("tray enabled:", app.Tray.Enabled(), "check:", app.Tray.SetChecked("tray-show", true))

	plan := api.Plan{Version: "1.2.0", Percent: 10}
	fmt.Println("offer:", plan.ShouldOffer("user-1"), "decide:", api.DecideUpdate(1, 5, &plan), "percent:", plan.Percent)

	fmt.Println("\n== 语言切换：故障复现对照（同一目录，两种接线） ==")
	printContrast()

	fmt.Println("\n== 修复版：进程内切换 zh-CN -> en-US ==")
	fmt.Println("切换前语言:", app.Lang.Lang(), "| 文件菜单:", app.Menus.Find("menu.file").Label)
	rep, err := app.SwitchLanguage(api.LangEN)
	if err != nil {
		fmt.Fprintln(os.Stderr, "切换失败:", err)
		os.Exit(1)
	}
	fmt.Printf("报告: %s -> %s；本次增量拉取分包: %v\n", rep.From, rep.To, rep.PackFetches)
	for _, pr := range rep.Points {
		fmt.Printf("  刷新点 %-14s %-34s 影响 %2d 条\n", pr.ID, pr.Category, pr.Affected)
	}
	fmt.Println("切换后抽查:")
	fmt.Printf("  顶层菜单   menu.file                 = %q\n", app.Menus.Find("menu.file").Label)
	fmt.Printf("  二级菜单   file.recent.projects      = %q\n", app.Menus.Find("file.recent.projects").Label)
	fmt.Printf("  托盘项     tray.show                 = %q\n", trayLabel(app, "tray-show"))
	if w, err := app.Windows.Get("main"); err == nil {
		fmt.Printf("  窗口标题   main（重新取词）           = %q\n", w.Title)
	}
	fmt.Printf("  窗口菜单   ctx.main.copyid           = %q\n", app.WindowMenu("main").Find("ctx.main.copyid").Label)
	cr := menu.Census(app.Menus, app.Lang.T)
	fmt.Printf("主菜单树普查: 旧文案 %d/%d\n", cr.Stale, cr.Total)

	ids := app.RebuildAffected()
	fmt.Printf("按窗口重建路径: 受影响窗口=%v；main 重建次数=%d，无 key 的 splash=%d\n",
		ids, app.RebuildCount("main"), app.RebuildCount("splash"))
}

// runLangCensus 输出可复现的取证报告并断言关键数字。
func runLangCensus() {
	failed := 0
	check := func(cond bool, format string, args ...any) {
		if cond {
			fmt.Printf("  PASS  "+format+"\n", args...)
		} else {
			failed++
			fmt.Printf("  FAIL  "+format+"\n", args...)
		}
	}

	fmt.Println("== 1. 资源包按语言分包（embed packs/<lang>.json） ==")
	loc, err := i18n.NewManager(i18n.EmbeddedFetcher{}, i18n.LangZH)
	if err != nil {
		panic(err)
	}
	zhPack, _ := loc.Store().Pack(i18n.LangZH)
	enPack, err := loc.Store().Load(i18n.LangEN)
	if err != nil {
		panic(err)
	}
	fmt.Printf("  zh-CN: %d keys, %d bytes（启动加载）\n", len(zhPack.Entries), zhPack.Bytes)
	fmt.Printf("  en-US: %d keys, %d bytes（切语言时只拉这一包）\n", len(enPack.Entries), enPack.Bytes)
	check(len(zhPack.Entries) == len(enPack.Entries) && len(zhPack.Entries) == 52, "两包 key 齐套且各 52 条")
	log := loc.Store().FetchLog()
	check(len(log) == 2 && log[0] == i18n.LangZH && log[1] == i18n.LangEN, "拉取序列仅 [zh-CN, en-US]，切换增量只有 en-US：%v", log)

	fmt.Println("\n== 2. 刷新版 vs 缓存版对照（40 节点标准菜单树） ==")
	printContrast()

	fmt.Println("\n== 3. 树内遗漏证明：少触发一个二级子树刷新点 ==")
	for _, sub := range menu.CatalogSubtrees() {
		l, _ := i18n.NewManager(i18n.EmbeddedFetcher{}, i18n.LangZH)
		tree := menu.Catalog()
		tree.Refresh(l.T)
		_ = l.Switch(i18n.LangEN)
		tree.RefreshExceptSubtree(sub, l.T)
		rep := menu.Census(tree, l.T)
		want := tree.SubtreeIDs(sub)
		fmt.Printf("  跳过 %-16s 陈旧 %2d 条，集合=%v\n", sub, rep.Stale, rep.StaleIDs())
		check(rep.Stale == len(want) && rep.Stale == 7, "子树 %s 整棵 %d 节点停旧", sub, len(want))
	}

	fmt.Println("\n== 4. 进程级刷新点遗漏矩阵（四类菜单/标题面） ==")
	expected := map[string]int{
		api.PointMenuBar:     40,
		api.PointWindowTitle: 3,
		api.PointWindowMenu:  5,
		api.PointTray:        4,
	}
	for _, omitted := range api.CanonicalPointIDs() {
		a := api.NewShowcaseApp(api.DefaultOptions())
		pts := a.Switcher.Points()
		idx := -1
		for i, p := range pts {
			if p.ID == omitted {
				idx = i
			}
		}
		sub := append(append([]api.RefreshPoint(nil), pts[:idx]...), pts[idx+1:]...)
		sw := api.NewLangSwitcher(a.Lang, sub...)
		if _, err := sw.Switch(api.LangEN); err != nil {
			panic(err)
		}
		counts := surfaceStale(a)
		fmt.Printf("  漏掉 %-14s 停旧计数=%v\n", omitted, counts)
		check(counts[omitted] == expected[omitted], "漏 %s → 恰好 %d 条对应类别停旧（实测 %d）", omitted, expected[omitted], counts[omitted])
		for id, n := range counts {
			if id == omitted {
				continue
			}
			check(n == 0, "漏 %s 不波及 %s（实测 %d 条旧）", omitted, id, n)
		}
	}

	fmt.Println("\n== 5. 完整集合切换 ==")
	a := api.NewShowcaseApp(api.DefaultOptions())
	rep, err := a.SwitchLanguage(api.LangEN)
	if err != nil {
		panic(err)
	}
	counts := surfaceStale(a)
	allZero := true
	for id, n := range counts {
		if n != 0 {
			allZero = false
			fmt.Printf("  残留旧文案 %s: %d\n", id, n)
		}
	}
	check(allZero, "4 个刷新点全部触发后四类面零旧文案；拉取分包=%v", rep.PackFetches)

	if failed > 0 {
		fmt.Printf("\nlangcensus: %d 项断言失败\n", failed)
		os.Exit(1)
	}
	fmt.Println("\nlangcensus: 全部证据断言通过")
}

// printContrast 用独立管理器在同一目录上跑三种接线并打印普查。
func printContrast() {
	loc, _ := i18n.NewManager(i18n.EmbeddedFetcher{}, i18n.LangZH)

	cached := menu.Catalog()
	shallow := menu.Catalog()
	fixed := menu.Catalog()
	cached.Refresh(loc.T) // 启动时按中文把文案固化进 Label
	shallow.Refresh(loc.T)
	fixed.Refresh(loc.T)

	if err := loc.Switch(i18n.LangEN); err != nil {
		panic(err)
	}

	// 缓存版：切语言后什么都不做。
	cr := menu.Census(cached, loc.T)
	fmt.Printf("  [缓存版] 启动固化、切换不刷新 : 旧文案 %2d/%d = %3.0f%%\n", cr.Stale, cr.Total, cr.StaleRatio()*100)

	// 旧接线：只做浅层刷新（Level<=1），二级子树刷新点漏接。
	shallow.RefreshUpToLevel(loc.T, 1)
	sr := menu.Census(shallow, loc.T)
	fmt.Printf("  [旧接线] 浅层刷新到一级       : 旧文案 %2d/%d = %4.1f%%\n", sr.Stale, sr.Total, sr.StaleRatio()*100)
	levels := make([]int, 0, len(sr.Levels))
	for lv := range sr.Levels {
		levels = append(levels, lv)
	}
	sort.Ints(levels)
	for _, lv := range levels {
		st := sr.Levels[lv]
		names := map[int]string{0: "顶层菜单", 1: "一级菜单项", 2: "二级子菜单"}
		fmt.Printf("            Level %d %-8s 旧 %2d/%2d = %3.0f%%\n", lv, names[lv], st.Stale, st.Total, sr.LevelStaleRatio(lv)*100)
	}

	// 修复版：全量递归刷新。
	fixed.Refresh(loc.T)
	fr := menu.Census(fixed, loc.T)
	fmt.Printf("  [刷新版] 全量递归刷新点       : 旧文案 %2d/%d = %3.0f%%\n", fr.Stale, fr.Total, fr.StaleRatio()*100)
}

func trayLabel(a *api.App, id string) string {
	for _, it := range a.Tray.Items() {
		if it.ID == id {
			return it.Label
		}
	}
	return ""
}

// surfaceStale 统计四类面相对当前语言期望值的旧文案条数（langcensus 矩阵用）。
func surfaceStale(a *api.App) map[string]int {
	c := map[string]int{}
	c[api.PointMenuBar] = menu.Census(a.Menus, a.Lang.T).Stale
	trayStale := 0
	for _, it := range a.Tray.Items() {
		if it.Key != "" && it.Label != a.Lang.T(it.Key) {
			trayStale++
		}
	}
	c[api.PointTray] = trayStale
	titleStale := 0
	for _, w := range a.Windows.Snapshot() {
		if w.TitleKey != "" && w.Title != a.Lang.T(w.TitleKey) {
			titleStale++
		}
	}
	c[api.PointWindowTitle] = titleStale
	c[api.PointWindowMenu] = menu.Census(a.WindowMenu("main"), a.Lang.T).Stale +
		menu.Census(a.WindowMenu("prefs"), a.Lang.T).Stale
	return c
}
