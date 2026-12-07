package update

import (
	"errors"
	"testing"

	"godesktop/internal/model"
)

func TestSpanAndTiers(t *testing.T) {
	s := NewSelector(nil)
	cases := []struct {
		name    string
		current string
		target  string
		span    int
		kind    string
		anchor  string
		reason  string
		sizeMB  int
		steps   int
	}{
		{"已是最新", "1.4.0", "1.4.0", 0, KindNone, "", ReasonUpToDate, 0, 0},
		{"相邻一版走增量", "1.3.0", "1.4.0", 1, KindDelta, "1.3.0", ReasonDelta, 35, 1},
		{"隔两版走基线差分", "1.2.0", "1.4.0", 2, KindBaseline, "1.2.0", ReasonBaseline, 60, 1},
		{"跨三版直接全量", "1.1.0", "1.4.0", 3, KindFull, "1.4.0", ReasonFull, 150, 1},
		{"跨四版直接全量", "1.0.0", "1.4.0", 4, KindFull, "1.4.0", ReasonFull, 150, 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			span, err := s.SpanOf(c.current, c.target)
			if err != nil || span != c.span {
				t.Fatalf("跨度应为 %d，实为 %d err=%v", c.span, span, err)
			}
			pkg, err := s.Select(c.current, c.target)
			if err != nil {
				t.Fatal(err)
			}
			if pkg.Kind != c.kind || pkg.Anchor != c.anchor || pkg.Reason != c.reason {
				t.Fatalf("分档不符：%+v", pkg)
			}
			if pkg.SizeMB != c.sizeMB || len(pkg.Steps) != c.steps {
				t.Fatalf("体积/步数不符：%+v", pkg)
			}
		})
	}
}

func TestLookupSpan(t *testing.T) {
	s := NewSelector(nil)
	r, ok := s.LookupSpan(2)
	if !ok || r.Kind != KindBaseline || r.AnchorRule != AnchorTarget2 {
		t.Fatalf("按跨度查表失败：%+v ok=%v", r, ok)
	}
	if _, ok := s.LookupSpan(99); ok {
		t.Fatal("不存在的跨度应返回 false")
	}
}

func TestFallbackBaselineToDeltaChain(t *testing.T) {
	// 制品库里 span=2 基线包缺失，应回退到两个相邻增量。
	s := NewSelector(nil).WithAvailability(func(anchor, target string, sizeMB int) bool {
		return !(anchor == "1.2.0" && target == "1.4.0")
	})
	pkg, err := s.Select("1.2.0", "1.4.0")
	if err != nil {
		t.Fatal(err)
	}
	if pkg.Kind != KindDelta || pkg.Reason != ReasonDeltaChain {
		t.Fatalf("应回退到相邻增量链：%+v", pkg)
	}
	if len(pkg.Steps) != 2 || pkg.SizeMB != 70 {
		t.Fatalf("增量链应为两步共 70MB：%+v", pkg)
	}
	if pkg.Steps[0].Anchor != "1.2.0" || pkg.Steps[1].ToVersion != "1.4.0" {
		t.Fatalf("增量链锚点不对：%+v", pkg.Steps)
	}
}

func TestFallbackToFull(t *testing.T) {
	// span=2 基线与全部相邻增量都缺，最终回退全量。
	s := NewSelector(nil).WithAvailability(func(anchor, target string, sizeMB int) bool {
		return sizeMB >= 100 // 只有全量包可用
	})
	pkg, err := s.Select("1.2.0", "1.4.0")
	if err != nil {
		t.Fatal(err)
	}
	if pkg.Kind != KindFull || pkg.Reason != ReasonFullFallback {
		t.Fatalf("应回退到全量：%+v", pkg)
	}
}

func TestRequiredRowNoSilentFallback(t *testing.T) {
	tbl := DefaultTable()
	for i := range tbl.Rows {
		if tbl.Rows[i].Span == 2 {
			tbl.Rows[i].Required = true
		}
	}
	s := NewSelector(tbl).WithAvailability(func(anchor, target string, sizeMB int) bool {
		return !(anchor == "1.2.0" && target == "1.4.0")
	})
	_, err := s.Select("1.2.0", "1.4.0")
	if !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("强制档缺包应报错而非静默回退，err=%v", err)
	}
}

