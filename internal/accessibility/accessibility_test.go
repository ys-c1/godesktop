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
