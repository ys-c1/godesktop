package scale

import (
	"math"
	"testing"
)

func mustLevel(t *testing.T, num, den int) Level {
	t.Helper()
	l, err := New(num, den)
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func TestIntegerRatioIsExact(t *testing.T) {
	for _, l := range []Level{mustLevel(t, 1, 1), mustLevel(t, 2, 1), mustLevel(t, 3, 1)} {
		if !l.Integer() || !l.Safe() {
			t.Fatalf("%v 应为整数比", l)
		}
		for logical := 0; logical < 500; logical++ {
			if !l.Exact(logical) || l.Residue(logical) != 0 {
				t.Fatalf("%v 在逻辑 %d 处应精确", l, logical)
			}
		}
	}
	if got := mustLevel(t, 3, 1).Physical(7); got != 21 {
		t.Fatalf("3 倍下 7 逻辑像素应为 21 物理像素，实为 %d", got)
	}
}

func TestNonIntegerRatioNeverExact(t *testing.T) {
	for _, l := range DisplayLadder() {
		if l.Integer() {
			continue
		}
		// 非整数比下，每 Den 个连续逻辑位置恰有 1 个落在整数物理坐标。
		hits := 0
		for logical := 0; logical < l.Den; logical++ {
			if l.Exact(logical) {
				hits++
			}
		}
		if hits != 1 {
			t.Fatalf("%v 在一个周期内应有 1 个精确点，实为 %d", l, hits)
		}
	}
}

func TestParseDecimalIsExact(t *testing.T) {
	cases := map[string]string{
		"125%": "125%", "1.25": "125%", "1.25x": "125%", "150%": "150%",
		"1.5": "150%", "2.5": "250%", "0.1": "10%", "1": "100%", "2": "200%",
	}
	for in, want := range cases {
		l, err := Parse(in)
		if err != nil {
			t.Fatalf("%q：%v", in, err)
		}
		if l.String() != want {
			t.Fatalf("%q 解析为 %v（%s），期望 %s", in, l, l.String(), want)
		}
	}
	for _, bad := range []string{"", "-1", "0", "abc", "1.", ".5", "1.2.3", "-1.25", "0%"} {
		if _, err := Parse(bad); err == nil {
			t.Fatalf("%q 应报错", bad)
		}
	}
}

func TestDisplayLadderSplit(t *testing.T) {
	r := Classify(DisplayLadder())
	if len(r.Safe) != 2 {
		t.Fatalf("7 档中应只有 2 档整数比，实为 %d：%v", len(r.Safe), r.Safe)
	}
	if r.Safe[0].String() != "100%" || r.Safe[1].String() != "200%" {
		t.Fatalf("可用档位应为 100%% 与 200%%，实为 %v", r.Safe)
	}
	if len(r.Outside) != 5 {
		t.Fatalf("不可用档应有 5 个，实为 %d", len(r.Outside))
	}
	if math.Abs(r.OutsideShare()-5.0/7.0) > 1e-12 {
		t.Fatalf("集合外占比应为 5/7，实为 %v", r.OutsideShare())
	}
	if math.Abs(r.OutsideMeanOffGrid()-0.65) > 1e-12 {
		t.Fatalf("集合外非整数采样平均占比应为 65%%，实为 %v", r.OutsideMeanOffGrid())
	}
	if math.Abs(r.OutsideMeanMix()-0.25) > 1e-12 {
		t.Fatalf("集合外平均外来权重应为 0.25，实为 %v", r.OutsideMeanMix())
	}
}

func TestQuantileChecks(t *testing.T) {
	r := Classify(DisplayLadder())

	totalBlur := 0.28
	multiDisplay := 0.40
	// 模糊占比是条件占比；用集合外占比先做一致性核对。
	if got := multiDisplay * r.OutsideShare(); math.Abs(got-totalBlur) > 0.04 {
		t.Fatalf("四成多显示器 × 5/7 集合外 ≈ %.1f%%，与两成八相差过大；假设不成立", got*100)
	}
	if math.Abs(totalBlur/multiDisplay-0.7) > 1e-12 {
		t.Fatal("模糊占多显示器的比例应恰为七成")
	}

	// 七成 = 两成八 / 四成；5/7≈0.714 与 0.7 只在四舍五入的范围内吻合，说明模糊几乎只发生在集合外。
	if math.Abs(r.OutsideShare()-(totalBlur/multiDisplay)) > 0.02 {
		t.Fatalf("集合外占比 %.3f 与两成八除以四成 (=0.7) 相差过大", r.OutsideShare())
	}

	// 口径：整档会话计模糊 vs 按元素计，两者不同但按元素不超过会话口径。
	bySession := r.BlurShare(AnyOffGrid)
	byElement := r.BlurShare(ElementWise)
	if math.Abs(bySession-r.OutsideShare()) > 1e-12 {
		t.Fatal("按会话整档计模糊应等于集合外占比")
	}
	if byElement > bySession {
		t.Fatalf("按元素算 %.1f%% 不应超过按会话算 %.1f%%", byElement*100, bySession*100)
	}

	worst := r.WorstHalfMix()
	if worst.String() != "150%" {
		t.Fatalf("整档级模糊最重的应是一倍五，实为 %v", worst)
	}
	if r.OutsideShare() <= totalBlur {
		t.Fatal("集合外占比应高于模糊占比，否则数据自相矛盾")
	}

	// 集合外每一档的元素级模糊，核对非整数坐标占比区间。
	lo, hi := r.OutsideRange()
	if lo >= hi {
		t.Fatalf("集合外级别模糊占比应有区间，实为 [%v,%v]", lo, hi)
	}
	if lo < 0.5 || hi > 0.75+1e-12 {
		t.Fatalf("集合外按元素计模糊占比应在 50%%..75%%，实为 [%.0f%%,%.0f%%]", lo*100, hi*100)
	}
	for _, l := range r.Outside {
		if l.Den == 2 && BlurOf(l) != 0.5 {
			t.Fatalf("%v 分母为 2，按元素模糊占比应为 50%%", l)
		}
		if l.Den == 4 && BlurOf(l) != 0.75 {
			t.Fatalf("%v 分母为 4，按元素模糊占比应为 75%%", l)
		}
	}
}

func TestHalfMixSeverity(t *testing.T) {
	l25 := mustLevel(t, 5, 4)
	l15 := mustLevel(t, 3, 2)
	if l25.Stats().HalfMixShare() != 0.25 || l15.Stats().HalfMixShare() != 0.5 {
		t.Fatalf("50/50 混合只应集中在分母为 2 的级别：1.25 %v，1.5 %v",
			l25.Stats().HalfMixShare(), l15.Stats().HalfMixShare())
	}
	if l25.Stats().MeanMix() != 0.25 || l15.Stats().MeanMix() != 0.25 {
		t.Fatal("平均外来权重两档都应为 0.25")
	}
	if l15.Stats().FullBlendMajority() != true || l25.Stats().FullBlendMajority() != false {
		t.Fatal("只有 1.5 这类分母为 2 的级别算整档级模糊")
	}
}

func TestCompatible(t *testing.T) {
	one, two := mustLevel(t, 1, 1), mustLevel(t, 2, 1)
	if !Compatible(one, two) || !Compatible(two, one) {
		t.Fatal("整数倍显示器应兼容")
	}
	for _, l := range DisplayLadder() {
		if l.Integer() {
			continue
		}
		if Compatible(one, l) {
			t.Fatalf("%v 与 100%% 不应整数相容", l)
		}
	}
}

func TestCacheBucketsByLevel(t *testing.T) {
	c := NewCache()
	l100, l200 := mustLevel(t, 1, 1), mustLevel(t, 2, 1)
	// 同一窗口、同一逻辑尺寸下两个级别各存一份。
	if err := c.Store(Entry{Level: l100, ID: "w", W: 10, H: 10, Bitmap: "a"}); err != nil {
		t.Fatal(err)
	}
	if err := c.Store(Entry{Level: l200, ID: "w", W: 10, H: 10, Bitmap: "b"}); err != nil {
		t.Fatal(err)
	}
	if c.Len() != 2 {
		t.Fatalf("不同级别应分桶，实为 %d 条", c.Len())
	}
	if e, ok := c.Get(l200, "w", 10, 10); !ok || e.Bitmap != "b" {
		t.Fatal("200% 桶应命中自己的位图")
	}
	// 与 200% 等宽的 150% 逻辑尺寸：物理宽度同是 20，也不能跨级别命中。
	if e, ok := c.Get(mustLevel(t, 3, 2), "w", 20*2/3, 10); ok {
		t.Fatalf("跨级别复用不应命中：%v", e)
	}
	for _, bad := range []Entry{
		{Level: l100, ID: "", W: 1, H: 1},
		{Level: l100, ID: "w", W: 0, H: 1},
		{Level: l100, ID: "w", W: 1, H: 0},
	} {
		if err := c.Store(bad); err != ErrBadSize {
			t.Fatalf("%+v 应报 ErrBadSize，实为 %v", bad, err)
		}
	}
}

func TestLadderValidation(t *testing.T) {
	if _, err := Ladder(250, 100, 25); err != ErrBadLevel {
		t.Fatal("倒序区间应报错")
	}
	if _, err := Ladder(100, 225, 25); err != nil {
		t.Fatal(err)
	}
	if _, err := Ladder(100, 250, 0); err != ErrBadLevel {
		t.Fatal("零步长应报错")
	}
}
