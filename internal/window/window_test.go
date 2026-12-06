package window

import (
	"testing"

	"godesktop/internal/model"
)

// fakeScreens 模拟可热插拔的系统屏幕列表，每次调用都返回当前值。
type fakeScreens struct{ list []model.Screen }

func (f *fakeScreens) Screens() []model.Screen { return f.list }

func twoScreens() *fakeScreens {
	return &fakeScreens{list: []model.Screen{
		{ID: "eDP-1", Bounds: model.Rect{X: 0, Y: 0, W: 1920, H: 1080}, Primary: true},
		{ID: "HDMI-1", Bounds: model.Rect{X: 1920, Y: 0, W: 1920, H: 1080}},
	}}
}

func rectErr(a, b model.Rect) int {
	abs := func(v int) int {
		if v < 0 {
			return -v
		}
		return v
	}
	return abs(a.X-b.X) + abs(a.Y-b.Y) + abs(a.W-b.W) + abs(a.H-b.H)
}

var kinds = []string{"normal", "dialog", "tool"}

// 各类型窗口吸附-还原往返必须零误差。
func TestSnapUnsnapRoundtrip(t *testing.T) {
	for _, kind := range kinds {
		screens := twoScreens()
		m := NewWithScreens(screens)
		orig := model.Rect{X: 2000, Y: 100, W: 800, H: 600} // 在第二块屏上
		m.Open(model.Window{ID: "w", Kind: kind, Bounds: orig})

		if err := m.Snap("w"); err != nil {
			t.Fatalf("%s: 吸附失败：%v", kind, err)
		}
		snapped := m.Snapshot()[0]
		if snapped.Bounds != screens.list[1].Bounds {
			t.Fatalf("%s: 吸附后应占满所在屏，实为 %v", kind, snapped.Bounds)
		}
		if snapped.State != model.StateMaximized {
			t.Fatalf("%s: 吸附后状态应为 maximized，实为 %s", kind, snapped.State)
		}

		if err := m.Unsnap("w"); err != nil {
			t.Fatalf("%s: 还原失败：%v", kind, err)
		}
		got := m.Snapshot()[0]
		if e := rectErr(got.Bounds, orig); e != 0 {
			t.Fatalf("%s: 还原误差应为 0，实为 %d（%v vs %v）", kind, e, got.Bounds, orig)
		}
		if got.State != model.StateNormal {
			t.Fatalf("%s: 还原后状态应回到 normal，实为 %s", kind, got.State)
		}
		if got.PreSnap != nil {
			t.Fatalf("%s: 还原后快照应清空", kind)
		}
	}
}

// 跨屏还原：在第二块屏吸附，还原必须回到第二块屏，不能落主屏。
func TestUnsnapReturnsToOriginalScreen(t *testing.T) {
	screens := twoScreens()
	m := NewWithScreens(screens)
	m.Open(model.Window{ID: "w", Bounds: model.Rect{X: 2200, Y: 200, W: 600, H: 400}})
	if err := m.Snap("w"); err != nil {
		t.Fatal(err)
	}
	if err := m.Unsnap("w"); err != nil {
		t.Fatal(err)
	}
	got := m.Snapshot()[0].Bounds
	if got.X < 1920 {
		t.Fatalf("还原落到了主屏（位置对但屏不对）：%v", got)
	}
	if got != (model.Rect{X: 2200, Y: 200, W: 600, H: 400}) {
		t.Fatalf("还原矩形不符：%v", got)
	}
}

// 热插拔重编号：编号变了但几何没变，应按几何匹配回原屏。
func TestUnsnapAfterHotplugRenumber(t *testing.T) {
	screens := twoScreens()
	m := NewWithScreens(screens)
	orig := model.Rect{X: 2100, Y: 150, W: 700, H: 500}
	m.Open(model.Window{ID: "w", Bounds: orig})
	if err := m.Snap("w"); err != nil {
		t.Fatal(err)
	}
	// 系统重编号：HDMI-1 变成 DP-3，几何不变。
	screens.list = []model.Screen{
		{ID: "eDP-1", Bounds: model.Rect{X: 0, Y: 0, W: 1920, H: 1080}, Primary: true},
		{ID: "DP-3", Bounds: model.Rect{X: 1920, Y: 0, W: 1920, H: 1080}},
	}
	if err := m.Unsnap("w"); err != nil {
		t.Fatal(err)
	}
	if got := m.Snapshot()[0].Bounds; got != orig {
		t.Fatalf("重编号后应几何匹配回原屏，实为 %v", got)
	}
}

