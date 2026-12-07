package dropzone

import (
	"math"
	"testing"
)

// 测试用双屏布局：主屏 1920x1080 缩放 100%，副屏 1440x900 DIP、缩放 150%
// （物理 2160x1350），DIP 原点在主屏右侧 X=1920。
func testDisplays(secondaryScale float64) []Display {
	return []Display{
		{ID: "primary", Scale: 1.0, Bounds: RectF{X: 0, Y: 0, W: 1920, H: 1080}},
		{ID: "secondary", Scale: secondaryScale, Bounds: RectF{X: 1920, Y: 0, W: 1440, H: 900}},
	}
}

// buildEvent 用全局 DIP 落点反推物理光标，构造一次拖放事件。
// cursorGlobalDIP 是虚拟桌面全局 DIP（主屏原点为 (0,0)，副屏 X≥1920）；
// Cursor 是其换算后的物理像素（OS 回调口径）。ZoneGlobal 是按主屏基准
// 存储的本地 DIP 投放区原点（缺陷链路里就是这份未换算的几何），
// Client 为光标相对投放区原点的本地 DIP，ZoneSize 为 DIP 尺寸。
func buildEvent(d Display, cursorGlobalDIP, zoneLocalDIP PointF, zoneW, zoneH float64) DropEvent {
	cursorPhysical, err := LocalToGlobal(cursorGlobalDIP, d)
	if err != nil {
		panic(err)
	}
	localX := cursorGlobalDIP.X - d.Bounds.X
	localY := cursorGlobalDIP.Y - d.Bounds.Y
	return DropEvent{
		Cursor:     cursorPhysical,
		Client:     PointF{X: localX - zoneLocalDIP.X, Y: localY - zoneLocalDIP.Y},
		ZoneGlobal: zoneLocalDIP,
		ZoneSize:   PointF{X: zoneW, Y: zoneH},
	}
}

const zoneW, zoneH = 480.0, 320.0

// abEvents 生成 20 个投放样本：13 个落在主屏投放区，7 个落在副屏投放区。
// 副屏样本取在缩放带状区：相对副屏原点 local ∈ (480,720] x (320,480]，
// 即物理缩放后仍在区内（完整换算命中），但 DIP 未缩放区之外（无换算落空）。
func abEvents(t *testing.T) []DropEvent {
	t.Helper()
	displays := testDisplays(1.5)
	primary, secondary := displays[0], displays[1]

	primaryZone := PointF{X: 200, Y: 150}
	secondaryZone := PointF{X: 200, Y: 100} // 副屏本地（按主屏基准存储）

	events := make([]DropEvent, 0, 20)
	// 主屏 13 个点，覆盖投放区内部网格。
	for i := 0; i < 13; i++ {
		cursorDIP := PointF{
			X: primaryZone.X + 20 + float64(i%7)*60,
			Y: primaryZone.Y + 20 + float64(i/7)*90,
		}
		events = append(events, buildEvent(primary, cursorDIP, primaryZone, zoneW, zoneH))
	}
	// 副屏 7 个点，全部用虚拟桌面全局 DIP：localX ∈ (480,720)、
	// localY ∈ (320,420)（1.5x 带状区，副屏原点 DIP=(1920,0)；上界 420
	// 由物理区高 480 反推，保证物理点严格落在物理区内）。
	// 完整换算命中；DIP 未缩放区（480x320）之外，无换算与只加原点落空。
	// 7 个点逐一满足：localX*1.5 ∈ (720,1080)、localY*1.5 ∈ (480,630)，
	// 即物理点严格落在物理区 [3180,3900) x [150,630) 内；同时 localX>480、
	// localY>320，落在 DIP 未缩放区之外。
	secondaryDIP := []PointF{
		{X: 2404, Y: 322}, {X: 2412, Y: 332}, {X: 2430, Y: 342},
		{X: 2460, Y: 352}, {X: 2500, Y: 360}, {X: 2540, Y: 368},
		{X: 2590, Y: 380},
	}
	for _, dip := range secondaryDIP {
		events = append(events, buildEvent(secondary, dip, secondaryZone, zoneW, zoneH))
	}
	return events
}

