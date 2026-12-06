package topmost_test

import (
	"math"
	"testing"

	"godesktop/internal/model"
	"godesktop/internal/topmost"
	"godesktop/internal/window"
)

// fullscreen 是整块屏幕，独占与无边框全屏都铺满它。
var fullscreen = model.Rect{X: 0, Y: 0, W: 1920, H: 1080}

func newManager(t *testing.T) (*topmost.Manager, *window.Manager) {
	t.Helper()
	wm := window.New(model.Rect{X: 0, Y: 0, W: 1920, H: 1080})
	m, err := topmost.New(wm)
	if err != nil {
		t.Fatalf("建置顶管理器失败：%v", err)
	}
	return m, wm
}

func pinOpen(t *testing.T, m *topmost.Manager, wm *window.Manager, id string, r model.Rect) {
	t.Helper()
	wm.Open(model.Window{ID: id, Bounds: r})
	m.Pin(id)
}

func near(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

// stubFinder 直接给一组窗口，能构造窗口栈里造不出的隐藏窗口。
type stubFinder map[string]model.Window

func (s stubFinder) Get(id string) (model.Window, bool) {
	w, ok := s[id]
	return w, ok
}

func assertSet(t *testing.T, got []string, want ...string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("集合不一致，got=%v want=%v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("集合第 %d 项不一致，got=%v want=%v", i, got, want)
		}
	}
}

// TestRound1ExclusiveBaseline 第一轮：独占全屏，不让位基线，被挡占比四成。
func TestRound1ExclusiveBaseline(t *testing.T) {
	m, wm := newManager(t)
	// 置顶窗口占屏幕 40% 面积，模拟 A/B 里的“不让位”版本。
	pinOpen(t, m, wm, "callout", model.Rect{X: 0, Y: 0, W: 1920, H: 432})

	if err := m.OnForeground(topmost.ExclusiveFullscreen, fullscreen); err != nil {
		t.Fatal(err)
	}
	assertSet(t, m.MustYield(topmost.ExclusiveFullscreen), "callout")

	w, _ := wm.Get("callout")
	occ := topmost.Occlusion(fullscreen, []model.Rect{w.Bounds})
	if !near(occ, 0.4) {
		t.Fatalf("独占全屏不让位被挡占比应为 0.4，实为 %.4f", occ)
	}
	st := m.Stats(topmost.ExclusiveFullscreen)
	if !near(st.MaxOcclusion, 0.4) || st.Entries != 1 {
		t.Fatalf("独占全屏统计不对：%+v", st)
	}
}

// TestRound2BorderlessBaseline 第二轮：无边框全屏，不让位基线，被挡占比半成（5%）。
func TestRound2BorderlessBaseline(t *testing.T) {
	m, wm := newManager(t)
	// 无边框窗口仍走桌面合成器，置顶窗只在边缘露出，占 5% 面积。
	pinOpen(t, m, wm, "callout", model.Rect{X: 0, Y: 0, W: 960, H: 108})

	if err := m.OnForeground(topmost.BorderlessFullscreen, fullscreen); err != nil {
		t.Fatal(err)
	}
	assertSet(t, m.MustYield(topmost.BorderlessFullscreen), "callout")

	w, _ := wm.Get("callout")
	occ := topmost.Occlusion(fullscreen, []model.Rect{w.Bounds})
	if !near(occ, 0.05) {
		t.Fatalf("无边框全屏不让位被挡占比应为 0.05，实为 %.4f", occ)
	}
	st := m.Stats(topmost.BorderlessFullscreen)
	if !near(st.MaxOcclusion, 0.05) || st.Entries != 1 {
		t.Fatalf("无边框全屏统计不对：%+v", st)
	}
}

