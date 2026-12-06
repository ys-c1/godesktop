// Command wakesim 是“合盖唤醒时间跳变”对照实验台：
// 用固定种子的确定性虚拟时钟，摊开补齐与不补齐两种做法，
// 输出各类定时器的漂移占比与任务错峰占比，并把机器可读结果写到 JSON。
//
//	go run ./cmd/wakesim --out artifacts/wake-drift-results.json
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"text/tabwriter"

	"godesktop/internal/wake"
)

func main() {
	seed := flag.Int64("seed", wake.DefaultConfig().Seed, "确定性随机种子")
	out := flag.String("out", "artifacts/wake-drift-results.json", "结果 JSON 输出路径")
	sleep := flag.Float64("sleep", wake.DefaultConfig().SleepSec, "休眠时长（秒）")
	closeSec := flag.Float64("close", wake.DefaultConfig().CloseSec, "合盖前已运行秒数")
	epsMS := flag.Int64("collision-ms", wake.DefaultConfig().CollisionMS, "错峰碰撞窗（毫秒）")
	drain := flag.Float64("drain", wake.DefaultConfig().DrainSec, "错峰拉平窗口（秒）")
	flag.Parse()

	cfg := wake.DefaultConfig()
	cfg.Seed = *seed
	cfg.SleepSec = *sleep
	cfg.CloseSec = *closeSec
	cfg.CollisionMS = *epsMS
	cfg.DrainSec = *drain

	rep := wake.Run(cfg)

	if err := writeJSON(*out, rep); err != nil {
		fmt.Fprintf(os.Stderr, "写结果失败: %v\n", err)
		os.Exit(1)
	}
	printReport(rep)
	fmt.Printf("\n机器可读结果已写入 %s\n", *out)
}

func writeJSON(path string, rep *wake.Report) error {
	if dir := filepath.Dir(path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	b, err := json.MarshalIndent(rep, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(b, '\n'), 0o644)
}

func printReport(r *wake.Report) {
	fmt.Println("=== 必须监听的唤醒事件集合 ===")
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "事件\t层级\t说明")
	for _, e := range r.EventSet {
		fmt.Fprintf(w, "%s\t%s\t%s\n", e.Kind, e.Tier, e.Title)
	}
	w.Flush()

	fmt.Printf("\n=== 恰好一次广播（%d 个原始信号 -> %d 个唤醒片段 -> %d 个 Jump）===\n",
		r.ExactlyOnce.RawSignals, r.ExactlyOnce.Episodes, r.ExactlyOnce.JumpsConstructed)
	fmt.Printf("片段事件集合: %v\n", r.ExactlyOnce.EpisodeSources)
	fmt.Printf("登记模块 %d，各模块收到次数 %v，总投递 %d，重复 Jump 压制 %d，探测器发射 %d\n",
		r.ExactlyOnce.ModulesRegistered, r.ExactlyOnce.CallsPerModule,
		r.ExactlyOnce.TotalDeliveries, r.ExactlyOnce.DuplicateSuppressed, r.ExactlyOnce.DetectorEmitted)

	fmt.Printf("\n=== 登记表注销生命周期 ===\n")
	fmt.Printf("登记 %d 模块、卸载 %d；正确注销后表长=%d；卸载模块残留回调=%d；只增不减对照的残留误触发=%d；重复注销幂等=%v\n",
		r.Registry.RegisteredModules, r.Registry.UnloadedModules, r.Registry.BusLenAfterUnload,
		r.Registry.StaleCallsProper, r.Registry.GrowOnlyStaleCalls, r.Registry.RepeatedUnregisterOK)

	fmt.Printf("\n=== 监听缺失时各类定时器漂移（休眠 %.0fs，合盖时刻 %.0fs）===\n", r.Params.SleepSec, r.Params.CloseSec)
	w = tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "类别\t模块\t尺度\t漏槽\t名义首触发(ms)\t旧逻辑实际(ms)\t漂移(ms)\t漂移/尺度\t持续平移\t补齐后稳态漂移(ms)")
	for _, d := range r.Drift {
		fmt.Fprintf(w, "%s\t%s\t%s\t%d\t%d\t%d\t%d\t%.1f%%\t%v\t%d\n",
			d.Class, d.Module, d.ScaleLabel, d.MissedSlots, d.NominalFirstMS,
			d.LegacyFirstActualMS, d.LegacyDriftMS, d.DriftOverScalePct,
			d.PersistentShift, d.FixedSteadyDriftMS)
	}
	w.Flush()

	fmt.Printf("\n=== 模块登记消融（漏登记 = 一直用旧时间）===\n")
	for _, m := range r.Registration {
		flag := "已登记"
		if !m.Registered {
			flag = "★漏登记"
		}
		fmt.Printf("  %-14s %-9s %s 稳态漂移=%dms usesOldTime=%v\n",
			m.Module, m.Class, flag, m.SteadyDriftMS, m.UsesOldTime)
	}

	fmt.Printf("\n=== 补齐 vs 不补齐：任务错峰占比（N=%d，碰撞窗 %dms）===\n", r.Stagger.N, r.Stagger.CollisionMS)
	w = tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "做法\t错峰任务数\t错峰占比\t最大同簇")
	for _, a := range r.Stagger.Arms {
		fmt.Fprintf(w, "%s\t%d\t%.2f%%\t%d\n", a.Policy, a.StaggerTasks, a.StaggerShare*100, a.MaxConcurrency)
	}
	w.Flush()
	fmt.Printf("头条对比 %s：%.2fx\n", r.Stagger.HeadlinePair, r.Stagger.HeadlineRatio)
	fmt.Println("换种子稳健性（legacy vs staggered-catchup）：")
	for _, s := range r.Stagger.SeedSweep {
		fmt.Printf("  seed=%-6d legacy=%.2f staggered=%.2f ratio=%.2fx\n",
			s.Seed, s.LegacyShare, s.StaggeredShare, s.Ratio)
	}

	fmt.Printf("\n=== 休眠时长扫描（interval P=10s）===\n")
	for _, p := range r.SleepSweep {
		fmt.Printf("  S=%2.0fs -> 漂移=%dms (%.0f%% 周期) 检测 Jump=%v\n",
			p.SleepSec, p.LegacyDriftMS, p.DriftOverPeriodPct, p.Detected)
	}
}
