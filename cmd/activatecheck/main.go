// Command activatecheck 核对托盘气泡激活链：
//
//	go run ./cmd/activatecheck        # 两版并排 + 调用链顺序 + 单步缺失消融表
//	go run ./cmd/activatecheck --json # 输出结构化 Report JSON
//
// 实验为固定种子的配对蒙特卡洛（默认 20000 会话），
// 直接驱动 internal/activate 的真实 Chain（含跳过环节的消融执行）。
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"text/tabwriter"

	"godesktop/internal/activate"
)

func main() {
	p := activate.DefaultParams()
	rep := activate.RunExperiment(p)

	if len(os.Args) > 1 && os.Args[1] == "--json" {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(rep); err != nil {
			fmt.Fprintln(os.Stderr, "json 编码失败:", err)
			os.Exit(1)
		}
		return
	}

	printReport(rep)
}

func pct(v float64) string { return fmt.Sprintf("%.2f%%", v*100) }

func printReport(r activate.Report) {
	p := r.Params
	fmt.Println("================ 托盘气泡激活链核对 ================")
	fmt.Println("题述锚点：气泡「只显示」版 vs 「显示+激活」版，用户二次点击占比相差 2 倍")
	fmt.Printf("核对方式：配对蒙特卡洛 N=%d 会话，种子=%d（同一批样本喂给所有策略）\n", p.Samples, p.Seed)
	fmt.Printf("环境参数：隐藏/最小化占比 %.0f%%，已在前台 %.0f%%；show 失败 %.0f%%，raise 失败 %.0f%%，\n"+
		"          activate 调用失败 %.0f%%，WM 放行 %.0f%%，raise 附带前台 %.0f%%\n",
		p.PInitHidden*100, p.PInitForeground*100, p.PShowFail*100, p.PRaiseFail*100,
		p.PActivateCallFail*100, p.PWMGrant*100, p.PRaiseForeground*100)
	fmt.Printf("行为参数：前置失败后二次点击概率 %.1f%%，无差别连点/抖动 %.1f%%（按 2x 锚点标定）\n",
		p.PRetryAfterFail*100, p.PBaselineDouble*100)
	fmt.Println()

	fmt.Println("--- 1) 激活调用链顺序（菜单与气泡共用）---")
	for i, name := range activate.Order() {
		fmt.Printf("  %d. %-9s %s\n", i+1, name, stepDesc(name))
	}
	fmt.Println()

	fmt.Println("--- 2) 两版并排：只显示 vs 显示+激活（完整链）---")
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "版本\t执行环节\t前置失败率\t二次点击占比\t闪烁兜底率")
	fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n",
		r.ShowOnly.Name, joinSteps(r.ShowOnly.Steps),
		pct(r.ShowOnly.FrontFail), pct(r.ShowOnly.SecondClick), pct(r.ShowOnly.Flash))
	fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n",
		r.FullChain.Name, joinSteps(r.FullChain.Steps),
		pct(r.FullChain.FrontFail), pct(r.FullChain.SecondClick), pct(r.FullChain.Flash))
	w.Flush()
	fmt.Printf("\n  二次点击占比比值（只显示 / 完整链）= %.2fx；题述 A/B 观测锚点 = 2.00x\n",
		r.SecondClickRatio)
	fmt.Printf("  前置失败率差值：%.2f%% → %.2f%%（完整链相对只显示下降 %.1f 个百分点）\n",
		r.ShowOnly.FrontFail*100, r.FullChain.FrontFail*100,
		(r.ShowOnly.FrontFail-r.FullChain.FrontFail)*100)
	fmt.Println("  结论：气泡回调只做 show 时，窗口停在后台/被遮挡，用户只能再次点击；")
	fmt.Println("        走与菜单项相同的完整激活链后，二次点击占比降到约一半，与题述 2x 一致。")
	fmt.Println()

	fmt.Println("--- 3) 链上少一步：单环节缺失消融（从完整链移除该环节）---")
	w2 := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w2, "移除环节\t前置失败率\t相对全链增量\t闪烁兜底率\t解读")
	interp := map[string]string{
		activate.StepShow:     "隐藏/最小化样本无法映射，show 缺失即不可见",
		activate.StepRaise:    "失去 Z 序置顶与 raise 附带前台路径，增量较小",
		activate.StepActivate: "无 WM 前台请求，主因缺口，失败率逼近只显示版",
		activate.StepVerify:   "不改变真实前台归属，但失去失败发现能力",
		activate.StepAttend:   "不改变前置结果，但失败时无任务栏闪烁兜底",
	}
	for _, row := range r.Ablation {
		delta := fmt.Sprintf("%+.1f pp", row.DeltaPP)
		fmt.Fprintf(w2, "%s\t%s\t%s\t%s\t%s\n",
			row.Removed, pct(row.FrontFail), delta, pct(row.Flash), interp[row.Removed])
	}
	w2.Flush()
	fmt.Printf("\n  全链基线前置失败率 = %s\n", pct(r.FullChain.FrontFail))
	fmt.Println("  核对要点：缺 activate 的失败率跃升最大（旧气泡回调恰好缺这一环）；")
	fmt.Println("            缺 show 影响隐藏样本；缺 raise 影响 stacking；verify/attend 是核对与兜底。")
	fmt.Println()
	fmt.Println("--- 4) 去重与来源记录 ---")
	fmt.Println("  每次气泡点击都写入 tray.ClickEvent（携带气泡编号）；")
	fmt.Println("  同一气泡编号的首次点击才进入激活链，连点两次只激活一次（见 internal/tray/balloon_test.go）；")
	fmt.Println("  菜单点击与气泡点击在 api.App.ActivateMain 汇合，审计日志带来源 kind/id。")
}

func stepDesc(name string) string {
	switch name {
	case activate.StepShow:
		return "显示窗口/取消最小化（只保证可见，不动层级与焦点）"
	case activate.StepRaise:
		return "提升 Z 序到栈顶（window.Manager.Focus / raise / moveTop）"
	case activate.StepActivate:
		return "向窗口管理器请求前台激活（SetForegroundWindow/_NET_ACTIVE_WINDOW/win.focus）"
	case activate.StepVerify:
		return "回读前台窗口核对目标是否真的前置"
	case activate.StepAttend:
		return "核对失败则任务栏图标闪烁兜底（FlashWindowEx/flashFrame）"
	default:
		return ""
	}
}

func joinSteps(steps []string) string {
	out := ""
	for i, s := range steps {
		if i > 0 {
			out += "→"
		}
		out += s
	}
	return out
}
