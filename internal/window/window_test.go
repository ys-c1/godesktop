package window

import (
	"testing"

	"godesktop/internal/model"
)

func orders(ws []model.Window) []string {
	out := make([]string, 0, len(ws))
	for _, w := range ws {
		out = append(out, w.ID)
	}
	return out
}

func sameOrder(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestRestoreKeepsZOrderRegardlessOfPayloadOrder(t *testing.T) {
	base := New(model.Rect{X: 0, Y: 0, W: 1920, H: 1080})
	ids := []string{"a", "b", "c", "d"}
	for _, id := range ids {
		base.Open(model.Window{ID: id, Visible: true, Bounds: model.Rect{X: 10, Y: 10, W: 200, H: 150}})
	}
	asc := base.Snapshot() // 底 -> 顶

	// 顶 -> 底 传入（旧实现逐条 Open 会整体反转）
	reversed := make([]model.Window, 0, len(asc))
	for i := len(asc) - 1; i >= 0; i-- {
		reversed = append(reversed, asc[i])
	}

	dst := New(model.Rect{X: 0, Y: 0, W: 1920, H: 1080})
	dst.Restore(reversed)

	if got := orders(dst.Snapshot()); !sameOrder(got, ids) {
		t.Fatalf("回放后 Z 序应保持底->顶 %v，实为 %v", ids, got)
	}
	if dst.Top() != "d" {
		t.Fatalf("顶层应为 d，实为 %s", dst.Top())
	}
}

func TestRestoreFocusReturnsOriginalTop(t *testing.T) {
	base := New(model.Rect{X: 0, Y: 0, W: 1920, H: 1080})
	base.Open(model.Window{ID: "a", Visible: true, Bounds: model.Rect{X: 0, Y: 0, W: 100, H: 100}})
	base.Open(model.Window{ID: "b", Visible: true, Bounds: model.Rect{X: 0, Y: 0, W: 100, H: 100}})
	base.Open(model.Window{ID: "c", Visible: true, Bounds: model.Rect{X: 0, Y: 0, W: 100, H: 100}})
	snap := base.Snapshot()

	dst := New(model.Rect{X: 0, Y: 0, W: 1920, H: 1080})
	n, focus := dst.RestoreWithFocus(snap)
	if n != 3 {
		t.Fatalf("应恢复 3 个，实为 %d", n)
	}
	if focus != "c" {
		t.Fatalf("应聚焦原顶层 c，实为 %s", focus)
	}
	if dst.Top() != focus {
		t.Fatalf("聚焦后顶层应等于返回的焦点 %s，实为 %s", focus, dst.Top())
	}
}

func TestRestoreSkipsInvisibleAndDedupes(t *testing.T) {
	snap := []model.Window{
		{ID: "a", Visible: true, Z: 0},
		{ID: "hidden", Visible: false, Z: 1},
		{ID: "a", Visible: true, Z: 2, Title: "新标题"},
		{ID: "", Visible: true, Z: 3},
		{ID: "b", Visible: true, Z: 4},
	}
	m := New(model.Rect{X: 0, Y: 0, W: 1920, H: 1080})
	n, focus := m.RestoreWithFocus(snap)
	if n != 2 {
		t.Fatalf("应恢复 a、b 两个，实为 %d", n)
	}
	if got := orders(m.Snapshot()); !sameOrder(got, []string{"a", "b"}) {
		t.Fatalf("Z 序应为 [a b]，实为 %v", got)
	}
	if m.Snapshot()[0].Title != "新标题" {
		t.Fatalf("重复 ID 应保留 Z 最大的一条，实为 %q", m.Snapshot()[0].Title)
	}
	if focus != "b" {
		t.Fatalf("焦点应为 b，实为 %s", focus)
	}
}

func TestRestoreTwiceDoesNotDuplicate(t *testing.T) {
	snap := []model.Window{{ID: "a", Visible: true, Z: 0}, {ID: "b", Visible: true, Z: 1}}
	m := New(model.Rect{X: 0, Y: 0, W: 1920, H: 1080})
	m.Restore(snap)
	m.Restore(snap)
	if got := len(m.Snapshot()); got != 2 {
		t.Fatalf("重复恢复应幂等，实为 %d 个窗口", got)
	}
}

func TestClampToOwningScreen(t *testing.T) {
	primary := model.Rect{X: 0, Y: 0, W: 1920, H: 1080}
	secondary := model.Rect{X: 1920, Y: 0, W: 1920, H: 1080}
	m := NewScreens(primary, secondary)

	// 完全落在副屏的窗口不应被夹回主屏。
	r := m.Clamp(model.Rect{X: 2500, Y: 200, W: 400, H: 300})
	if r.X < secondary.X || r.X+r.W > secondary.X+secondary.W {
		t.Fatalf("副屏窗口应留在副屏，实为 %v", r)
	}
	if r.X == 1520 {
		t.Fatal("副屏窗口被错误地夹回主屏")
	}

	// 大部分落在主屏、越出右缘的窗口仍夹回主屏。
	r = m.Clamp(model.Rect{X: 1700, Y: 0, W: 400, H: 200})
	if r.X+r.W > primary.W {
		t.Fatalf("主屏窗口应夹回主屏，实为 %v", r)
	}
	if r.X != primary.W-400 {
		t.Fatalf("应夹到主屏右缘，实为 %v", r)
	}
}

func TestRestoreMultiScreenFocusesOriginalTopScreen(t *testing.T) {
	primary := model.Rect{X: 0, Y: 0, W: 1920, H: 1080}
	secondary := model.Rect{X: 1920, Y: 0, W: 1920, H: 1080}
	m := NewScreens(primary, secondary)

	snap := []model.Window{
		{ID: "back", Visible: true, Z: 0, Bounds: model.Rect{X: 100, Y: 100, W: 400, H: 300}},
		{ID: "front", Visible: true, Z: 1, Bounds: model.Rect{X: 2000, Y: 100, W: 400, H: 300}},
	}
	n, focus := m.RestoreWithFocus(snap)
	if n != 2 {
		t.Fatalf("应恢复 2 个，实为 %d", n)
	}
	if focus != "front" {
		t.Fatalf("焦点应给原顶层 front，实为 %s", focus)
	}
	_, idx, ok := m.ActiveScreen()
	if !ok || idx != 1 {
		t.Fatalf("原顶层在副屏，焦点屏应为 1，实为 %d (ok=%v)", idx, ok)
	}
}

func TestRestoreFallsBackWhenScreenGone(t *testing.T) {
	// 原顶层所在的屏在恢复时已不存在。
	m := NewScreens(model.Rect{X: 0, Y: 0, W: 1920, H: 1080})
	snap := []model.Window{
		{ID: "front", Visible: true, Z: 1, Bounds: model.Rect{X: 3000, Y: 100, W: 400, H: 300}},
	}
	_, focus := m.RestoreWithFocus(snap)
	if focus != "front" {
		t.Fatalf("应聚焦原顶层 front，实为 %s", focus)
	}
	got := m.Snapshot()[0].Bounds
	if got.X < 0 || got.X+got.W > 1920 {
		t.Fatalf("所在屏消失后应移到最近屏并夹回，实为 %v", got)
	}
}