// BuggyMap 复现缺陷版本：不做任何显示器换算，把按主屏基准存储的本地 DIP
// 投放区几何直接当成虚拟桌面物理像素，与物理光标比较。主屏（原点 0、
// 缩放 1.0）上恰好正确；副屏上先错一个整屏原点，再错一个缩放。
func BuggyMap(ev DropEvent) (PointF, DropZone) {
	zone := DropZone{Bounds: RectF{
		X: ev.ZoneGlobal.X,
		Y: ev.ZoneGlobal.Y,
		W: ev.ZoneSize.X,
		H: ev.ZoneSize.Y,
	}}
	return ev.Cursor, zone
}

// localZoneToDIP 把按主屏基准存储的本地 DIP 投放区原点搬到虚拟桌面
// 全局 DIP：加光标所在屏的 DIP 原点，缩放不动。
func localZoneToDIP(ev DropEvent, d Display) DropEvent {
	out := ev
	out.ZoneGlobal = PointF{X: ev.ZoneGlobal.X + d.Bounds.X, Y: ev.ZoneGlobal.Y + d.Bounds.Y}
	return out
}

// AdditionOnlyMap 对照版本一：只补副屏原点的加法换算，缩放仍按 1.0。
// 同缩放屏上完全正确；异构缩放屏上坐标残留的偏差正好是被省略的缩放项。
func AdditionOnlyMap(ev DropEvent, displays []Display) (PointF, DropZone, error) {
	d, err := DisplayAtPhysical(ev.Cursor, displays)
	if err != nil {
		return PointF{}, DropZone{}, err
	}
	return MapEventAdditionOnly(localZoneToDIP(ev, d), displays)
}

// FullMap 正确版本：先按光标所在屏补原点平移，再按该屏 Scale 做缩放折算，
// 两步齐全，落点偏差为 0。
func FullMap(ev DropEvent, displays []Display) (PointF, DropZone, error) {
	d, err := DisplayAtPhysical(ev.Cursor, displays)
	if err != nil {
		return PointF{}, DropZone{}, err
	}
	return MapEvent(localZoneToDIP(ev, d), displays)
}

// TestABConversion 把有换算与无换算两版摊开：同 20 个样本下，无换算版
// 7/20 落错位置（35%），按光标所在屏完整换算版 0 落错。
func TestABConversion(t *testing.T) {
	displays := testDisplays(1.5)
	events := abEvents(t)
	if len(events) != 20 {
		t.Fatalf("样本数应为 20，实际 %d", len(events))
	}

	buggyMiss, correctMiss := 0, 0
	for i, ev := range events {
		cursorB, zoneB := BuggyMap(ev)
		if !zoneB.Hit(cursorB) {
			buggyMiss++
		}
		cursorC, zoneC, err := FullMap(ev, displays)
		if err != nil {
			t.Fatalf("样本 %d 换算失败：%v", i, err)
		}
		if !zoneC.Hit(cursorC) {
			correctMiss++
		}
	}
	if got := float64(buggyMiss) / float64(len(events)); math.Abs(got-0.35) > 1e-9 {
		t.Fatalf("无换算落错占比应为 0.35，实际 %.2f（%d/%d）", got, buggyMiss, len(events))
	}
	if correctMiss != 0 {
		t.Fatalf("换算后不应有落错，实际 %d 个", correctMiss)
	}
	t.Logf("无换算落错 %d/20 = %.0f%%；按屏完整换算落错 0/20 = 0%%", buggyMiss, float64(buggyMiss)/20*100)
}