// TestRound3TemporaryYield 第三轮：临时让位版本，两种全屏各跑一遍并核对恢复。
func TestRound3TemporaryYield(t *testing.T) {
	t.Run("独占全屏_让位与自动恢复", func(t *testing.T) {
		m, wm := newManager(t)
		pinOpen(t, m, wm, "main", model.Rect{X: 100, Y: 100, W: 400, H: 300})
		pinOpen(t, m, wm, "hud", model.Rect{X: 1500, Y: 900, W: 360, H: 160})
		pinOpen(t, m, wm, "notes", model.Rect{X: 700, Y: 400, W: 500, H: 280})

		assertSet(t, m.MustYield(topmost.ExclusiveFullscreen), "hud", "main", "notes")

		if err := m.OnForeground(topmost.ExclusiveFullscreen, fullscreen); err != nil {
			t.Fatal(err)
		}
		// 让位期间三个置顶窗口全部临时失效，遮挡归零。
		for _, id := range []string{"main", "hud", "notes"} {
			if m.EffectiveTopmost(id) {
				t.Fatalf("全屏期间 %s 应已临时让位", id)
			}
		}
		assertSet(t, m.Yielded(), "hud", "main", "notes")

		// 恢复前关闭一个窗口，制造一次恢复失败（用户无需再点）。
		if err := wm.Close("notes"); err != nil {
			t.Fatal(err)
		}
		if !m.OnExit() {
			t.Fatal("退出全屏应完成恢复流程")
		}
		for _, id := range []string{"main", "hud"} {
			if !m.EffectiveTopmost(id) {
				t.Fatalf("退出全屏后 %s 应自动恢复置顶", id)
			}
		}
		st := m.Stats(topmost.ExclusiveFullscreen)
		if st.Entries != 1 || st.Yielded != 1 || st.YieldedWindows != 3 {
			t.Fatalf("独占让位计数不对：%+v", st)
		}
		if st.RecoveredWindows != 2 || st.RecoverFailures != 1 {
			t.Fatalf("独占恢复核对失败，应恢复 2 个、失败 1 次：%+v", st)
		}
		if m.RestoreFailures() != 1 {
			t.Fatalf("累计恢复失败应为 1，实为 %d", m.RestoreFailures())
		}
	})

	t.Run("无边框全屏_让位与自动恢复", func(t *testing.T) {
		m, wm := newManager(t)
		pinOpen(t, m, wm, "main", model.Rect{X: 100, Y: 100, W: 400, H: 300})
		pinOpen(t, m, wm, "hud", model.Rect{X: 1500, Y: 900, W: 360, H: 160})

		if err := m.OnForeground(topmost.BorderlessFullscreen, fullscreen); err != nil {
			t.Fatal(err)
		}
		if m.EffectiveTopmost("main") || m.EffectiveTopmost("hud") {
			t.Fatal("无边框全屏期间也应临时让位")
		}
		if !m.OnExit() {
			t.Fatal("退出全屏应完成恢复流程")
		}
		if !m.EffectiveTopmost("main") || !m.EffectiveTopmost("hud") {
			t.Fatal("退出无边框全屏后应自动恢复置顶")
		}
		st := m.Stats(topmost.BorderlessFullscreen)
		if st.Entries != 1 || st.YieldedWindows != 2 || st.RecoveredWindows != 2 || st.RecoverFailures != 0 {
			t.Fatalf("无边框恢复核对失败：%+v", st)
		}
		if m.RestoreFailures() != 0 {
			t.Fatalf("无边框轮不应有恢复失败，实为 %d", m.RestoreFailures())
		}
	})

	t.Run("两种全屏记账分开", func(t *testing.T) {
		m, wm := newManager(t)
		pinOpen(t, m, wm, "main", model.Rect{X: 0, Y: 0, W: 960, H: 108})

		_ = m.OnForeground(topmost.ExclusiveFullscreen, fullscreen)
		m.OnExit()
		_ = m.OnForeground(topmost.BorderlessFullscreen, fullscreen)
		m.OnExit()

		ex := m.Stats(topmost.ExclusiveFullscreen)
		bord := m.Stats(topmost.BorderlessFullscreen)
		if ex.Entries != 1 || bord.Entries != 1 {
			t.Fatalf("两种全屏应各记一次：ex=%+v borderless=%+v", ex, bord)
		}
		if !near(ex.MaxOcclusion, 0.05) || !near(bord.MaxOcclusion, 0.05) {
			t.Fatalf("两种全屏的让位前遮挡都应留痕：ex=%.4f borderless=%.4f", ex.MaxOcclusion, bord.MaxOcclusion)
		}
	})
}

// TestWindowedDoesNotYield 普通窗口化与置顶不互斥，不触发让位。
func TestWindowedDoesNotYield(t *testing.T) {
	m, wm := newManager(t)
	pinOpen(t, m, wm, "main", model.Rect{X: 100, Y: 100, W: 400, H: 300})

	if got := m.MustYield(topmost.Windowed); got != nil {
		t.Fatalf("普通窗口化不应有让位集合，got=%v", got)
	}
	if err := m.OnForeground(topmost.Windowed, model.Rect{X: 0, Y: 0, W: 800, H: 600}); err != nil {
		t.Fatal(err)
	}
	if m.Active() {
		t.Fatal("普通窗口化不应进入让位会话")
	}
	if !m.EffectiveTopmost("main") {
		t.Fatal("普通窗口化下置顶应保持生效")
	}
	if m.OnExit() {
		t.Fatal("没有全屏会话时退出应返回 false")
	}
}

