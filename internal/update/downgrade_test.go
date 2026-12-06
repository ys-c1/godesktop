package update

import (
	"strings"
	"testing"
)

func approxPct(a, b float64, tol float64) bool {
	if a-b < 0 {
		return b-a <= tol
	}
	return a-b <= tol
}

// 上限由最近的不兼容变更给出，而不是版本号大小：默认序列里 1.6.0 改了
// 存储结构，所以目标跨度最大 4（正好是 1.6.0 本身）。
func TestSchemaHorizonFromBreakingChange(t *testing.T) {
	cfg := DefaultDowngradeConfig()
	if got := cfg.SchemaHorizon(); got != 4 {
		t.Fatalf("KMax 应为 4（最近不兼容变更索引），实为 %d", got)
	}
	if cfg.Train[4].Version != "1.6.0" || !cfg.Train[4].BreakingChange {
		t.Fatalf("索引 4 应为 1.6.0 且标注不兼容：%+v", cfg.Train[4])
	}
	// 兼容性与版本号高低无关：1.6.0 比 1.5.0 新，但 1.5.0 的读端不认识新结构。
	p := PlanDowngrade(cfg, 5)
	if !p.Empty || !p.MigrationRequired {
		t.Fatalf("目标 1.5.0 跨过不兼容变更，区间应空且要求迁移，实为 %+v", p)
	}
	if p.TargetVersion != "1.5.0" {
		t.Fatalf("目标版本解析错误：%s", p.TargetVersion)
	}
	// 同一份版本序列只把不兼容标记挪到 1.3.0，上限就变成 7，证明上界随
	// 数据结构变化而非版本号排序。
	moved := cfg
	moved.Train = append([]DowngradeVersion(nil), cfg.Train...)
	moved.Train[4].BreakingChange = false
	moved.Train[7].BreakingChange = true
	if got := moved.SchemaHorizon(); got != 7 {
		t.Fatalf("不兼容标记挪到索引 7 后 KMax 应为 7，实为 %d", got)
	}
	if p := PlanDowngrade(moved, 7); p.Empty {
		t.Fatal("挪动不兼容点后跨度 7 应可降级")
	}
}

// 允许区间内的目标：两端都能启动（双向失败 0），但字段丢失随跨度增加。
func TestCompatibleSpanEndpoints(t *testing.T) {
	p := PlanDowngrade(DefaultDowngradeConfig(), 4)
	if p.Empty {
		t.Fatalf("跨度 4 不应为空：%s", p.Reason)
	}
	if len(p.Spans) != 4 || p.Spans[0] != 1 || p.Spans[3] != 4 {
		t.Fatalf("允许区间应为 [1,4]，实为 %v", p.Spans)
	}
	if p.KMin != 1 || p.KMax != 4 {
		t.Fatalf("全局区间应为 [1,4]，实为 [%d,%d]", p.KMin, p.KMax)
	}

	near, far := p.Near, p.Far
	if near == nil || near.Span != 1 || near.Version != "1.9.0" {
		t.Fatalf("近端应为 k=1/1.9.0，实为 %+v", near)
	}
	if far == nil || far.Span != 4 || far.Version != "1.6.0" {
		t.Fatalf("远端应为 k=4/1.6.0，实为 %+v", far)
	}

	// 题面锚点：单向切换启动失败一成二，且与跨度无关（拒绝的是方向）。
	if near.StartupFailOneWayPct != 12 || far.StartupFailOneWayPct != 12 {
		t.Fatalf("单向启动失败应恒为 12%%，实为 %.2f/%.2f", near.StartupFailOneWayPct, far.StartupFailOneWayPct)
	}
	// 双向切换在兼容区间内能启动：启动失败为 0。
	if near.StartupFailTwoWayPct != 0 || far.StartupFailTwoWayPct != 0 {
		t.Fatalf("兼容区间内双向启动失败应为 0，实为 %.2f/%.2f", near.StartupFailTwoWayPct, far.StartupFailTwoWayPct)
	}

	// 字段丢失：k=1 只丢 2.0.0 的 trace_id（6% * 20000 = 1200）；
	// k=4 累计丢 2.0.0/1.9.0/1.8.0/1.7.0 的新增字段：
	// 1200 + (600+1800) + 900 + 2400 = 6900。
	if near.FieldLossValues != 1200 {
		t.Fatalf("k=1 字段丢失应为 1200 条，实为 %d", near.FieldLossValues)
	}
	if far.FieldLossValues != 6900 {
		t.Fatalf("k=4 字段丢失应为 6900 条，实为 %d", far.FieldLossValues)
	}
	if !approxPct(far.FieldLossPct, 34.5, 1e-9) {
		t.Fatalf("k=4 丢失占比应为 34.5%%，实为 %.2f", far.FieldLossPct)
	}

	// 两端差值：启动失败两项均为 0pp（兼容区间内双向都成功、单向都拒绝），
	// 字段丢失增加 5700 条。
	tw, ow, fl, ok := p.EndpointDiff()
	if !ok {
		t.Fatal("区间非空时应能取端点差值")
	}
	if tw != 0 || ow != 0 {
		t.Fatalf("两端启动失败差应为 0pp/0pp，实为 %.2f/%.2f", tw, ow)
	}
	if fl != 5700 {
		t.Fatalf("两端字段丢失差应为 +5700 条，实为 %d", fl)
	}
}

