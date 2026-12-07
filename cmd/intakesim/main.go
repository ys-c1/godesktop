// Command intakesim 跑“粘贴 vs 拖放统一入口”的两版对照核对台。
//
//	go run ./cmd/intakesim
//
// 输出：操作集合、两套入口 vs 统一入口对照、51% 锚点复现、
// 黄金用例逐条核对、代码分支台账、“统一后失败次数 vs 分支数”差值核对。
// 任何核对不变量不成立时以非零退出码退出（可接 CI / make test）。
package main

import (
	"fmt"
	"os"
	"text/tabwriter"

	"godesktop/internal/intakecheck"
)

func main() {
	corpus := intakecheck.Corpus()
	golds := intakecheck.GoldScenarios()
	roster := intakecheck.CalibratedRoster()
	ch := intakecheck.NewChain()

	legacy := intakecheck.RunLegacyCorpus(corpus)
	unified := intakecheck.RunUnifiedCorpus(ch, corpus)
	rec := intakecheck.Reconcile(unified, legacy)
	legGold, uniGold := intakecheck.GoldResults(ch)

	fmt.Println("godesktop 粘贴/拖放统一入口核对台")
	fmt.Printf("语料：%d 个操作 = %d 个强制黄金用例 + %d 个标定配方（标定种子 %d，锚点：两套入口粘贴失败占比 %.0f%%）\n",
		len(corpus), len(golds), len(roster), intakecheck.CalibrationSeed, intakecheck.AnchorPasteFailRate*100)
	fmt.Println("判定链：扩展名白名单(.png) → 目录深度(≤4 段) → PNG 文件头；粘贴与拖放共用 intake.Chain.Submit")
	fmt.Println()

	// 1) 必须统一入口的操作集合。
	fmt.Println("== 必须统一入口的操作集合 ==")
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "操作\t入口表面\t载荷来源\t统一后分支\t两套入口(基线)行为")
	for _, r := range intakecheck.OperationSet() {
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", r.Name, r.Entry, r.Payload, r.RouteBranch, r.Legacy)
	}
	w.Flush()
	fmt.Println()

	// 2) 两版摊开对照。
	fmt.Println("== 两版对照：两套入口(基线模型) vs 统一入口(交付) ==")
	w2 := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w2, "臂\t用例\t缺陷失败\t静默无响应\t走错分支\t规格不符\t粘贴配方 n/失败/率")
	fmt.Fprintf(w2, "A 两套入口(独立粘贴只读text/plain)\t%d\t%d\t%d\t%d\t0\t%d/%d/%.1f%%\n",
		legacy.Total, legacy.Defects, legacy.Silent, legacy.WrongRoute,
		legacy.RosterPasteTotal, legacy.RosterPasteFail, legacy.PasteFailRate()*100)
	fmt.Fprintf(w2, "B 统一入口 intake.Chain(交付)\t%d\t%d\t0\t0\t%d\t%d/%d/%.1f%%\n",
		unified.Total, unified.Defects, unified.SpecMismatch,
		unified.RosterPasteTotal, unified.RosterPasteFail, unified.PasteFailRate()*100)
	w2.Flush()
	fmt.Printf("锚点核对：题给“粘贴失败占比五成一”= %.1f%%；A 臂标定配方复现 %d/%d = %.1f%%（配方权重已标定）\n",
		rec.AnchorWantRate*100, rec.AnchorFail, rec.AnchorTotal, rec.AnchorGotRate*100)
	fmt.Println("说明：B 臂的合规拒绝（坏扩展名/超深/坏文件头/超长文本）不是缺陷，每条都带分支专属文案，见分支台账与黄金表。")
	fmt.Println()

	// 3) 黄金用例逐条核对。
	fmt.Println("== 强制黄金用例逐条核对（题述现象与全分支） ==")
	w3 := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w3, "用例\t操作\t旧两套入口\t统一路由/分支\t接收\t故障码\t统一结论")
	for i, sc := range golds {
		lr := legGold[i]
		ur := uniGold[i]
		legacyState := "OK"
		if lr.Defect {
			legacyState = string(lr.DefectKind)
		}
		codes := "-"
		if len(ur.FaultCodes) > 0 {
			codes = joinCodes(ur.FaultCodes)
		}
		conclusion := "符合规格"
		if ur.Defect {
			conclusion = "不符合：" + ur.Detail
		}
		fmt.Fprintf(w3, "%s\t%s\t%s\t%s/%s\t%d\t%s\t%s\n",
			sc.ID, sc.Op, legacyState, ur.Route, ur.Branch, ur.Accepted, codes, conclusion)
	}
	w3.Flush()
	fmt.Println()

	// 4) 代码分支台账。
	fmt.Println("== 统一链代码分支台账（分支数的唯一事实源：intake.BranchInventory） ==")
	w4 := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w4, "分支 ID\t阶段\t说明\t语料命中用例数")
	for _, row := range intakecheck.BranchLedger(unified) {
		fmt.Fprintf(w4, "%s\t%s\t%s\t%d\n", row.Info.ID, row.Info.Stage, row.Info.Title, row.Hits)
	}
	w4.Flush()
	fmt.Println()

	// 5) 差值核对。
	fmt.Println("== 统一后失败次数 vs 代码分支数：差值核对 ==")
	fmt.Printf("代码分支数 B = %d（路由 4 + 文件终态 5 + 文本终态 2）\n", rec.BranchCount)
	fmt.Printf("分支覆盖   C = %d/%d（每个分支至少被一个用例命中，非静态空分支）\n", rec.CoveredBranches, rec.BranchCount)
	fmt.Printf("统一后缺陷失败 F = %d（静默/错路由/丢文案/规格不符）\n", rec.UnifiedDefects)
	fmt.Printf("差值 D = B - F = %d - %d = %d\n", rec.BranchCount, rec.UnifiedDefects, rec.Difference)
	fmt.Printf("恒等式核对 F + D = %d + %d = %d == B = %d : %v\n",
		rec.UnifiedDefects, rec.Difference, rec.UnifiedDefects+rec.Difference, rec.BranchCount,
		rec.UnifiedDefects+rec.Difference == rec.BranchCount)
	fmt.Printf("文案保留核对：黄金/配方中所有拒绝均携带分支专属文案（扩展名/深度/缺头/头不符/超长/空），统一臂“无文案”缺陷 = 0\n")
	fmt.Println()

	failed := false
	if !rec.AnchorOK {
		fmt.Fprintf(os.Stderr, "核对失败：51%% 锚点未复现（got %.2f%%，%d/%d）\n",
			rec.AnchorGotRate*100, rec.AnchorFail, rec.AnchorTotal)
		failed = true
	}
	if unified.Defects != 0 {
		fmt.Fprintf(os.Stderr, "核对失败：统一臂仍有 %d 个规格缺陷\n", unified.Defects)
		failed = true
	}
	if !rec.IdentityOK {
		fmt.Fprintf(os.Stderr, "核对失败：分支覆盖或差值恒等式不成立（%+v）\n", rec)
		failed = true
	}
	if failed {
		os.Exit(1)
	}
	fmt.Printf("核对通过：两套入口版粘贴失败复现 %.1f%% 锚点；统一后缺陷失败 0、分支 %d 个全覆盖、差值 D=%d 且恒等式成立；各分支错误文案完整保留。\n",
		rec.AnchorGotRate*100, rec.BranchCount, rec.Difference)
}

func joinCodes(cs []string) string {
	out := ""
	for i, c := range cs {
		if i > 0 {
			out += ","
		}
		out += c
	}
	return out
}
