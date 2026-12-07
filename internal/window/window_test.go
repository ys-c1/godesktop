package window

import (
	"testing"

	"godesktop/internal/accessibility"
	"godesktop/internal/model"
)

func TestFocusBroadcastsWindowEvent(t *testing.T) {
	m := New(model.Rect{W: 1920, H: 1080})
	rec := &accessibility.Recorder{}
	m.SetAccessibilitySink(rec)

	m.Open(model.Window{ID: "main", Title: "主页"})
	m.Open(model.Window{ID: "prefs", Title: "设置"})
	if _, err := m.Focus("main"); err != nil {
		t.Fatal(err)
	}
	if m.Top() != "main" {
		t.Fatal("聚焦后应置顶")
	}
	last, ok := rec.Last()
	if !ok {
		t.Fatal("窗口聚焦必须广播事件，否则读屏停留在旧窗口")
	}
	if last.Role != accessibility.RoleWindow || last.Control != "main" || last.Name != "主页" {
		t.Fatalf("窗口焦点事件内容不对：%+v", last)
	}

	// 聚焦不存在的窗口：不广播、返回错误。
	if _, err := m.Focus("ghost"); err == nil {
		t.Fatal("不存在的窗口应报错")
	}
	if n := rec.Len(); n != 1 {
		t.Fatalf("失败的聚焦不应产生事件，实为 %d 条", n)
	}
}

func TestFocusSilentWithoutSink(t *testing.T) {
	m := New(model.Rect{W: 1920, H: 1080})
	m.Open(model.Window{ID: "main", Title: "主页"})
	if _, err := m.Focus("main"); err != nil {
		t.Fatal(err)
	}
	// 默认无 sink，既有行为不变，不产生事件。
	if m.Top() != "main" {
		t.Fatal("默认行为应保持不变")
	}
}
