package accessibility

import "testing"

func TestMissingAndDuplicates(t *testing.T) {
	ls := []Label{
		{Control: "ok", Text: "确定"},
		{Control: "cancel", Text: "  "},
		{Control: "save", Text: "确定"},
	}
	miss := Missing(ls)
	if len(miss) != 1 || miss[0] != "cancel" {
		t.Fatalf("缺名判定不对：%v", miss)
	}
	dup := Duplicates(ls)
	if len(dup["确定"]) != 2 {
		t.Fatalf("重名判定不对：%v", dup)
	}
}

func TestFocusOrder(t *testing.T) {
	if !FocusOrderOK([]string{"a", "b"}, []string{"a", "b"}) {
		t.Fatal("顺序一致应通过")
	}
	if FocusOrderOK([]string{"a", "b"}, []string{"b", "a"}) {
		t.Fatal("顺序不一致应失败")
	}
}

func TestNeedsOwnRing(t *testing.T) {
	if !NeedsOwnRing(true, true) || !NeedsOwnRing(false, false) || NeedsOwnRing(false, true) {
		t.Fatal("焦点框判定不对")
	}
}

func TestRingRequired(t *testing.T) {
	// 自绘菜单项与投放区必须在集合里，这是本次问题的源头。
	for _, k := range []string{KindMenuItem, KindTrayItem, KindDropzone, KindListItem, KindGridCell} {
		if !RingRequired[k] {
			t.Fatalf("%s 必须在自绘焦点框集合里", k)
		}
	}
	if RingRequired["native-scrollview"] {
		t.Fatal("非自绘控件不应进集合")
	}
}

func TestRingStrokePx(t *testing.T) {
	// 100% 下 2 物理像素；200% 下必须放大到 4，否则高分屏看不见。
	if got := RingStrokePx(1); got != 2 {
		t.Fatalf("100%% 应为 2px，得 %v", got)
	}
	if got := RingStrokePx(2); got != 4 {
		t.Fatalf("200%% 应为 4px，得 %v", got)
	}
	if got := RingStrokePx(0.5); got != 2 {
		t.Fatalf("缩放小于 1 应按 1 处理，得 %v", got)
	}
	if !RingOK(2) || RingOK(1.5) {
		t.Fatal("最小线宽判定不对")
	}
}

func TestMisopDelta(t *testing.T) {
	// 示例：无焦点框误操作 35%，若绘框后测得 8%，差值应为 27 个百分点。
	d, err := MisopDelta(35, 8)
	if err != nil || d != 27 {
		t.Fatalf("差值应为 27，得 %v, %v", d, err)
	}
	if _, err := MisopDelta(35, 120); err == nil {
		t.Fatal("超出 0–100 应报错")
	}
}
