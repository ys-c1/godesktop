package update

import (
	"math"
	"testing"
)

func approx(a, b, tol float64) bool { return math.Abs(a-b) <= tol }

// 题面锚点在 k=1 必须逐字成立：差分体积一成、整包成功率九成九、差分七成。
func TestAnchorAtSpanOne(t *testing.T) {
	p := PlanRetention(DefaultRetentionConfig(), VersionTrain)
	if p.KLo != 1 || p.KHi != 10 {
		t.Fatalf("基线时限 180s 下窗口应为 [1,10]，实为 [%d,%d]", p.KLo, p.KHi)
	}
	near := p.Near
	if near == nil || near.Span != 1 || near.Version != "1.3.0" {
		t.Fatalf("窗口下沿应为 k=1/1.3.0，实为 %+v", near)
	}
	if !approx(near.DeltaRatio, 0.10, 1e-12) {
		t.Fatalf("k=1 差分体积比应为 0.10（一成），实为 %v", near.DeltaRatio)
	}
	if !approx(near.DeltaSizeMB, 12, 1e-9) || !approx(near.FullSizeMB, 120, 1e-9) {
		t.Fatalf("k=1 体积应为 整包120/差分12 MB，实为 %v/%v", near.FullSizeMB, near.DeltaSizeMB)
	}
	if !approx(near.SizeGapMB, 108, 1e-9) || !approx(near.SizeGapFrac, 0.90, 1e-12) {
		t.Fatalf("k=1 体积差应为 108MB（占整包90%%），实为 %.2fMB / %.4f", near.SizeGapMB, near.SizeGapFrac)
	}
	if !approx(near.PFull, 0.99, 1e-12) || !approx(near.PDeltaChain, 0.70, 1e-12) {
		t.Fatalf("k=1 成功率锚点应为 0.99/0.70，实为 %v/%v", near.PFull, near.PDeltaChain)
	}
	if !approx(near.PDeltaPolicy, 0.70, 1e-12) {
		t.Fatalf("插值曲线在窗口下沿必须等于锚点 0.70，实为 %v", near.PDeltaPolicy)
	}
	if !approx(near.SuccessGapPP, 29.0, 1e-9) {
		t.Fatalf("k=1 成功率差应为 29 个百分点，实为 %.4f", near.SuccessGapPP)
	}
	// 失败风险倍数：(1-0.70)/(1-0.99) = 30。
	riskFull := 1 - near.PFull
	riskDelta := 1 - near.PDeltaPolicy
	if !approx(riskDelta/riskFull, 30, 1e-9) {
		t.Fatalf("差分失败风险应为整包的 30 倍，实为 %.2f 倍", riskDelta/riskFull)
	}
}

// 窗口上沿 k=10 是体积平价点；成功率端点取链式值 0.7^10。
func TestFarEndpointParityAndReliability(t *testing.T) {
	p := PlanRetention(DefaultRetentionConfig(), VersionTrain)
	far := p.Far
	if far == nil || far.Span != 10 || far.Version != "0.9.0" {
		t.Fatalf("窗口上沿应为 k=10/0.9.0，实为 %+v", far)
	}
	if !approx(far.DeltaRatio, 1.0, 1e-12) {
		t.Fatalf("k=10 累计差分比应为 1（体积平价），实为 %v", far.DeltaRatio)
	}
	if !approx(far.SizeGapMB, 0, 1e-9) {
		t.Fatalf("k=10 体积差应为 0，实为 %.2fMB", far.SizeGapMB)
	}
	wantChain := math.Pow(0.70, 10)
	if !approx(far.PDeltaChain, wantChain, 1e-12) {
		t.Fatalf("k=10 链式成功率应为 %.10f，实为 %v", wantChain, far.PDeltaChain)
	}
	if !approx(far.PDeltaPolicy, wantChain, 1e-12) {
		t.Fatalf("插值曲线上沿必须等于链式端点 %.10f，实为 %v", wantChain, far.PDeltaPolicy)
	}
	wantGapPP := (0.99 - wantChain) * 100
	if !approx(far.SuccessGapPP, wantGapPP, 1e-6) {
		t.Fatalf("k=10 成功率差应为 %.4fpp，实为 %.4f", wantGapPP, far.SuccessGapPP)
	}
	if got := far.SuccessGapPP; got < 96.0 || got > 96.2 {
		t.Fatalf("k=10 成功率差应约 96.18pp，实为 %.2f", got)
	}
}

// 窗口内部必须按跨度线性插值，且保留强度 Mandate 从 0 线性升到 1。
func TestLinearInterpolationInsideWindow(t *testing.T) {
	p := PlanRetention(DefaultRetentionConfig(), VersionTrain)
	if len(p.Window) != 10 {
		t.Fatalf("基线窗口应有 10 个点，实为 %d", len(p.Window))
	}
	nearChain, farChain := 0.70, math.Pow(0.70, 10)
	for _, pt := range p.Window {
		wantMandate := float64(pt.Span-1) / 9
		if !approx(pt.Mandate, wantMandate, 1e-12) {
			t.Errorf("k=%d Mandate 应为 %.4f，实为 %.4f", pt.Span, wantMandate, pt.Mandate)
		}
		wantPolicy := nearChain + (farChain-nearChain)*wantMandate
		if !approx(pt.PDeltaPolicy, wantPolicy, 1e-12) {
			t.Errorf("k=%d 插值成功率应为 %.6f，实为 %.6f", pt.Span, wantPolicy, pt.PDeltaPolicy)
		}
		// 体积轴本身就是跨度线性：SizeGapFrac = 1 - 0.1*k。
		if !approx(pt.SizeGapFrac, 1-0.1*float64(pt.Span), 1e-12) {
			t.Errorf("k=%d 体积差比例应为 %.2f，实为 %.4f", pt.Span, 1-0.1*float64(pt.Span), pt.SizeGapFrac)
		}
		// 单调性：跨度越大，成功率差越大、整包保留强度越高。
		if pt.Span > 1 {
			prev := p.Window[pt.Span-2]
			if pt.SuccessGapPP <= prev.SuccessGapPP {
				t.Errorf("k=%d 成功率差 %.2f 未严格大于 k=%d 的 %.2f", pt.Span, pt.SuccessGapPP, pt.Span-1, prev.SuccessGapPP)
			}
			if pt.Mandate <= prev.Mandate {
				t.Errorf("k=%d Mandate 未大于前一点", pt.Span)
			}
		}
	}
}

