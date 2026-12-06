package hotkey

import (
	"errors"
	"testing"
)

func TestParseChordCanonical(t *testing.T) {
	cases := map[string]string{
		"ctrl+shift+k":       "Ctrl+Shift+K",
		" K + ALT + CTRL ":   "Ctrl+Alt+K",
		"win+shift+s":        "Shift+Super+S",
		"cmd+space":          "Super+SPACE", // 主键统一大写
		"control+alt+del":    "Ctrl+Alt+DELETE",
		"shift+ctrl+shift+q": "Ctrl+Shift+Q", // 重复修饰只算一次
		"ctrl+shift":         "Ctrl+Shift",   // 纯修饰键组合（IME 切换）合法
	}
	for in, want := range cases {
		got, err := ParseChord(in)
		if err != nil {
			t.Fatalf("解析 %s 报错：%v", in, err)
		}
		if got.String() != want {
			t.Fatalf("%s 规范化为 %s，期望 %s", in, got.String(), want)
		}
	}
}

func TestParseChordErrors(t *testing.T) {
	for _, in := range []string{"", "   ", "Ctrl+", "+", "A+B+K", "Ctrl++K"} {
		if _, err := ParseChord(in); err == nil {
			t.Fatalf("%q 应报错", in)
		}
	}
}

func TestDetectorReserved(t *testing.T) {
	d := NewDetector("windows")
	// 事故键位：Ctrl+Space 被输入法占用，必须命中。
	e := d.CheckReserved(MustParse("Ctrl+Space"))
	if e == nil || e.Tier != TierIME {
		t.Fatalf("Ctrl+Space 应命中输入法保留位，实为 %+v", e)
	}
	// 平台隔离：macOS 的 Command+F5 不应出现在 windows 表中。
	if e := d.CheckReserved(MustParse("Command+F5")); e != nil {
		t.Fatalf("跨平台条目不应命中：%+v", e)
	}
	// 跨平台条目任何系统都命中。
	if e := d.CheckReserved(MustParse("Alt+Tab")); e == nil {
		t.Fatal("Alt+Tab 应在全平台保留")
	}
	// 顺序触发类走独立列表。
	var hasSticky bool
	for _, s := range d.SpecialReserved() {
		if s.Special == "Shift×5" {
			hasSticky = true
		}
	}
	if !hasSticky {
		t.Fatal("粘滞键顺序触发条目缺失")
	}
}

func TestMustCheckExpandsWithRegistered(t *testing.T) {
	d := NewDetector("linux")
	base := d.MustCheck(nil)
	got := d.MustCheck([]Chord{MustParse("Ctrl+Alt+G"), MustParse("Ctrl+Alt+G")})
	if len(got) != len(base)+1 {
		t.Fatalf("每注册一个全局键集合必须扩大一条：base=%d got=%d", len(base), len(got))
	}
}

// 复盘事故主路径：注册冲突键位必须被拦截并弹窗，且不调用系统回执。
func TestRegisterConflictBlocksAndAlerts(t *testing.T) {
	notify := NewMemNotifier()
	ackCalls := 0
	reg := NewRegistry(NewDetector("windows"), func(Chord) error {
		ackCalls++
		return nil
	}, notify)

	err := reg.Register("main.toggle", "主页", "Ctrl+Space")
	if !errors.Is(err, ErrConflict) {
		t.Fatalf("应返回 ErrConflict，实为 %v", err)
	}
	if ackCalls != 0 {
		t.Fatalf("冲突键位不允许调用系统注册，实际调用 %d 次", ackCalls)
	}
	modals := notify.Modals()
	if len(modals) != 1 {
		t.Fatalf("应弹一次阻断弹窗，实为 %d", len(modals))
	}
	a := modals[0]
	if a.Window != "主页" || a.Owner == "" || a.Level != AlertModal {
		t.Fatalf("弹窗内容缺失窗口或占用方：%+v", a)
	}
	if _, ok := notify.OpenBanners()["banner-1"]; ok {
		t.Fatal("确定性冲突不应升提示条")
	}
	s := reg.StatsSnapshot()
	if s.ConflictBlocked != 1 || s.RegisterTotal != 1 {
		t.Fatalf("统计不对：%+v", s)
	}
}

// 应用内互斥：两个窗口抢同一键位，第二个必须被拦。
func TestRegisterInAppConflict(t *testing.T) {
	reg := NewRegistry(NewDetector("windows"), nil, NewMemNotifier())
	if err := reg.Register("a.hot", "窗口A", "Ctrl+Alt+G"); err != nil {
		t.Fatal(err)
	}
	err := reg.Register("b.hot", "窗口B", "Ctrl+Alt+G")
	if !errors.Is(err, ErrConflict) {
		t.Fatalf("应用内冲突应拦截，实为 %v", err)
	}
}