// 两版对照：兼容区间内双向比单向少 12 个百分点的启动失败，代价是丢字段。
func TestTwoWayVersusOneWay(t *testing.T) {
	p := PlanDowngrade(DefaultDowngradeConfig(), 4)
	if p.Near == nil || p.Far == nil {
		t.Fatal("区间端点缺失")
	}
	for _, pt := range []*DowngradePoint{p.Near, p.Far} {
		if got := pt.StartupFailOneWayPct - pt.StartupFailTwoWayPct; !approxPct(got, 12, 1e-9) {
			t.Fatalf("k=%d 双向应比单向少 12pp 启动失败，实为 %.2f", pt.Span, got)
		}
	}
}

// 跨度超过上限：区间为空，只能先迁移数据再回退。
func TestSpanBeyondHorizonIsEmptyAndNeedsMigration(t *testing.T) {
	p := PlanDowngrade(DefaultDowngradeConfig(), 5)
	if !p.Empty || len(p.Spans) != 0 {
		t.Fatalf("目标1.5.0 跨度 5 应区间为空，实为 %v", p.Spans)
	}
	if !p.MigrationRequired {
		t.Fatal("区间为空时必须要求先数据迁移")
	}
	if p.Near != nil || p.Far != nil {
		t.Fatal("区间为空时不应给出端点")
	}
	// 迁移集合 = 2.0.0..1.5.0 五版新增字段：trace_id, client_ver, region,
	// idem_key, callback_url, deep_link 共 6 个。
	fields := p.MigrationFieldSet()
	if len(fields) != 6 {
		t.Fatalf("迁移字段集合应含 6 个字段，实为 %v", fields)
	}
	// 迁移条数 = 1200+600+1800+900+2400+1100 = 8000。
	if got := p.MigrationFieldValues(); got != 8000 {
		t.Fatalf("迁移字段值条数应为 8000，实为 %d", got)
	}
	// 不兼容点的双向启动失败回到标定 12%。
	pt := p.Points[4]
	if pt.Compatible || pt.StartupFailTwoWayPct != 12 {
		t.Fatalf("跨度 5 应不兼容且双向启动失败 12%%，实为 compatible=%v fail=%.2f",
			pt.Compatible, pt.StartupFailTwoWayPct)
	}
	// 区间为空时端点差值不可用。
	if _, _, _, ok := p.EndpointDiff(); ok {
		t.Fatal("区间为空时不应给出端点差值")
	}
}

// 跨度 0 不是降级；超出版本序列也视为不可达并要求迁移。
func TestNonDowngradeSpans(t *testing.T) {
	if p := PlanDowngrade(DefaultDowngradeConfig(), 0); !p.Empty || p.TargetSpan != 0 {
		t.Fatalf("跨度 0 应视为非降级，实为 %+v", p)
	}
	if p := PlanDowngrade(DefaultDowngradeConfig(), -1); !p.Empty {
		t.Fatal("负跨度应视为非降级")
	}
	if p := PlanDowngrade(DefaultDowngradeConfig(), 20); !p.Empty || !p.MigrationRequired {
		t.Fatalf("超出版本序列应区间为空并要求迁移，实为 %+v", p)
	}
}

// 上界随不兼容变更的位置移动，而不是随版本号数字大小移动：把 1.6.0 的
// 不兼容标记撤掉，上限扩展到最旧版本，跨度 10 也能降级。
func TestHorizonIsDataStructureNotVersionOrder(t *testing.T) {
	cfg := DefaultDowngradeConfig()
	cfg.Train = append([]DowngradeVersion(nil), cfg.Train...)
	cfg.Train[4].BreakingChange = false
	p := PlanDowngrade(cfg, 10)
	if p.KMax != len(cfg.Train)-1 {
		t.Fatalf("无不兼容变更时 KMax 应为最旧索引 %d，实为 %d", len(cfg.Train)-1, p.KMax)
	}
	if p.Empty {
		t.Fatalf("撤掉不兼容标记后跨度 10 应可降级：%s", p.Reason)
	}
	if p.Far.FieldLossValues != 9600 {
		// 跨度 1..10 丢的是索引 0..9 的新增字段：
		// 1200+600+1800+900+2400+1100+1600 = 9600。
		t.Fatalf("跨度 10 字段丢失应为 9600 条，实为 %d", p.Far.FieldLossValues)
	}
}

// 零值配置补齐默认值；String 不空且包含空区间提示。
func TestDowngradeDefaultsAndString(t *testing.T) {
	p := PlanDowngrade(DowngradeConfig{}, 2)
	if p.Config.Records != 20000 || p.Config.OneWayStartupFailPct != 12 {
		t.Fatalf("零值配置未补齐：%+v", p.Config)
	}
	if p.Empty {
		t.Fatalf("跨度 2 应可降级：%s", p.Reason)
	}
	if s := p.String(); len(s) == 0 {
		t.Fatal("String 输出为空")
	}
	e := PlanDowngrade(DowngradeConfig{}, 7)
	if s := e.String(); !strings.Contains(s, "空") || !strings.Contains(s, "迁移") {
		t.Fatalf("空区间 String 应提示迁移：%s", s)
	}
}