// TestCorrectDeviationPixels 核对换算后落点与期望物理位置的像素偏差。
// 完整换算偏差 0；无换算与只加原点两版的偏差作为对照逐档列出。
func TestCorrectDeviationPixels(t *testing.T) {
	displays := testDisplays(1.5)
	events := abEvents(t)

	var maxFull, maxBuggy, maxAddOnly float64
	var sample struct {
		buggy, addOnly, full float64
	}
	for i, ev := range events {
		d, err := DisplayAtPhysical(ev.Cursor, displays)
		if err != nil {
			t.Fatalf("样本 %d 找不到屏：%v", i, err)
		}

		cursorF, zoneF, err := FullMap(ev, displays)
		if err != nil {
			t.Fatalf("样本 %d 完整换算失败：%v", i, err)
		}
		if !zoneF.Hit(cursorF) {
			t.Fatalf("样本 %d 完整换算后未命中", i)
		}
		devFull := PixelDeviation(cursorF, clampToZone(cursorF, zoneF))
		maxFull = math.Max(maxFull, devFull)

		_, zoneB := BuggyMap(ev)
		devBuggy := PixelDeviation(ev.Cursor, clampToZone(ev.Cursor, zoneB))
		maxBuggy = math.Max(maxBuggy, devBuggy)

		cursorA, zoneA, err := AdditionOnlyMap(ev, displays)
		if err != nil {
			t.Fatalf("样本 %d 加法版换算失败：%v", i, err)
		}
		devAdd := PixelDeviation(cursorA, clampToZone(cursorA, zoneA))
		maxAddOnly = math.Max(maxAddOnly, devAdd)

		if d.ID == "secondary" && sample.full == 0 && sample.buggy == 0 {
			sample = struct{ buggy, addOnly, full float64 }{devBuggy, devAdd, devFull}
		}
	}
	if maxFull != 0 {
		t.Fatalf("完整换算后最大偏差应 0 像素，实际 %.2f", maxFull)
	}
	t.Logf("最大落点偏差：完整换算 %.2f px；只加原点 %.2f px；无换算 %.2f px",
		maxFull, maxAddOnly, maxBuggy)
	t.Logf("副屏首个样本：无换算偏差 %.2f px，只加原点偏差 %.2f px，完整换算 %.2f px",
		sample.buggy, sample.addOnly, sample.full)
	if sample.buggy <= 0 || sample.addOnly <= 0 {
		t.Fatalf("两版对照都应存在非零偏差：%+v", sample)
	}
	if sample.full != 0 {
		t.Fatalf("完整换算偏差应为 0：%+v", sample)
	}
}

// TestOriginScaleResidual 直接量化投放区原点的映射误差，这是“只做加法
// 换算仍会偏”的根因：加法版原点漏乘了 Scale。误差随缩放比线性变化，
// 1.5 -> 2.0 时缩放项误差正好翻倍。
func TestOriginScaleResidual(t *testing.T) {
	zoneLocal := PointF{X: 200, Y: 100}
	// 取区内点 local=(300,200)，保证完整换算在两种缩放下都命中。
	cursorDIP := PointF{X: 2220, Y: 200}

	measure := func(scale float64) (fullOrigin, addOrigin, buggyOrigin PointF) {
		displays := testDisplays(scale)
		secondary := displays[1]
		ev := buildEvent(secondary, cursorDIP, zoneLocal, zoneW, zoneH)

		_, zoneF, err := FullMap(ev, displays)
		if err != nil {
			t.Fatal(err)
		}
		_, zoneA, err := AdditionOnlyMap(ev, displays)
		if err != nil {
			t.Fatal(err)
		}
		_, zoneB := BuggyMap(ev)
		return PointF{zoneF.Bounds.X, zoneF.Bounds.Y}, PointF{zoneA.Bounds.X, zoneA.Bounds.Y}, PointF{zoneB.Bounds.X, zoneB.Bounds.Y}
	}

	full15, add15, bug15 := measure(1.5)
	full20, add20, bug20 := measure(2.0)

	// 完整换算原点即真实物理原点，两版误差都以它为基准。
	residualAdd15 := PixelDeviation(add15, full15)
	residualAdd20 := PixelDeviation(add20, full20)
	residualBug15 := PixelDeviation(bug15, full15)
	residualBug20 := PixelDeviation(bug20, full20)

	if residualAdd15 <= 0 || residualAdd20 <= 0 {
		t.Fatalf("只加原点应有缩放残留：1.5x=%.2f 2.0x=%.2f", residualAdd15, residualAdd20)
	}
	if math.Abs(residualAdd20/residualAdd15-2.0) > 1e-9 {
		t.Fatalf("缩放翻倍后加法版残留应翻倍：1.5x=%.2f 2.0x=%.2f 比值=%.3f",
			residualAdd15, residualAdd20, residualAdd20/residualAdd15)
	}
	t.Logf("投放区原点映射误差（相对完整换算）：")
	t.Logf("  只加原点：1.5x=%.2f px，2.0x=%.2f px，比值 %.2f（缩放项翻倍）",
		residualAdd15, residualAdd20, residualAdd20/residualAdd15)
	t.Logf("  无换算  ：1.5x=%.2f px，2.0x=%.2f px，比值 %.3f（原点+缩放叠加）",
		residualBug15, residualBug20, residualBug20/residualBug15)

	// 完整换算在两种缩放下落点偏差都为 0。
	for _, scale := range []float64{1.5, 2.0} {
		displays := testDisplays(scale)
		ev := buildEvent(displays[1], cursorDIP, zoneLocal, zoneW, zoneH)
		cursor, zone, err := FullMap(ev, displays)
		if err != nil {
			t.Fatal(err)
		}
		if !zone.Hit(cursor) {
			t.Fatalf("%.1fx 完整换算应命中", scale)
		}
		if dev := PixelDeviation(cursor, clampToZone(cursor, zone)); dev != 0 {
			t.Fatalf("%.1fx 完整换算偏差应为 0，实际 %.2f", scale, dev)
		}
	}
}