// 回执失败：不能当成功，必须转挂起并升提示条——本次事故的根因防线。
func TestAckFailureDegradesToBannerNotSilence(t *testing.T) {
	notify := NewMemNotifier()
	reg := NewRegistry(NewDetector("windows"), func(Chord) error {
		return errors.New("ERROR_HOTKEY_ALREADY_REGISTERED")
	}, notify)

	err := reg.Register("main.snap", "主页", "Ctrl+F9")
	if err == nil {
		t.Fatal("回执失败必须把错误返回，不能吞成成功")
	}
	banners := notify.OpenBanners()
	if len(banners) != 1 {
		t.Fatalf("回执失败应升一条提示条，实为 %d", len(banners))
	}
	for _, a := range banners {
		if a.Level != AlertBanner || a.Window != "主页" {
			t.Fatalf("提示条内容不对：%+v", a)
		}
	}
	b := reg.Snapshot()
	if len(b) != 1 || b[0].Status != StatusPending {
		t.Fatalf("绑定应为挂起态：%+v", b)
	}

	// 重试仍失败：提示条保留，不重复弹。
	if n := reg.Recheck("main.snap"); n != 0 {
		t.Fatalf("系统仍占用时不应恢复，实为 %d", n)
	}
	if len(notify.OpenBanners()) != 1 {
		t.Fatal("重试失败应保留原提示条")
	}

	// 系统恢复后重试：转生效并收起提示条。
	reg.ack = func(Chord) error { return nil }
	if n := reg.Recheck("main.snap"); n != 1 {
		t.Fatalf("应恢复 1 条，实为 %d", n)
	}
	if len(notify.OpenBanners()) != 0 {
		t.Fatal("恢复后应收起提示条")
	}
	if got := reg.Snapshot()[0].Status; got != StatusActive {
		t.Fatalf("恢复后状态应为 active，实为 %s", got)
	}
}

// 换绑成功率核对：分母只算因冲突发起的换绑，回执失败不污染口径。
func TestRebindSuccessRate(t *testing.T) {
	notify := NewMemNotifier()
	fail := true
	reg := NewRegistry(NewDetector("windows"), func(Chord) error {
		if fail {
			return errors.New("busy")
		}
		return nil
	}, notify)

	// 第一个绑定先因回执失败挂起（只计 AckFailed，与换绑口径无关）。
	if err := reg.Register("main.snap", "主页", "Ctrl+F9"); err == nil {
		t.Fatal("预期回执失败")
	}

	// 场景 1：换绑到冲突键位 -> 拦截，算一次失败换绑。
	if err := reg.Rebind("main.snap", "Ctrl+Space"); !errors.Is(err, ErrConflict) {
		t.Fatalf("应拦截冲突候选，实为 %v", err)
	}
	// 场景 2：换绑到干净键位但系统仍忙 -> 回执失败，不计入换绑分母。
	if err := reg.Rebind("main.snap", "Ctrl+F10"); err == nil {
		t.Fatal("预期回执失败")
	}
	// 场景 3：系统恢复，换绑成功。
	fail = false
	if err := reg.Rebind("main.snap", "Ctrl+F11"); err != nil {
		t.Fatalf("换绑应成功：%v", err)
	}

	s := reg.StatsSnapshot()
	// 被拦截的冲突候选不进换绑分母；真实尝试 = 回执失败 1 + 成功 1。
	if s.RebindTotal != 2 || s.RebindOK != 1 || s.RebindBlocked != 1 {
		t.Fatalf("换绑统计不对：%+v", s)
	}
	if s.ConflictBlocked != 1 {
		t.Fatalf("冲突拦截应入账一次，实为 %d", s.ConflictBlocked)
	}
	if s.AckFailed != 2 {
		t.Fatalf("两次回执失败都应入账，实为 %d", s.AckFailed)
	}
	if rate := s.RebindSuccessRate(); rate != 0.5 {
		t.Fatalf("换绑成功率应为 0.5，实为 %v", rate)
	}
	if len(notify.OpenBanners()) != 0 {
		t.Fatal("成功换绑后提示条应已收起")
	}
}

func TestRebindNotFoundAndUnregister(t *testing.T) {
	reg := NewRegistry(NewDetector("windows"), nil, NewMemNotifier())
	if err := reg.Rebind("ghost", "Ctrl+K"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("不存在的绑定应 ErrNotFound，实为 %v", err)
	}
	if err := reg.Register("a", "窗口A", "Ctrl+K"); err != nil {
		t.Fatal(err)
	}
	if !reg.Unregister("a") || reg.Unregister("a") {
		t.Fatal("移除判定不对")
	}
}

func TestEmptyStatsRateSentinel(t *testing.T) {
	reg := NewRegistry(NewDetector("windows"), nil, NewMemNotifier())
	if rate := reg.StatsSnapshot().RebindSuccessRate(); rate != -1 {
		t.Fatalf("无样本应返回 -1，实为 %v", rate)
	}
}