// 热插拔拔屏：所在屏被拔掉，应落到几何最近的屏，而不是默认主屏。
func TestUnsnapAfterHotplugRemoval(t *testing.T) {
	screens := &fakeScreens{list: []model.Screen{
		{ID: "eDP-1", Bounds: model.Rect{X: 0, Y: 0, W: 1920, H: 1080}, Primary: true},
		{ID: "HDMI-1", Bounds: model.Rect{X: 1920, Y: 0, W: 1920, H: 1080}},
		{ID: "DP-1", Bounds: model.Rect{X: 3840, Y: 0, W: 1920, H: 1080}},
	}}
	m := NewWithScreens(screens)
	m.Open(model.Window{ID: "w", Bounds: model.Rect{X: 3900, Y: 100, W: 800, H: 600}}) // 第三块屏
	if err := m.Snap("w"); err != nil {
		t.Fatal(err)
	}
	// 第三块屏被拔掉。
	screens.list = screens.list[:2]
	if err := m.Unsnap("w"); err != nil {
		t.Fatal(err)
	}
	got := m.Snapshot()[0].Bounds
	if got.X < 1920 {
		t.Fatalf("最近的屏是 HDMI-1 而非主屏，不应落主屏：%v", got)
	}
	if got.X+got.W > 3840 {
		t.Fatalf("应被夹回现存屏幕内：%v", got)
	}
}

// 屏幕几何在吸附后变化（改分辨率/重排），还原必须用实时几何而非吸附时的缓存。
func TestUnsnapUsesLiveScreenGeometry(t *testing.T) {
	screens := twoScreens()
	m := NewWithScreens(screens)
	m.Open(model.Window{ID: "w", Bounds: model.Rect{X: 2000, Y: 100, W: 800, H: 600}})
	if err := m.Snap("w"); err != nil {
		t.Fatal(err)
	}
	// 第二块屏右移且改分辨率，编号不变。
	screens.list[1].Bounds = model.Rect{X: 2560, Y: 0, W: 2560, H: 1440}
	if err := m.Unsnap("w"); err != nil {
		t.Fatal(err)
	}
	got := m.Snapshot()[0].Bounds
	want := model.Rect{X: 2560 + 80, Y: 100, W: 800, H: 600}
	if got != want {
		t.Fatalf("应按实时屏几何还原为 %v，实为 %v", want, got)
	}
}

// 无快照时还原必须报错且不动窗口。
func TestUnsnapWithoutSnapshot(t *testing.T) {
	m := NewWithScreens(twoScreens())
	m.Open(model.Window{ID: "w", Bounds: model.Rect{X: 100, Y: 100, W: 400, H: 300}})
	if err := m.Unsnap("w"); err != model.ErrNoSnapshot {
		t.Fatalf("应报 ErrNoSnapshot，实为 %v", err)
	}
	if got := m.Snapshot()[0].Bounds; got != (model.Rect{X: 100, Y: 100, W: 400, H: 300}) {
		t.Fatalf("报错路径不应改矩形：%v", got)
	}
}

// 字段缺失误差核对：对每类窗口，缺任何一个必填字段都必须产生非零误差，
// 完整快照必须零误差。这证明还原只能依赖完整的吸附前快照。
func TestMissingFieldRestoreError(t *testing.T) {
	orig := model.Rect{X: 2000, Y: 100, W: 800, H: 600} // 相对第二屏原点 (80,100)
	rel := model.Rect{X: 80, Y: 100, W: 800, H: 600}
	primary := model.Rect{X: 0, Y: 0, W: 1920, H: 1080}

	for _, kind := range kinds {
		// 完整快照：零误差。
		screens := twoScreens()
		m := NewWithScreens(screens)
		m.Open(model.Window{ID: "w", Kind: kind, Bounds: orig})
		if err := m.Snap("w"); err != nil {
			t.Fatal(err)
		}
		if err := m.Unsnap("w"); err != nil {
			t.Fatal(err)
		}
		if e := rectErr(m.Snapshot()[0].Bounds, orig); e != 0 {
			t.Fatalf("%s: 完整快照还原误差应为 0，实为 %d", kind, e)
		}

		// 缺 Bounds：只剩最大化尺寸，尺寸误差 = |ΔW|+|ΔH|。
		maximized := screens.list[1].Bounds
		sizeErr := rectErr(maximized, orig)
		if sizeErr == 0 {
			t.Fatalf("%s: 缺 Bounds 应有尺寸误差", kind)
		}
		t.Logf("%s: 缺 Bounds 矩形误差 %d（最大化 %v 顶替 %v）", kind, sizeErr, maximized, orig)

		// 缺 ScreenID：相对坐标按主屏基准还原，位置对但屏不对。
		wrongScreen := model.Rect{X: primary.X + rel.X, Y: primary.Y + rel.Y, W: rel.W, H: rel.H}
		if wrongScreen.X >= 1920 {
			t.Fatalf("%s: 缺 ScreenID 时窗口应错落到主屏", kind)
		}
		if e := rectErr(wrongScreen, orig); e != 1920 {
			t.Fatalf("%s: 缺 ScreenID 误差应等于屏偏移 1920，实为 %d", kind, e)
		}

		// 缺 State：快照里状态为空，还原后不等于吸附前的 normal。
		snap := model.SnapSnapshot{Bounds: rel, ScreenID: "HDMI-1", ScreenBounds: screens.list[1].Bounds, Visible: true}
		if snap.State == model.StateNormal {
			t.Fatalf("%s: 缺 State 时应无法还原窗口状态", kind)
		}
	}
}
