package window

import (
	"testing"

	"godesktop/internal/model"
)

var primary = model.Rect{X: 0, Y: 0, W: 1920, H: 1080}

func win(id string, r model.Rect) model.Window {
	return model.Window{ID: id, Visible: true, Bounds: r}
}

// 拔掉副屏后，落在副屏上的所有窗口都应回到主屏可见区。
func TestSetScreensRescuesWindowsOnRemovedScreen(t *testing.T) {
	m := New(primary)
	m.SetScreens([]model.Rect{primary, {X: 1920, Y: 0, W: 1920, H: 1080}})
	m.Open(win("main", model.Rect{X: 100, Y: 100, W: 800, H: 600}))
	m.Open(win("prefs", model.Rect{X: 3000, Y: 900, W: 400, H: 300}))
	m.Open(win("welcome", model.Rect{X: 2400, Y: -200, W: 500, H: 400}))

	if moved := m.SetScreens([]model.Rect{primary}); moved != 2 {
		t.Fatalf("应移回 2 个窗口，实为 %d", moved)
	}
	for _, w := range m.Snapshot() {
		if !reachable(w.Bounds, []model.Rect{primary}) {
			t.Fatalf("%s 仍不可达：%v", w.ID, w.Bounds)
		}
	}
	if got := m.wins["main"].Bounds; got != (model.Rect{X: 100, Y: 100, W: 800, H: 600}) {
		t.Fatalf("主屏上的窗口不该被移动，实为 %v", got)
	}
}

// 拓扑再次变化时，已经可达的窗口保持用户摆放，不反复夹屏。
func TestSetScreensKeepsReachablePositions(t *testing.T) {
	m := New(primary)
	m.Open(win("main", model.Rect{X: 1200, Y: 700, W: 400, H: 300}))
	userPos := m.wins["main"].Bounds

	m.SetScreens([]model.Rect{primary, {X: 1920, Y: 0, W: 1920, H: 1080}})
	m.SetScreens([]model.Rect{primary})
	if got := m.wins["main"].Bounds; got != userPos {
		t.Fatalf("可达窗口被覆盖：%v -> %v", userPos, got)
	}
}

// 副屏坐标平移（如主屏换边）后，窗口依旧可达就不移动。
func TestSetScreensKeepsReachableOnShiftedLayout(t *testing.T) {
	left := model.Rect{X: -1920, Y: 0, W: 1920, H: 1080}
	m := New(left)
	m.SetScreens([]model.Rect{left, primary})
	m.Open(win("main", model.Rect{X: -1800, Y: 300, W: 600, H: 400}))

	// 拓扑只去掉主屏，left 仍在，窗口可达。
	if moved := m.SetScreens([]model.Rect{left}); moved != 0 {
		t.Fatalf("可达窗口不该被移动，实为 %d", moved)
	}
}

// 只露出一点的窗口也算不可达，应被移回。
func TestSetScreensRescuesBarelyVisibleWindow(t *testing.T) {
	m := New(primary)
	m.Open(win("main", model.Rect{X: 100, Y: 100, W: 400, H: 300}))
	// 模拟用户拖到只剩一条缝的位置（拖拽路径不在本包内，直接置位）。
	m.wins["main"].Bounds = model.Rect{X: 1910, Y: 1070, W: 400, H: 300}

	if moved := m.SetScreens([]model.Rect{primary}); moved != 1 {
		t.Fatalf("窗口不可抓取，应移回 1 个，实为 %d", moved)
	}
	r := m.wins["main"].Bounds
	if r.X+r.W != primary.W || r.Y+titleBar != primary.H {
		t.Fatalf("应夹到主屏右下角，实为 %v", r)
	}
}

// Open 在已知多屏拓扑下保留窗口在原屏的位置。
func TestOpenKeepsWindowOnKnownSecondaryScreen(t *testing.T) {
	m := New(primary)
	m.SetScreens([]model.Rect{primary, {X: 1920, Y: 0, W: 1920, H: 1080}})
	w := m.Open(win("prefs", model.Rect{X: 2000, Y: 200, W: 400, H: 300}))
	if w.Bounds.X != 2000 {
		t.Fatalf("副屏上开的窗口不该被夹回主屏，实为 %v", w.Bounds)
	}
}

// 无屏幕信息时 SetScreens 不动任何东西。
func TestSetScreensEmptyIsNoop(t *testing.T) {
	m := New(primary)
	m.Open(win("main", model.Rect{X: 100, Y: 100, W: 400, H: 300}))
	if moved := m.SetScreens(nil); moved != 0 {
		t.Fatalf("空拓扑应忽略，实为 %d", moved)
	}
}
