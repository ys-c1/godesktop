package autostart

import (
	"testing"
)

func TestModelAnchorIsFifteenPercent(t *testing.T) {
	pc := ModelPromptCounts(DefaultDisturbanceParams())
	// 题面锚点：1000 名意图开启用户中，系统禁用态 = 150。
	if got := pc.Boundary[ScnSystemDisabled]; got != 150 {
		t.Fatalf("M3 计数应为 150（1000*0.15），实为 %v", got)
	}
	t.Logf("边界策略分项：%+v", pc.Boundary)
	t.Logf("全提示分项：%+v", pc.OverNotify)
	t.Logf("BoundaryTotal=%.1f OverTotal=%.1f OutsideExtra=%.1f Ratio=%.2fx Precision boundary=%.2f over=%.3f",
		pc.BoundaryTotal, pc.OverTotal, pc.OutsideExtra, pc.Ratio, pc.BoundaryPrecision, pc.OverPrecision)
}

func TestOverNotifyOutsideSetRaisesDisturbance(t *testing.T) {
	pc := ModelPromptCounts(DefaultDisturbanceParams())
	if pc.OverTotal <= pc.BoundaryTotal {
		t.Fatalf("集合外也提示后打扰总量必须上升：boundary=%.1f over=%.1f", pc.BoundaryTotal, pc.OverTotal)
	}
	if pc.OutsideExtra <= 0 {
		t.Fatal("集合外增量必须为正")
	}
	// 每个集合外来源在默认参数下都应贡献正增量。
	for _, s := range OutsidePromptScenarios() {
		if pc.OverNotify[s] <= 0 {
			t.Fatalf("集合外场景 %s 的频次应为正", s)
		}
	}
	// 仅“集合外场景”本身（不含 M 基线）就应显著超过整个边界策略的提示量：
	// 证明把集合外场景纳入提示不是边际噪声，而是打扰率的主要来源。
	if pc.OutsideExtra < pc.BoundaryTotal {
		t.Fatalf("集合外增量 %.1f 应大于边界总量 %.1f", pc.OutsideExtra, pc.BoundaryTotal)
	}
	if pc.OverPrecision >= 0.1 {
		t.Fatalf("全提示策略的有效提示精度应低于 10%%，实为 %.3f", pc.OverPrecision)
	}
}

func TestDisturbanceDeltaMonotonic(t *testing.T) {
	pc := ModelPromptCounts(DefaultDisturbanceParams())
	// 空增量为 0；逐个加入集合外场景，增量严格单调上升。
	if d := DisturbanceDelta(pc.OverNotify); d != 0 {
		t.Fatalf("无 extra 时增量应为 0，实为 %v", d)
	}
	acc := 0.0
	for _, s := range OutsidePromptScenarios() {
		acc += pc.OverNotify[s]
		got := DisturbanceDelta(pc.OverNotify, s)
		if got != pc.OverNotify[s] {
			t.Fatalf("单场景增量计算错误：%s", s)
		}
	}
	all := DisturbanceDelta(pc.OverNotify, OutsidePromptScenarios()...)
	if all != acc || all != pc.OutsideExtra {
		t.Fatalf("合计增量不一致：all=%v acc=%v outside=%v", all, acc, pc.OutsideExtra)
	}
}

func TestDisturbanceConclusionRobustToParameters(t *testing.T) {
	for _, pDisabled := range []float64{0.05, 0.15, 0.30} {
		for _, cycles := range []int{7, 30, 90} {
			p := DefaultDisturbanceParams()
			p.PDisabled = pDisabled
			p.Cycles = cycles
			pc := ModelPromptCounts(p)
			if pc.OverTotal <= pc.BoundaryTotal {
				t.Fatalf("p=%.2f cycles=%d：全提示必须更打扰", pDisabled, cycles)
			}
			// 重复观测类随对账周期线性放大：周期越多，集合外重复提示越严重。
			repeat := pc.OverNotify[ScnAckedStable]
			wantRepeat := float64(p.Users) * pDisabled * float64(cycles-1)
			if repeat != wantRepeat {
				t.Fatalf("重复计数不对：got=%v want=%v", repeat, wantRepeat)
			}
		}
	}
}

func TestSilentPolicyDecouplesPerception(t *testing.T) {
	if got := FalseBeliefRateUnderSilent(0.15); got != 0.15 {
		t.Fatalf("静默策略下错误感知率应等于禁用占比 0.15，实为 %v", got)
	}
	// 边界设计中托盘勾选位直接派生自系统 Read：同一批 15% 状态会被如实显示，
	// 不再存在“UI 说开、系统其实禁”的脱钩。该不变量由 TestReboot... 与
	// TestRefreshBeforeTray... 的 Checked==EffectiveOn 断言保证。
}
