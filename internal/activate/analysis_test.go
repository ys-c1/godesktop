package activate

import (
	"reflect"
	"testing"
)

func TestExperimentDeterministic(t *testing.T) {
	p := DefaultParams()
	r1 := RunExperiment(p)
	r2 := RunExperiment(p)
	if !reflect.DeepEqual(r1, r2) {
		t.Fatal("固定种子下两次核对结果必须逐位一致")
	}
	if r1.ShowOnly.Samples != p.Samples || r1.FullChain.Samples != p.Samples {
		t.Fatal("样本数应透传")
	}
}

func TestTwoVariantsSideBySide(t *testing.T) {
	r := RunExperiment(DefaultParams())

	// 只显示版：链上只有 show，主窗口几乎不可能真正前置。
	if r.ShowOnly.FrontFail < 0.90 {
		t.Fatalf("只显示版前置失败率应接近 100%%，实为 %.3f", r.ShowOnly.FrontFail)
	}
	// 完整链（与菜单项同路径）：失败率应显著下降。
	if r.FullChain.FrontFail > 0.25 {
		t.Fatalf("完整链前置失败率应低于 25%%，实为 %.3f", r.FullChain.FrontFail)
	}
	if r.FullChain.ActivationOK > 1-r.FullChain.FrontFail+1e-9 {
		t.Fatal("核验成功占比应与前置成功占比一致（完整链含 verify）")
	}

	// 题述锚点：两版二次点击占比差两倍；仿真在标定参数下应复现到 1.8~2.2。
	if r.SecondClickRatio < 1.8 || r.SecondClickRatio > 2.2 {
		t.Fatalf("二次点击占比比值应在 2.0 附近（1.8~2.2），实为 %.3f；"+
			"show=%.4f full=%.4f", r.SecondClickRatio, r.ShowOnly.SecondClick, r.FullChain.SecondClick)
	}
	if r.ShowOnly.SecondClick <= r.FullChain.SecondClick*1.7 {
		t.Fatalf("只显示版二次点击应明显更高：show=%.4f full=%.4f",
			r.ShowOnly.SecondClick, r.FullChain.SecondClick)
	}
	t.Logf("两版：show-only 前置失败=%.2f%% 二次点击=%.2f%%；"+
		"full-chain 前置失败=%.2f%% 二次点击=%.2f%%；比值=%.2fx",
		r.ShowOnly.FrontFail*100, r.ShowOnly.SecondClick*100,
		r.FullChain.FrontFail*100, r.FullChain.SecondClick*100, r.SecondClickRatio)
}

func TestAblationMissingStepFailureShares(t *testing.T) {
	r := RunExperiment(DefaultParams())
	if len(r.Ablation) != len(Order()) {
		t.Fatalf("应有 %d 条消融行，实为 %d", len(Order()), len(r.Ablation))
	}
	byName := map[string]AblationRow{}
	for i, row := range r.Ablation {
		if row.Removed != Order()[i] {
			t.Fatalf("消融行顺序应与链顺序一致：第 %d 行 %s != %s", i, row.Removed, Order()[i])
		}
		if row.FrontFail < 0 || row.FrontFail > 1 {
			t.Fatalf("%s 失败率越界：%.3f", row.Removed, row.FrontFail)
		}
		byName[row.Removed] = row
	}

	full := r.FullChain.FrontFail
	act := byName[StepActivate]
	if act.FrontFail < 0.5 {
		t.Fatalf("缺 activate 时前置失败占比应过半（这是旧回调的真实缺口），实为 %.2f%%",
			act.FrontFail*100)
	}
	if act.DeltaPP <= 40 {
		t.Fatalf("缺 activate 应带来最大的失败率跃升，增量仅 %.1fpp", act.DeltaPP)
	}
	// 缺 activate 必须是所有单步缺失里最致命的。
	for name, row := range byName {
		if name == StepActivate {
			continue
		}
		if row.FrontFail > act.FrontFail+0.02 {
			t.Fatalf("缺 %s 的失败率 %.2f%% 不应超过缺 activate 的 %.2f%%",
				name, row.FrontFail*100, act.FrontFail*100)
		}
	}
	// show 缺失会让隐藏/最小化到托盘的样本彻底无法映射，失败率应高于全链。
	if byName[StepShow].FrontFail <= full+0.03 {
		t.Fatalf("缺 show 应明显抬高失败率：ablation=%.3f full=%.3f",
			byName[StepShow].FrontFail, full)
	}
	// verify/attend 是核对与兜底环节，不改变链结束时的真实前台归属。
	if abs(byName[StepVerify].FrontFail-full) > 0.02 {
		t.Fatalf("缺 verify 不应改变真实前置结果：%.3f vs full %.3f",
			byName[StepVerify].FrontFail, full)
	}
	if abs(byName[StepAttend].FrontFail-full) > 0.02 {
		t.Fatalf("缺 attend 不应改变真实前置结果：%.3f vs full %.3f",
			byName[StepAttend].FrontFail, full)
	}
	t.Logf("全链前置失败=%.2f%%；消融：%+v", full*100, r.Ablation)
}

func TestExperimentSmallSampleNormalizes(t *testing.T) {
	r := RunExperiment(Params{Samples: 37, Seed: 1})
	if r.ShowOnly.Samples != 37 {
		t.Fatal("自定义样本数应生效")
	}
	for _, row := range r.Ablation {
		if row.FrontFail < 0 || row.FrontFail > 1 {
			t.Fatalf("消融占比越界：%+v", row)
		}
	}
}

func abs(x float64) float64 {
	if x < 0 {
		return -x
	}
	return x
}