// TestYieldLifecycleGuards 覆盖幂等、取消置顶、不可见窗口与非法参数。
func TestYieldLifecycleGuards(t *testing.T) {
	t.Run("同模式重复上报幂等", func(t *testing.T) {
		m, wm := newManager(t)
		pinOpen(t, m, wm, "main", model.Rect{X: 0, Y: 0, W: 100, H: 100})
		_ = m.OnForeground(topmost.ExclusiveFullscreen, fullscreen)
		_ = m.OnForeground(topmost.ExclusiveFullscreen, fullscreen)
		if got := m.Stats(topmost.ExclusiveFullscreen).Entries; got != 1 {
			t.Fatalf("重复上报不应重复计数，Entries=%d", got)
		}
	})

	t.Run("全屏中取消置顶后不再恢复", func(t *testing.T) {
		m, wm := newManager(t)
		pinOpen(t, m, wm, "main", model.Rect{X: 0, Y: 0, W: 100, H: 100})
		_ = m.OnForeground(topmost.ExclusiveFullscreen, fullscreen)
		m.Unpin("main")
		m.OnExit()
		if m.EffectiveTopmost("main") {
			t.Fatal("用户已取消置顶，退出全屏不应替他恢复")
		}
		// 未在 sticky 中也不算恢复失败：是用户主动取消，不是恢复动作失败。
		if m.RestoreFailures() != 0 {
			t.Fatalf("主动取消置顶不应计恢复失败，实为 %d", m.RestoreFailures())
		}
	})

	t.Run("不可见窗口不纳入让位", func(t *testing.T) {
		finder := stubFinder{
			"hidden": {ID: "hidden", Visible: false, Bounds: model.Rect{X: 0, Y: 0, W: 100, H: 100}},
		}
		m, err := topmost.New(finder)
		if err != nil {
			t.Fatal(err)
		}
		m.Pin("hidden")
		assertSet(t, m.MustYield(topmost.ExclusiveFullscreen))
		_ = m.OnForeground(topmost.ExclusiveFullscreen, fullscreen)
		if len(m.Yielded()) != 0 || m.Stats(topmost.ExclusiveFullscreen).Yielded != 0 {
			t.Fatal("不可见窗口不应触发让位")
		}
	})

	t.Run("全屏期间窗口消失算一次恢复失败", func(t *testing.T) {
		finder := stubFinder{
			"main": {ID: "main", Visible: true, Bounds: model.Rect{X: 0, Y: 0, W: 100, H: 100}},
		}
		m, err := topmost.New(finder)
		if err != nil {
			t.Fatal(err)
		}
		m.Pin("main")
		_ = m.OnForeground(topmost.ExclusiveFullscreen, fullscreen)
		delete(finder, "main") // 全屏期间窗口被关闭
		m.OnExit()
		if m.RestoreFailures() != 1 {
			t.Fatalf("窗口消失应计 1 次恢复失败，实为 %d", m.RestoreFailures())
		}
	})

	t.Run("非法模式被拒", func(t *testing.T) {
		m, _ := newManager(t)
		if err := m.OnForeground(topmost.Mode(99), fullscreen); err == nil {
			t.Fatal("非法模式应返回错误")
		}
		if _, err := topmost.New(nil); err == nil {
			t.Fatal("finder 为空应返回错误")
		}
	})
}

// TestOcclusionUnion 多个置顶窗重叠部分只计一次，并集占比才是真实遮挡。
func TestOcclusionUnion(t *testing.T) {
	// 两个窗口各占 25%，重叠区 480*270 占 6.25%，并集应为 43.75% 而不是 50%。
	windows := []model.Rect{
		{X: 0, Y: 0, W: 960, H: 540},     // 960*540 / 2073600 = 0.25
		{X: 480, Y: 270, W: 960, H: 540}, // 同上，重叠区占 0.0625
	}
	got := topmost.Occlusion(fullscreen, windows)
	// 0.25 + 0.25 - 0.0625 = 0.4375
	if !near(got, 0.4375) {
		t.Fatalf("重叠窗口应按并集计遮挡，got=%.4f", got)
	}
	if got := topmost.Occlusion(model.Rect{}, windows); got != 0 {
		t.Fatalf("目标面积为 0 应返回 0，got=%.4f", got)
	}
	if got := topmost.Occlusion(fullscreen, nil); got != 0 {
		t.Fatalf("无窗口应返回 0，got=%.4f", got)
	}
}