// TestRoundTrip 物理 -> DIP -> 物理应还原，含负原点屏（副屏在左侧）。
func TestRoundTrip(t *testing.T) {
	d := Display{ID: "left", Scale: 1.25, Bounds: RectF{X: -1600, Y: 0, W: 1280, H: 800}}
	cases := []PointF{
		{X: -1600, Y: 0},
		{X: -1000.5, Y: 320.25},
		{X: 0, Y: 799.99},
	}
	for _, dip := range cases {
		physical, err := LocalToGlobal(dip, d)
		if err != nil {
			t.Fatal(err)
		}
		back, err := GlobalToLocal(physical, d)
		if err != nil {
			t.Fatal(err)
		}
		if math.Abs(back.X-dip.X) > 1e-9 || math.Abs(back.Y-dip.Y) > 1e-9 {
			t.Fatalf("往返不一致：dip=%v physical=%v back=%v", dip, physical, back)
		}
	}
}

// TestDisplayAtPhysical 物理光标跨屏反查，落在所有屏外要报错。
func TestDisplayAtPhysical(t *testing.T) {
	displays := testDisplays(1.5)
	secondary := displays[1]

	// 副屏 DIP 中部 -> 物理点。
	physical, err := LocalToGlobal(PointF{X: 2640, Y: 450}, secondary)
	if err != nil {
		t.Fatal(err)
	}
	got, err := DisplayAtPhysical(physical, displays)
	if err != nil || got.ID != "secondary" {
		t.Fatalf("应命中副屏，得到 %+v err=%v", got, err)
	}

	// 主屏原点。
	got, err = DisplayAtPhysical(PointF{X: 10, Y: 10}, displays)
	if err != nil || got.ID != "primary" {
		t.Fatalf("应命中主屏，得到 %+v err=%v", got, err)
	}

	if _, err := DisplayAtPhysical(PointF{X: 99999, Y: 99999}, displays); err != ErrNoDisplay {
		t.Fatalf("屏外点应报 ErrNoDisplay，得到 %v", err)
	}
}

// TestRoundPixel 物理像素四舍五入结算。
func TestRoundPixel(t *testing.T) {
	if x, y := RoundPixel(PointF{X: 2489.6, Y: 293.4}); x != 2490 || y != 293 {
		t.Fatalf("取整不对：%d,%d", x, y)
	}
}

// clampToZone 把点夹到投放区矩形上，用于量化“离正确落点差多少像素”。
func clampToZone(p PointF, z DropZone) PointF {
	return PointF{
		X: clamp(p.X, z.Bounds.X, z.Bounds.X+z.Bounds.W),
		Y: clamp(p.Y, z.Bounds.Y, z.Bounds.Y+z.Bounds.H),
	}
}

func clamp(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
