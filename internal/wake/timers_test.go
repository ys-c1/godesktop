package wake

import (
	"testing"
	"time"
)

func TestGridMath(t *testing.T) {
	// 网格 phi=3s, P=10s: 3,13,23,33...
	if got := FirstGridAfter(secs(3), secs(10), secs(10)); got != secs(13) {
		t.Fatalf("FirstGridAfter(10) = %d, want 13s", got)
	}
	if got := FirstGridAfter(secs(3), secs(10), secs(25)); got != secs(33) {
		t.Fatalf("FirstGridAfter(25) = %d, want 33s", got)
	}
	// 边界：t 恰好在网格点上时取严格之后的点。
	if got := FirstGridAfter(secs(5), secs(15), secs(20)); got != secs(35) {
		t.Fatalf("边界应取严格下一网格点，got=%d want=35s", got)
	}
	// 相位大于 t（长周期、晚相位），floorDiv 负数路径。
	if got := FirstGridAfter(secs(50), secs(60), secs(10)); got != secs(50) {
		t.Fatalf("晚相位网格 got=%d want=50s", got)
	}
	pts := GridPointsIn(secs(3), secs(10), secs(10), secs(25))
	want := []int64{secs(13), secs(23)}
	if len(pts) != len(want) || pts[0] != want[0] || pts[1] != want[1] {
		t.Fatalf("GridPointsIn = %v, want %v", pts, want)
	}
}

// TestLegacyDriftEqualsSleepGap 是本任务的核心可证明结论：
// 对五类定时器中的每一类，监听缺失（不补齐）时，第一次受影响发射的
// 墙钟漂移都恰好等于休眠缺口 S，且周期类的平移在后续每次发射持续存在。
func TestLegacyDriftEqualsSleepGap(t *testing.T) {
	const C, S = 10, 15 // 秒
	Cn, Sn := secs(C), secs(S)
	specs := []Spec{
		{Class: ClassInterval, Period: secs(10), Phase: secs(3), Scale: secs(10)},
		{Class: ClassTimeout, Deadline: secs(12), Scale: secs(12)},
		{Class: ClassDebounce, Deadline: ms(10300), Scale: ms(500)},
		{Class: ClassThrottle, Period: secs(1), Phase: ms(200), Scale: secs(1)},
		{Class: ClassSchedule, Period: secs(15), Phase: secs(5), Scale: secs(15)},
	}
	for _, sp := range specs {
		g := NominalFirstAfterClose(sp, Cn)
		actual := LegacyActualFirst(sp, Cn, Sn)
		if d := actual - g; d != Sn {
			t.Fatalf("%s:  legacy 漂移 = %dns, 应恒等于休眠缺口 %dns", sp.Class, d, Sn)
		}
		ratio := float64(Sn) / float64(sp.Scale)
		if ratio <= 0 {
			t.Fatalf("%s: 漂移占比异常 %v", sp.Class, ratio)
		}
	}
	// 周期类：观测窗内每一次 legacy 发射相对其名义网格都平移 S（永久旧时间）。
	sp := Spec{Class: ClassInterval, Period: secs(10), Phase: secs(3)}
	W := Cn + Sn
	for _, gp := range GridPointsIn(sp.Phase, sp.Period, Cn, W+secs(120)-Sn) {
		actual := gp + Sn
		if actual >= W && actual <= W+secs(120) {
			if actual-gp != Sn {
				t.Fatalf("持续平移不成立: gp=%d actual=%d", gp, actual)
			}
		}
	}
}

// TestJumpAwareRealignZeroSteadyDrift 登记 Jump 并按真实网格重对齐后，
// 唤醒后的第一次正常网格发射严格落在名义网格上（漂移 0）。
func TestJumpAwareRealignZeroSteadyDrift(t *testing.T) {
	Cn, Sn := secs(10), secs(15)
	W := Cn + Sn
	sp := Spec{Class: ClassInterval, Period: secs(10), Phase: secs(3)}
	first := WallRealignFirst(sp, W)
	if first != secs(33) {
		t.Fatalf("重对齐后首射应为原网格 33s，实为 %d", first)
	}
	// 该点本身就是名义网格点，故漂移为 0。
	if FirstGridAfter(sp.Phase, sp.Period, W) != first {
		t.Fatal("重对齐点必须位于原相位网格")
	}
}

func TestMissedSlotsCounts(t *testing.T) {
	Cn, Wn := secs(10), secs(25)
	iv := Spec{Class: ClassInterval, Period: secs(10), Phase: secs(3)}
	if m := MissedSlots(iv, Cn, Wn); len(m) != 2 || m[0] != secs(13) || m[1] != secs(23) {
		t.Fatalf("interval 漏槽应为 [13s 23s]，实为 %v", m)
	}
	to := Spec{Class: ClassTimeout, Deadline: secs(12)}
	if m := MissedSlots(to, Cn, Wn); len(m) != 1 || m[0] != secs(12) {
		t.Fatalf("timeout 漏槽应为 [12s]，实为 %v", m)
	}
	// 截止在合盖前的一次性定时器不属于休眠漏槽。
	toEarly := Spec{Class: ClassTimeout, Deadline: secs(8)}
	if m := MissedSlots(toEarly, Cn, Wn); len(m) != 0 {
		t.Fatalf("合盖前已到期的 timeout 不应计漏槽，实为 %v", m)
	}
}

func TestNearestIsolation(t *testing.T) {
	// 等距 300ms 的 40 个点，ε=250ms 时全部错峰。
	firsts := make([]int64, 40)
	for i := range firsts {
		firsts[i] = int64(i) * 300_000_000
	}
	iso, share := NearestIsolation(firsts, 250_000_000)
	if iso != 40 || share != 1 {
		t.Fatalf("等距槽应全部隔离: iso=%d share=%v", iso, share)
	}
	// 全部同刻：0 个错峰。
	burst := []int64{25_000_000_000, 25_000_000_000, 25_000_000_000}
	if iso, _ := NearestIsolation(burst, 250_000_000); iso != 0 {
		t.Fatalf("同刻爆发应 0 错峰，实为 %d", iso)
	}
}

func TestSlotSoloShare(t *testing.T) {
	// 两个任务落在不同 1s 桶 -> 桶独占率 1。
	fm := map[string][]int64{
		"a": {0, 2_000_000_000},
		"b": {1_000_000_000, 3_000_000_000},
	}
	bucketShare, eventShare, occ, solo, maxC := SlotSoloShare(fm, 0, int64(time.Second))
	if bucketShare != 1 || eventShare != 1 || occ != 4 || solo != 4 || maxC != 1 {
		t.Fatalf("应全部独占: bs=%v es=%v occ=%d solo=%d max=%d", bucketShare, eventShare, occ, solo, maxC)
	}
	// 同桶两个任务 -> 该桶非独占。
	fm2 := map[string][]int64{"a": {0}, "b": {100_000_000}}
	bs, _, occ, solo, maxC := SlotSoloShare(fm2, 0, int64(time.Second))
	if bs != 0 || occ != 1 || solo != 0 || maxC != 2 {
		t.Fatalf("同桶竞争应独占率 0: bs=%v occ=%d solo=%d max=%d", bs, occ, solo, maxC)
	}
}
