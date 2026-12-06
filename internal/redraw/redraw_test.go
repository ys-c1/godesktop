package redraw

import (
	"errors"
	"strings"
	"testing"

	"godesktop/internal/model"
)

func TestRequiredSetClosed(t *testing.T) {
	got := RequiredKinds()
	if len(got) != 8 {
		t.Fatalf("集合内事件应为 8 个，实为 %d", len(got))
	}
	seen := map[Kind]bool{}
	for _, k := range got {
		if seen[k] {
			t.Fatalf("集合内有重复事件：%s", k)
		}
		seen[k] = true
		if !RequiresRedraw(k) {
			t.Fatalf("集合内事件却被判为集合外：%s", k)
		}
		if Reason(k) == "" {
			t.Fatalf("集合内事件缺少重绘理由：%s", k)
		}
	}
	// 再取一次必须是独立副本，顺序稳定。
	again := RequiredKinds()
	for i := range got {
		if got[i] != again[i] {
			t.Fatalf("RequiredKinds 顺序不稳定：%v vs %v", got, again)
		}
	}
	again[0] = EvUnknown
	if RequiresRedraw(RequiredKinds()[0]) != true {
		t.Fatal("返回的不是副本，被外部修改污染了内部集合")
	}
}

func TestOutSetEventsNeverRedraw(t *testing.T) {
	surf := &Recorder{}
	c, err := NewController(surf)
	if err != nil {
		t.Fatal(err)
	}
	outSet := []Kind{
		EvWindowMoved, EvWindowResized, EvWindowFocused, EvWindowUnfocused,
		EvWindowExposed, EvTitleChanged, EvPointer, EvKey, EvUnknown,
	}
	for _, k := range outSet {
		if RequiresRedraw(k) {
			t.Fatalf("集合外事件被误判为必须重绘：%s", k)
		}
		redrew, err := c.Dispatch(Event{Kind: k, WindowID: "w1"})
		if err != nil || redrew {
			t.Fatalf("集合外事件 %s 不应触发重绘", k)
		}
	}
	if surf.CallCount() != 0 {
		t.Fatalf("集合外事件触发了 %d 次重绘", surf.CallCount())
	}
	s := c.Stats()
	if s.OtherEvents != len(outSet) || s.Forced != 0 {
		t.Fatalf("集合外计数不对：%+v", s)
	}
}

func TestThemeEventForcesRedrawAndDedup(t *testing.T) {
	surf := &Recorder{}
	c, _ := NewController(surf)

	redrew, err := c.Dispatch(Event{Kind: EvSystemThemeChanged, Signature: "light#accent5"})
	if err != nil || !redrew {
		t.Fatal("首次浅色主题事件必须强制重绘")
	}
	// 同签名重复通知（同帧或重复广播）应去重。
	redrew, _ = c.Dispatch(Event{Kind: EvSystemAccentChanged, Signature: "light#accent5"})
	if redrew {
		t.Fatal("同签名事件应去重，不应再重绘")
	}
	// 换签名必须重绘。
	redrew, _ = c.Dispatch(Event{Kind: EvSystemThemeChanged, Signature: "dark#accent5"})
	if !redrew {
		t.Fatal("主题签名变化后必须重绘")
	}
	// 无签名事件不去重，永远重绘。
	redrew, _ = c.Dispatch(Event{Kind: EvDpiChanged})
	if !redrew {
		t.Fatal("无签名事件不应被去重")
	}
	if surf.CallCount() != 3 {
		t.Fatalf("应只重绘 3 次，实为 %d，调用明细 %v", surf.CallCount(), surf.Calls())
	}
	s := c.Stats()
	if s.ThemeEvents != 4 || s.Deduped != 1 || s.Forced != 3 {
		t.Fatalf("统计不对：%+v", s)
	}
}

func TestForceRedrawBypassesDedup(t *testing.T) {
	surf := &Recorder{}
	c, _ := NewController(surf)
	c.Dispatch(Event{Kind: EvSystemThemeChanged, Signature: "light"})
	if c.ForceRedraw("") != 0 || c.ForceRedraw("w9") != 1 {
		t.Fatal("统一强制入口应无条件下发到自绘层")
	}
	if surf.CallCount() != 3 {
		t.Fatalf("强制入口调用未生效，明细 %v", surf.Calls())
	}
}

func TestInvalidateFlushCoalesce(t *testing.T) {
	surf := &Recorder{}
	c, _ := NewController(surf)
	c.Invalidate("light")
	c.Invalidate("light") // 同帧多次失效只应合并为一次
	if got := c.Flush(); got != 0 {
		t.Fatalf("无窗口 recorder 全量重绘应返回 0，实为 %d", got)
	}
	if surf.CallCount() != 1 {
		t.Fatalf("合并后应只重绘一次，实为 %d", surf.CallCount())
	}
	if c.Flush() != 0 {
		t.Fatal("无挂起失效时 Flush 必须是空操作")
	}
	if c.Stats().PendingFlushed != 1 {
		t.Fatal("合并触发计数不对")
	}
}

func TestNewControllerRejectsNil(t *testing.T) {
	if _, err := NewController(nil); err == nil {
		t.Fatal("空自绘层应报错")
	} else if !errors.Is(err, model.ErrBadOption) {
		t.Fatalf("应包装 ErrBadOption，实为 %v", err)
	}
}

func TestNormalize(t *testing.T) {
	cases := map[string]Kind{
		"windows:WM_THEMECHANGED":           EvSystemThemeChanged,
		"windows:wm_dpichanged":             EvDpiChanged,
		"windows:wm_move":                   EvWindowMoved,
		"linux:xdg_appearance/color-scheme": EvSystemThemeChanged,
		"linux:expose":                      EvWindowExposed,
		"darwin:apple_interface_theme":      EvSystemThemeChanged,
		"darwin:nswindow_didbecomemain":     EvWindowFocused,
		"windows:wm_unknown_note":           EvUnknown,
	}
	for raw, want := range cases {
		platform, native, ok := strings.Cut(raw, ":")
		if !ok {
			t.Fatalf("用例键格式不对：%s", raw)
		}
		if got := Normalize(platform, native); got != want {
			t.Fatalf("%s 归一化为 %s，期望 %s", raw, got, want)
		}
	}
}

func TestFuncSurface(t *testing.T) {
	got := ""
	c, err := NewController(FuncSurface(func(id string) int {
		got = id
		return 2
	}))
	if err != nil {
		t.Fatal(err)
	}
	if n := c.ForceRedraw("all"); n != 2 || got != "all" {
		t.Fatalf("FuncSurface 转发不对：n=%d id=%q", n, got)
	}
}
