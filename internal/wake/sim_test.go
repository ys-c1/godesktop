package wake

import (
	"reflect"
	"testing"
)

// TestRunReportLockedNumbers 把本次实验的关键数字全部锁成回归断言：
// 任何对事件集合、广播语义、漂移模型或错峰口径的改动，都会让测试失败，
// 从而保证 artifacts/wake-drift-results.json 与报告中的数字不是一次性手工值。
func TestRunReportLockedNumbers(t *testing.T) {
	r := Run(DefaultConfig())

	if len(r.EventSet) != 6 {
		t.Fatalf("事件集合应有 6 项，实为 %d", len(r.EventSet))
	}
	required := 0
	for _, e := range r.EventSet {
		if e.Tier == "required" {
			required++
		}
	}
	if required != 4 {
		t.Fatalf("核心必须监听事件应为 4 个，实为 %d", required)
	}

	eo := r.ExactlyOnce
	if eo.RawSignals != 6 || eo.Episodes != 1 || eo.JumpsConstructed != 1 {
		t.Fatalf("多源汇聚/广播次数不符: signals=%d episodes=%d jumps=%d",
			eo.RawSignals, eo.Episodes, eo.JumpsConstructed)
	}
	if len(eo.EpisodeSources) != 6 {
		t.Fatalf("汇聚片段应含全部 6 类事件，实为 %v", eo.EpisodeSources)
	}
	if len(eo.CallsPerModule) != 5 {
		t.Fatalf("应有 5 个模块的投递计数，实为 %v", eo.CallsPerModule)
	}
	for i, c := range eo.CallsPerModule {
		if c != 1 {
			t.Fatalf("模块 %d 应恰好收到 1 次 Jump，实为 %d", i, c)
		}
	}
	if eo.TotalDeliveries != 5 || eo.DuplicateSuppressed != 1 || eo.DetectorEmitted != 1 {
		t.Fatalf("投递/去重/探测器计数不符: %+v", eo)
	}

	rg := r.Registry
	if rg.RegisteredModules != 3 || rg.UnloadedModules != 1 {
		t.Fatalf("注册表场景规模不符: %+v", rg)
	}
	if rg.BusLenAfterUnload != 2 {
		t.Fatalf("正确注销后表长应回落为 2，实为 %d", rg.BusLenAfterUnload)
	}
	if rg.StaleCallsProper != 0 {
		t.Fatalf("正确注销后卸载模块残留回调应为 0，实为 %d", rg.StaleCallsProper)
	}
	if rg.GrowOnlyStaleCalls != 1 {
		t.Fatalf("只增不减对照应出现 1 次卸载模块误触发，实为 %d", rg.GrowOnlyStaleCalls)
	}
	if !rg.RepeatedUnregisterOK {
		t.Fatal("重复注销应幂等安全")
	}

	if len(r.Drift) != 5 {
		t.Fatalf("应核对 5 类定时器，实为 %d", len(r.Drift))
	}
	for _, d := range r.Drift {
		if d.LegacyDriftMS != 15000 {
			t.Fatalf("%s: 监听缺失漂移应为 15000ms（=休眠缺口），实为 %d", d.Class, d.LegacyDriftMS)
		}
		if d.FixedSteadyDriftMS != 0 {
			t.Fatalf("%s: Jump 驱动重对齐后稳态漂移应为 0，实为 %d", d.Class, d.FixedSteadyDriftMS)
		}
		if d.MissedSlots < 1 {
			t.Fatalf("%s: 场景应至少漏 1 个槽位", d.Class)
		}
	}
	// 漂移/周期占比的差异化核对（同一 15s 缺口，归一化尺度不同）。
	byClass := map[string]DriftRow{}
	for _, d := range r.Drift {
		byClass[d.Class] = d
	}
	if got := byClass["debounce"].DriftOverScalePct; got != 3000 {
		t.Fatalf("防抖(0.5s)漂移占比应为 3000%%，实为 %.1f", got)
	}
	if got := byClass["schedule"].DriftOverScalePct; got != 100 {
		t.Fatalf("墙钟计划(15s)漂移占比应为 100%%，实为 %.1f", got)
	}
	if got := byClass["interval"].DriftOverScalePct; got != 150 {
		t.Fatalf("周期(10s)漂移占比应为 150%%，实为 %.1f", got)
	}

	missing := 0
	for _, m := range r.Registration {
		if !m.Registered {
			missing++
			if m.SteadyDriftMS != 15000 || !m.UsesOldTime {
				t.Fatalf("漏登记模块 %s 应保持 15000ms 旧漂移: %+v", m.Module, m)
			}
		} else if m.SteadyDriftMS != 0 || m.UsesOldTime {
			t.Fatalf("已登记模块 %s 应零漂移: %+v", m.Module, m)
		}
	}
	if missing != 2 {
		t.Fatalf("应有 2 个漏登记模块，实为 %d", missing)
	}

	st := r.Stagger
	if st.N != 40 || len(st.Arms) != 5 {
		t.Fatalf("错峰实验规模不符: n=%d arms=%d", st.N, len(st.Arms))
	}
	arms := map[string]StaggerArm{}
	for _, a := range st.Arms {
		arms[a.Policy] = a
	}
	legacy := arms[string(PolicyLegacy)]
	if legacy.StaggerTasks != 8 || legacy.StaggerShare != 0.2 {
		t.Fatalf("主种子不补齐错峰率应锁定 8/40=20%%，实为 %d/%d=%.2f",
			legacy.StaggerTasks, st.N, legacy.StaggerShare)
	}
	catch := arms[string(PolicyCatchAll)]
	if catch.StaggerTasks != 0 || catch.MaxConcurrency < 30 {
		t.Fatalf("朴素全量补齐应爆发为同簇（0 错峰、大簇），实为 %+v", catch)
	}
	rec := arms[string(PolicyStaggered)]
	if rec.StaggerTasks != 40 || rec.StaggerShare != 1 || rec.MaxConcurrency != 1 {
		t.Fatalf("错峰补齐应 40/40 全部隔离且最大簇 1，实为 %+v", rec)
	}
	if st.HeadlineRatio != 5.0 {
		t.Fatalf("头条错峰占比差应锁定 5.00x，实为 %.3f", st.HeadlineRatio)
	}
	if len(st.SeedSweep) != 5 {
		t.Fatalf("应有 5 个换种子点，实为 %d", len(st.SeedSweep))
	}
	for _, sp := range st.SeedSweep {
		if sp.Ratio < 3 || sp.Ratio > 7 {
			t.Fatalf("种子 %d 的比值 %.2f 超出 3~7 的稳健区间", sp.Seed, sp.Ratio)
		}
	}

	if len(r.SleepSweep) != 6 {
		t.Fatalf("休眠扫描应有 6 个点，实为 %d", len(r.SleepSweep))
	}
	for _, p := range r.SleepSweep {
		if p.LegacyDriftMS != int64(p.SleepSec*1000) {
			t.Fatalf("S=%.0f 漂移应等于休眠时长，实为 %dms", p.SleepSec, p.LegacyDriftMS)
		}
	}
}