func TestSpan3NeverUsesDelta(t *testing.T) {
	// 即便全量包声明可用、增量也可用，span>=3 也不允许走差分链。
	s := NewSelector(nil)
	pkg, err := s.Select("1.0.0", "1.3.0")
	if err != nil {
		t.Fatal(err)
	}
	if pkg.Kind != KindFull || pkg.Reason != ReasonFull {
		t.Fatalf("跨三版必须全量：%+v", pkg)
	}
}

func TestBadVersions(t *testing.T) {
	s := NewSelector(nil)
	if _, err := s.SpanOf("9.9.9", "1.4.0"); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("未知版本应报 ErrNotFound，err=%v", err)
	}
	if _, err := s.SpanOf("1.4.0", "1.0.0"); !errors.Is(err, model.ErrBadOption) {
		t.Fatalf("目标更旧应报 ErrBadOption，err=%v", err)
	}
}

func TestValidateTable(t *testing.T) {
	bad := DefaultTable()
	bad.Rows[0].Span = 2 // 制造 span=1 缺档
	if err := bad.Validate(); err == nil {
		t.Fatal("缺 span=1 档应校验失败")
	}
	bad2 := DefaultTable()
	bad2.FullSizeMB = 0
	if err := bad2.Validate(); err == nil {
		t.Fatal("全量体积非法应校验失败")
	}
	if err := DefaultTable().Validate(); err != nil {
		t.Fatalf("默认表应合法：%v", err)
	}
}

func TestSimulationMatchesObservedFailure(t *testing.T) {
	tbl := DefaultTable()
	a := DefaultAssumptions()

	fixed := EvalFixedAdjacent(tbl, a)
	tiered := EvalTiered(tbl, a)

	// 固定相邻：span>=2 占比 18%，纯兼容性硬失败即 18%，与线上观察一致。
	if got := hardFailShare(a); !approx(got, 0.18, 1e-9) {
		t.Fatalf("硬失败占比应为 0.18，实为 %f", got)
	}
	if !approx(fixed.FailRate, 0.18+a.shareSpan(1)*a.DeltaFailPerHop, 1e-9) {
		t.Fatalf("固定相邻期望失败率不符：%f", fixed.FailRate)
	}
	if fixed.MCFailRate <= 0 || abs(fixed.MCFailRate-fixed.FailRate) > 0.01 {
		t.Fatalf("蒙特卡洛应贴近解析期望：%+v", fixed)
	}
	// 分档后失败率应大幅下降到个位数。
	if tiered.FailRate >= 0.05 {
		t.Fatalf("分档失败率应低于 5%%，实为 %.4f", tiered.FailRate)
	}
	if tiered.FailRate >= fixed.FailRate {
		t.Fatalf("分档失败率 %.4f 不应高于固定模式 %.4f", tiered.FailRate, fixed.FailRate)
	}
	if tiered.MCAvgSizeMB <= 0 || tiered.AvgSizeMB >= float64(tbl.FullSizeMB) {
		t.Fatalf("平均体积应显著小于全量：%+v", tiered)
	}
	t.Logf("固定相邻 失败率=%.4f 平均体积=%.1fMB | 分档 失败率=%.4f 平均体积=%.1fMB",
		fixed.FailRate, fixed.AvgSizeMB, tiered.FailRate, tiered.AvgSizeMB)
	t.Logf("蒙特卡洛复核 fixed=%.4f tiered=%.4f", fixed.MCFailRate, tiered.MCFailRate)
}

func (a Assumptions) shareSpan(span int) float64 {
	for _, p := range a.Population {
		if p.Span == span {
			return p.Share
		}
	}
	return 0
}

func hardFailShare(a Assumptions) float64 {
	sum := 0.0
	for _, p := range a.Population {
		if p.Span >= 2 {
			sum += p.Share
		}
	}
	return sum
}

func approx(x, y, tol float64) bool { return abs(x-y) <= tol }
func abs(x float64) float64 {
	if x < 0 {
		return -x
	}
	return x
}
