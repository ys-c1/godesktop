// Command winbench 跑全屏恢复的两版对比与状态缺失消融，
// 把逐会话明细写成 CSV、汇总写成 JSON，并在 stdout 打印核对表。
//
//	go run ./cmd/winbench [-outdir artifacts]
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"text/tabwriter"

	"godesktop/internal/window"
)

func main() {
	outDir := flag.String("outdir", "artifacts", "报告与明细输出目录")
	flag.Parse()

	rep := window.RunCanonicalBench()

	if err := os.MkdirAll(*outDir, 0o755); err != nil {
		fatal(err)
	}
	jsonPath := filepath.Join(*outDir, "window-restore-stats.json")
	csvPath := filepath.Join(*outDir, "window-restore-cases.csv")

	jf, err := os.Create(jsonPath)
	if err != nil {
		fatal(err)
	}
	if err := rep.WriteJSON(jf); err != nil {
		jf.Close()
		fatal(err)
	}
	if err := jf.Close(); err != nil {
		fatal(err)
	}

	cf, err := os.Create(csvPath)
	if err != nil {
		fatal(err)
	}
	if err := rep.WriteCSV(cf); err != nil {
		cf.Close()
		fatal(err)
	}
	if err := cf.Close(); err != nil {
		fatal(err)
	}

	printTable(rep)
	fmt.Printf("\nJSON: %s\nCSV : %s\n", jsonPath, csvPath)

	// 硬性核对：规范语料必须复现题述 28%，修复版必须零归属错误；
	// 压力用例必须全部通过。
	failed := false
	byVariant := map[string]window.VariantStats{}
	for _, st := range rep.Variants {
		byVariant[st.Variant] = st
	}
	if v, ok := byVariant[window.VariantRectOnly]; !ok || v.OwnershipErrorRate != 0.28 || v.OwnershipErrors != 28 {
		fmt.Fprintf(os.Stderr, "核对失败：旧版无编号位置错误率应为 28/100=0.28，实为 %+v\n", v)
		failed = true
	}
	if v, ok := byVariant[window.VariantFullState]; !ok || v.OwnershipErrors != 0 || v.TaskbarOcclusions != 0 {
		fmt.Fprintf(os.Stderr, "核对失败：完整状态版应零归属错误且零任务栏遮挡，实为 %+v\n", v)
		failed = true
	}
	if rep.StressPassed != rep.StressTotal {
		fmt.Fprintf(os.Stderr, "核对失败：压力用例 %d/%d 通过\n", rep.StressPassed, rep.StressTotal)
		failed = true
		for _, r := range rep.Stress {
			if !r.Pass {
				fmt.Fprintf(os.Stderr, "  FAIL %s: %s\n", r.Kind, r.Desc)
			}
		}
	}
	if failed {
		os.Exit(1)
	}
	fmt.Println("\n核对通过：无编号版位置错误 28/100（28.0%）；完整状态版 0/100；压力用例全部通过。")
}

func printTable(rep *window.BenchReport) {
	fmt.Printf("# %s\n", rep.Title)
	fmt.Printf("语料：%s（跨屏切换 %d 例）\n\n", rep.Schedule, rep.CrossSwitchCases)

	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "变体\t例数\t归属错误\t归属错误率\t矩形偏差\t矩形偏差率\t工作区修正\t任务栏遮挡\t遮挡率\t遮挡面积合计/最大")
	for _, st := range rep.SortedVariantStats() {
		fmt.Fprintf(w, "%s\t%d\t%d\t%.1f%%\t%d\t%.1f%%\t%d\t%d\t%.1f%%\t%d/%d\n",
			st.Variant, st.Cases,
			st.OwnershipErrors, st.OwnershipErrorRate*100,
			st.RectMismatches, st.RectMismatchRate*100,
			st.WorkAdjustments,
			st.TaskbarOcclusions, st.TaskbarOcclusionRate*100,
			st.TaskbarOverlapAreaTotal, st.TaskbarOverlapAreaMax)
	}
	w.Flush()

	fmt.Println("\n归属错误转移（home -> 实际依据屏）：")
	for _, st := range rep.Variants {
		if len(st.OwnershipTransitions) == 0 {
			continue
		}
		fmt.Printf("  %s:\n", st.Variant)
		keys := make([]string, 0, len(st.OwnershipTransitions))
		for k := range st.OwnershipTransitions {
			keys = append(keys, k)
		}
		// 简单稳定排序
		for i := 0; i < len(keys); i++ {
			for j := i + 1; j < len(keys); j++ {
				if keys[j] < keys[i] {
					keys[i], keys[j] = keys[j], keys[i]
				}
			}
		}
		for _, k := range keys {
			fmt.Printf("    %s : %d\n", k, st.OwnershipTransitions[k])
		}
	}

	fmt.Printf("\n压力/边界用例 %d/%d 通过：\n", rep.StressPassed, rep.StressTotal)
	for _, r := range rep.Stress {
		mark := "PASS"
		if !r.Pass {
			mark = "FAIL"
		}
		fmt.Printf("  [%s] %-28s %s\n", mark, r.Kind, r.Desc)
		fmt.Printf("         期望：%s\n", r.Expected)
	}
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "winbench:", err)
	os.Exit(2)
}