// TestRunDeterministic 固定种子下两次运行必须逐字段一致（JSON 可重复）。
func TestRunDeterministic(t *testing.T) {
	a := Run(DefaultConfig())
	b := Run(DefaultConfig())
	if !reflect.DeepEqual(a.Stagger, b.Stagger) {
		t.Fatal("错峰实验在固定种子下不确定")
	}
	if !reflect.DeepEqual(a.Drift, b.Drift) {
		t.Fatal("漂移表在固定参数下不确定")
	}
	if !reflect.DeepEqual(a.ExactlyOnce, b.ExactlyOnce) {
		t.Fatal("恰好一次场景不确定")
	}
}

// TestCustomSleepChangesDrift 换休眠时长时漂移随之线性变化，
// 且低于 MinJump 的休眠不被探测器判为跳变（由 detector 单测覆盖阈值）。
func TestCustomSleepChangesDrift(t *testing.T) {
	cfg := DefaultConfig()
	cfg.SleepSec = 30
	r := Run(cfg)
	for _, d := range r.Drift {
		if d.LegacyDriftMS != 30000 {
			t.Fatalf("S=30s 时 %s 漂移应为 30000ms，实为 %d", d.Class, d.LegacyDriftMS)
		}
	}
	st := r.Stagger
	arms := map[string]StaggerArm{}
	for _, a := range st.Arms {
		arms[a.Policy] = a
	}
	// 休眠改变后 legacy 首射分布变化，但错峰补齐臂仍应全部隔离。
	if arms[string(PolicyStaggered)].StaggerTasks != 40 {
		t.Fatal("错峰拉平臂与休眠时长无关，应保持 40/40")
	}
}
