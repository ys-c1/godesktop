// 本文件用显式假设核对两种策略的包体积与失败率：
//   - 固定相邻增量：增量包只支持 span=1，span>=2 因不相邻直接安装失败
//   - 按跨度分档：span=1 增量、span=2 基线差分、span>=3 全量
//
// 模型输入（SpanShare 与各包型投递失败率）全部显式可改，
// 不引用任何外部数据；默认分布取「span>=2 请求占 18%」以复现线上观察到的失败占比。
package update

import (
	"math/rand"
)

// SpanShare 是按跨度统计的请求占比，权重之和应为 1。
type SpanShare struct {
	Span  int
	Share float64
}

// Assumptions 是核对用的显式假设。
type Assumptions struct {
	Population      []SpanShare
	DeltaFailPerHop float64 // 单个相邻增量步的投递/安装失败率
	BaselineFail    float64 // 基线差分包失败率
	FullFail        float64 // 全量包失败率
	Samples         int     // 蒙特卡洛样本数，0 表示只跑解析期望
	Seed            int64
}

// DefaultAssumptions 复现「固定相邻」18% 失败占比的分布：
// span>=2 合计 18%，其余为相邻版本。
func DefaultAssumptions() Assumptions {
	return Assumptions{
		Population: []SpanShare{
			{Span: 1, Share: 0.82},
			{Span: 2, Share: 0.10},
			{Span: 3, Share: 0.05},
			{Span: 4, Share: 0.03},
		},
		DeltaFailPerHop: 0.03,
		BaselineFail:    0.02,
		FullFail:        0.01,
		Samples:         200000,
		Seed:            20261208,
	}
}

// Metrics 是一种策略的核对结果。
type Metrics struct {
	Name        string
	FailRate    float64 // 期望失败率
	AvgSizeMB   float64 // 单次请求平均下发体积（硬失败计 0，因未产生包）
	KindShare   map[string]float64
	MCFailRate  float64 // 蒙特卡洛复核失败率
	MCAvgSizeMB float64
}

func kindForSpan(span int) string {
	switch {
	case span <= 1:
		return KindDelta
	case span == 2:
		return KindBaseline
	default:
		return KindFull
	}
}

func (a Assumptions) failOf(kind string, span int) float64 {
	switch kind {
	case KindDelta:
		// 相邻链有 span 个步，逐步失败率按独立事件复合。
		p := a.DeltaFailPerHop
		chance := 1.0
		for i := 0; i < span; i++ {
			chance *= 1 - p
		}
		return 1 - chance
	case KindBaseline:
		return a.BaselineFail
	default:
		return a.FullFail
	}
}

// EvalTiered 计算按跨度分档策略的期望失败率与平均体积。
func EvalTiered(t *BaselineTable, a Assumptions) Metrics {
	m := Metrics{Name: "tiered", KindShare: map[string]float64{}}
	for _, p := range a.Population {
		kind := kindForSpan(p.Span)
		size := t.sizeFor(kind, p.Span)
		m.KindShare[kind] += p.Share
		m.FailRate += p.Share * a.failOf(kind, p.Span)
		m.AvgSizeMB += p.Share * float64(size)
	}
	if a.Samples > 0 {
		m.MCFailRate, m.MCAvgSizeMB = monteCarlo(t, a, false)
	}
	return m
}

// EvalFixedAdjacent 计算「只发相邻增量」策略：span>=2 必然硬失败。
func EvalFixedAdjacent(t *BaselineTable, a Assumptions) Metrics {
	m := Metrics{Name: "fixed-adjacent", KindShare: map[string]float64{}}
	for _, p := range a.Population {
		if p.Span >= 2 {
			// 增量包只支持相邻版本，跨度不匹配直接失败，无包可发。
			m.FailRate += p.Share
			m.KindShare["hard-fail"] += p.Share
			continue
		}
		size := t.sizeFor(KindDelta, 1)
		m.KindShare[KindDelta] += p.Share
		m.FailRate += p.Share * a.failOf(KindDelta, 1)
		m.AvgSizeMB += p.Share * float64(size)
	}
	if a.Samples > 0 {
		m.MCFailRate, m.MCAvgSizeMB = monteCarlo(t, a, true)
	}
	return m
}

func (t *BaselineTable) sizeFor(kind string, span int) int {
	if kind == KindFull {
		return t.FullSizeMB
	}
	// delta/baseline 按跨度档取体积，缺档兜底全量。
	if t.rowsBySpan == nil {
		t.index()
	}
	if r, ok := t.rowsBySpan[span]; ok {
		return r.SizeMB
	}
	return t.FullSizeMB
}

// monteCarlo 用固定随机种子复核解析期望，固定模式下 span>=2 直接记失败。
func monteCarlo(t *BaselineTable, a Assumptions, fixed bool) (failRate, avgSize float64) {
	rng := rand.New(rand.NewSource(a.Seed))
	failures, totalSize := 0, 0.0
	for i := 0; i < a.Samples; i++ {
		span := sampleSpan(rng, a.Population)
		kind := kindForSpan(span)
		if fixed && span >= 2 {
			failures++
			continue
		}
		if rng.Float64() < a.failOf(kind, span) {
			failures++
			continue
		}
		totalSize += float64(t.sizeFor(kind, span))
	}
	return float64(failures) / float64(a.Samples), totalSize / float64(a.Samples)
}

func sampleSpan(rng *rand.Rand, pop []SpanShare) int {
	x := rng.Float64()
	cum := 0.0
	for _, p := range pop {
		cum += p.Share
		if x < cum {
			return p.Span
		}
	}
	return pop[len(pop)-1].Span
}
