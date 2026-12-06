package autostart

// DisturbanceParams 是打扰率算例的频率参数。
//
// 唯一来自题面的锚点是 PDisabled=0.15：把“应用内自启状态”与“系统设置中的
// 自启项”摆在一起比对，被系统禁用的状态占一成五。其余频率是显式标注的保守
// 示意假设（用于给出量级），下面的单调性证明不依赖任何具体取值——只要集合外
// 场景在真实系统中发生频率为正，把它们纳入提示集合就必然增加提示条数。
type DisturbanceParams struct {
	Users                int     // 统计队列人数（应用内意图=开的用户）
	PDisabled            float64 // 题面锚点：系统实测禁用占比 0.15
	Cycles               int     // 每人每统计周期的启动/对账次数（按每天一次≈30）
	TogglesPerUser       float64 // 每人每周期切换自启的次数
	EnableWriteFailRate  float64 // 每次“开启”切换遭遇最终写入失败的比例
	DisableWriteFailRate float64 // 每次“关闭”切换遭遇最终删除失败的比例
	DriftRate            float64 // 每人每周期发生启动项缺失漂移的概率
	DriftHealRate        float64 // 漂移被自动重建修复的比例
	UnknownStickyRate    float64 // 每人每周期持续读不到状态的概率
	TransientReadRate    float64 // 每次状态读取遇到瞬时错误的比例（均重试恢复）
	TransientWriteRate   float64 // 每次切换遇到瞬时写错误的比例（均重试成功）
	SuccessToggleRate    float64 // 每次切换成功/幂等的比例
	MenuOpensPerUser     float64 // 每人每周期打开托盘菜单的次数
}

// DefaultDisturbanceParams 返回文档算例使用的保守参数。
func DefaultDisturbanceParams() DisturbanceParams {
	return DisturbanceParams{
		Users:                1000,
		PDisabled:            0.15,
		Cycles:               30,
		TogglesPerUser:       0.5,
		EnableWriteFailRate:  0.005,
		DisableWriteFailRate: 0.004,
		DriftRate:            0.02,
		DriftHealRate:        0.8,
		UnknownStickyRate:    0.002,
		TransientReadRate:    0.02,
		TransientWriteRate:   0.03,
		SuccessToggleRate:    0.96,
		MenuOpensPerUser:     4,
	}
}

// PromptCounts 是两种提示策略下，每队列每周期的预期提示条数（可为小数=期望）。
type PromptCounts struct {
	// Boundary 是边界策略 P*：只对 MustNotifySet 中的场景提示，
	// 且同一 episode（同一指纹）只提示一次。
	Boundary map[Scenario]float64
	// OverNotify 是“集合外场景也提示”的对照策略 P′：
	// M 集合基线不变，集合外事件按实际发生次数全部产生提示。
	OverNotify map[Scenario]float64

	BoundaryTotal float64
	OverTotal     float64
	// OutsideExtra 是纯由集合外场景贡献的增量提示数（含同一禁用 episode 的重复观测）。
	OutsideExtra float64
	// Ratio = OverTotal / BoundaryTotal。
	Ratio float64
	// BoundaryPrecision / OverPrecision：提示中“首次出现的必须提示 episode”占比。
	BoundaryPrecision float64
	OverPrecision     float64
}

func sumCounts(m map[Scenario]float64) float64 {
	var total float64
	for _, v := range m {
		total += v
	}
	return total
}

// ModelPromptCounts 计算两种策略的提示计数。
func ModelPromptCounts(p DisturbanceParams) PromptCounts {
	n := float64(p.Users)
	toggleActions := n * p.TogglesPerUser
	reads := n * float64(p.Cycles)

	boundary := map[Scenario]float64{
		// M3：15% 队列处于系统禁用态，每个 episode 首次检测提示一条。
		ScnSystemDisabled: n * p.PDisabled,
		// M1/M2：显式切换的最终失败。
		ScnEnableWriteFailed:  n * p.TogglesPerUser * p.EnableWriteFailRate,
		ScnDisableWriteFailed: n * p.TogglesPerUser * p.DisableWriteFailRate,
		// M4：漂移发生且自愈失败。
		ScnDriftUnrepaired: n * p.DriftRate * (1 - p.DriftHealRate),
		// M5：持续读取失败。
		ScnStateUnknownSticky: n * p.UnknownStickyRate,
		// M6：目标 Linux 队列无此情况。
		ScnBackendUnavailable: 0,
	}

	over := make(map[Scenario]float64, len(boundary)+6)
	for k, v := range boundary {
		over[k] = v
	}
	// 集合外场景若也提示，按事件发生次数计数：
	over[ScnAckedStable] = n * p.PDisabled * float64(p.Cycles-1) // 同一禁用态被反复对账
	over[ScnReadTransient] = reads * p.TransientReadRate         // 瞬时读失败但重试成功
	over[ScnTransientRetryOK] = toggleActions * p.TransientWriteRate
	over[ScnHealedDrift] = n * p.DriftRate * p.DriftHealRate
	over[ScnEnableOK] = toggleActions * p.SuccessToggleRate // 成功/幂等切换合计
	over[ScnRenderOnly] = n * p.MenuOpensPerUser            // 每次开菜单渲染都“汇报”一次

	bTotal := sumCounts(boundary)
	oTotal := sumCounts(over)
	outside := 0.0
	for _, s := range OutsidePromptScenarios() {
		outside += over[s]
	}
	pc := PromptCounts{
		Boundary:          boundary,
		OverNotify:        over,
		BoundaryTotal:     bTotal,
		OverTotal:         oTotal,
		OutsideExtra:      outside,
		Ratio:             oTotal / bTotal,
		BoundaryPrecision: 1,
		OverPrecision:     bTotal / oTotal,
	}
	return pc
}

// OutsidePromptScenarios 返回“集合外但在对照策略里也会提示”的场景，
// 即证明打扰率增量的来源集合。
func OutsidePromptScenarios() []Scenario {
	return []Scenario{
		ScnAckedStable,
		ScnReadTransient,
		ScnTransientRetryOK,
		ScnHealedDrift,
		ScnEnableOK,
		ScnRenderOnly,
	}
}

// DisturbanceDelta 是形式化证明的核心：在边界策略 P* 之上，把 extra 场景
// 也纳入提示，打扰率的期望增量等于这些场景的频次加权和，恒非负；
// 任一 extra 场景频次为正即严格上升。
func DisturbanceDelta(freq map[Scenario]float64, extra ...Scenario) float64 {
	var delta float64
	for _, s := range extra {
		delta += freq[s]
	}
	return delta
}

// FalseBeliefRateUnderSilent 给出“静默跳过”策略下的错误感知率：
// 用户在应用内开启自启并看到（本地）成功，而系统实测禁用的比例就是题面锚点。
// 静默策略没有读回、没有回执，这个矛盾对用户完全不可见。
func FalseBeliefRateUnderSilent(pDisabled float64) float64 { return pDisabled }