// 时限越紧，窗口下沿越小（窗口越宽）；时限松到补救链全程可行时窗口为空，
// 但 k=1 常驻整包不受影响。
func TestDeadlineMovesKnee(t *testing.T) {
	cases := []struct {
		T        int
		wantKLo  int
		nonEmpty bool
	}{
		{120, 1, true},   // 紧于 k=1 补救链 200s
		{180, 1, true},   // 基线
		{200, 2, true},   // k=1 补救链恰好 200s 可行，k=2 为 208s 不可行
		{240, 7, true},   // 192+8*6=240 可行，k=7=248 不可行
		{264, 10, true},  // k=9=264 可行，k=10=272 不可行
		{272, 11, false}, // 超出 MaxSpan=10，时限不强制远跨度窗口
		{300, 14, false},
		{600, 52, false},
	}
	for _, tc := range cases {
		cfg := DefaultRetentionConfig()
		cfg.DeadlineSec = tc.T
		kLo := cfg.DeadlineKLo()
		if kLo != tc.wantKLo {
			t.Errorf("T=%d KLo 应为 %d，实为 %d", tc.T, tc.wantKLo, kLo)
		}
		p := PlanRetention(cfg, VersionTrain)
		empty := len(p.Window) == 0
		if empty == tc.nonEmpty {
			t.Errorf("T=%d 窗口非空性应为 %v，实为 empty=%v", tc.T, tc.nonEmpty, empty)
		}
		// k=1 上一版是“两份安装包”铁律的常驻整包点，任何时限下都在。
		if p.Standing.Span != 1 {
			t.Errorf("k=1 常驻整包点丢失：%+v", p.Standing)
		}
	}
	// 单调性：网格里 T 增大时 KLo 不减。
	grid := PlanRetention(DefaultRetentionConfig(), VersionTrain).Grid
	for i := 1; i < len(grid); i++ {
		if grid[i].KLo < grid[i-1].KLo {
			t.Fatalf("时限网格 KLo 非单调：T=%d KLo=%d < 上一行 T=%d KLo=%d",
				grid[i].DeadlineSec, grid[i].KLo, grid[i-1].DeadlineSec, grid[i-1].KLo)
		}
	}
}

// 敏感性表在 T=240 时窗口为 k=7..10（版本 1.0.2..0.9.0），
// 整包总占用 4*120=480MB；对应累计差分总占用 84+96+108+120=408MB。
func TestDeadlineGridRowT240(t *testing.T) {
	p := PlanRetention(DefaultRetentionConfig(), VersionTrain)
	var row *DeadlineRow
	for i := range p.Grid {
		if p.Grid[i].DeadlineSec == 240 {
			row = &p.Grid[i]
		}
	}
	if row == nil {
		t.Fatal("网格缺少 T=240 行")
	}
	if row.KLo != 7 || row.KHi != 10 || len(row.WindowSpans) != 4 {
		t.Fatalf("T=240 窗口应为 [7,10] 共4跨，实为 KLo=%d spans=%v", row.KLo, row.WindowSpans)
	}
	if len(row.WindowVersions) != 4 || row.WindowVersions[0] != "1.0.2" || row.WindowVersions[3] != "0.9.0" {
		t.Fatalf("T=240 版本标签错误：%v", row.WindowVersions)
	}
	if !approx(row.FullWindowMB, 480, 1e-9) {
		t.Fatalf("T=240 整包总占用应为 480MB，实为 %.0f", row.FullWindowMB)
	}
	// k=7..10 的差分体积：84+96+108+120 = 408。
	if !approx(row.DeltaWindowMB, 408, 1e-9) {
		t.Fatalf("T=240 差分总占用应为 408MB，实为 %.0f", row.DeltaWindowMB)
	}
}

// 配置缺省补齐：零值配置不应产生除零或空窗口异常。
func TestZeroConfigFillsDefaults(t *testing.T) {
	p := PlanRetention(RetentionConfig{}, VersionTrain)
	if p.Config.FullSizeMB != 120 || p.Config.DeadlineSec != 180 || p.Config.MaxSpan != 10 {
		t.Fatalf("零值配置未补齐默认值：%+v", p.Config)
	}
	if len(p.Window) != 10 || p.Near == nil || p.Far == nil {
		t.Fatalf("补齐后基线窗口应完整，window=%d near=%v far=%v", len(p.Window), p.Near, p.Far)
	}
}

// 没有版本标签时规划仍可按跨度工作。
func TestNoVersionLabels(t *testing.T) {
	p := PlanRetention(DefaultRetentionConfig(), nil)
	if p.Near.Version != "" || p.Far.Version != "" {
		t.Fatal("未提供版本序列时标签应为空")
	}
	if len(p.Window) != 10 {
		t.Fatalf("无标签不影响跨度核算，窗口点数=%d", len(p.Window))
	}
	if out := p.String(); len(out) == 0 {
		t.Fatal("String 输出为空")
	}
}
