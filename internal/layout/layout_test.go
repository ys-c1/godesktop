package layout

import (
	"strings"
	"testing"
)

func TestGridOrderAndPositions(t *testing.T) {
	g := Grid("panel", 3, "a", "b", "c", "d", "e", "f")
	if got := g.Order(); len(got) != 6 || got[0] != "a" || got[3] != "d" {
		t.Fatalf("行优先顺序不对：%v", got)
	}
	p, ok := g.PosOf("d")
	if !ok || p != (Position{Row: 2, Col: 1}) {
		t.Fatalf("d 应在第2行第1列，实为 %+v ok=%v", p, ok)
	}
	if p.String() != "第2行第1列" {
		t.Fatalf("位置文案不对：%s", p.String())
	}
}

func TestDiffCarriesNewPositionsAndOrder(t *testing.T) {
	// 旧：3 列，a b c / d；新：4 列，a b c d（d 从第2行第1列到第1行第4列）
	before := Grid("before", 3, "a", "b", "c", "d")
	after := Grid("after", 4, "a", "b", "c", "d")
	ch := Diff(before, after)
	if ch.Severity() != SeverityReflow {
		t.Fatalf("换列重排应判 reflow，实为 %s", ch.Severity())
	}
	var d *Move
	for i := range ch.Moves {
		if ch.Moves[i].ID == "d" {
			d = &ch.Moves[i]
		}
	}
	if d == nil {
		t.Fatal("应包含 d 的迁移")
	}
	if d.From != (Position{Row: 2, Col: 1}) || d.To != (Position{Row: 1, Col: 4}) {
		t.Fatalf("d 的新旧行列不对：%+v -> %+v", d.From, d.To)
	}
	if d.FromOrder != 3 || d.ToOrder != 3 {
		t.Fatalf("d 的序号不对：%d -> %d", d.FromOrder, d.ToOrder)
	}
	if ch.MovedCount() != 1 || ch.RowChangedCount() != 1 {
		t.Fatalf("移动/跨行计数不对：moved=%d row=%d", ch.MovedCount(), ch.RowChangedCount())
	}
	text := ch.NoticeText("moved", 5)
	if !strings.Contains(text, "d") || !strings.Contains(text, "第1行第4列") {
		t.Fatalf("通知必须带新行列，文案为：%s", text)
	}
}

func TestDiffAddRemove(t *testing.T) {
	before := Grid("b", 2, "a", "b")
	after := New("a",
		Item{ID: "a", Label: "甲", Pos: Position{Row: 1, Col: 1}},
		Item{ID: "c", Label: "丙", Pos: Position{Row: 1, Col: 2}},
	)
	ch := Diff(before, after)
	if len(ch.Added) != 1 || ch.Added[0].ID != "c" {
		t.Fatalf("新增判定不对：%+v", ch.Added)
	}
	if len(ch.Removed) != 1 || ch.Removed[0].ID != "b" {
		t.Fatalf("移除判定不对：%+v", ch.Removed)
	}
	// a 的位置没变（都在 1,1），不应产生位置迁移。
	for _, m := range ch.Moves {
		if m.ID == "a" && m.FromOrder == m.ToOrder && m.From == m.To {
			t.Fatal("未变化的 a 不应产生迁移")
		}
	}
	// 纯增删不改变共有控件顺序，严重度为 none。
	if ch.Severity() != SeverityNone {
		t.Fatalf("纯增删应判 none，实为 %s", ch.Severity())
	}
}

func TestNoticeScopes(t *testing.T) {
	before := Grid("b", 3, "a", "b", "c", "d")
	after := Grid("a", 4, "a", "b", "c", "d", "e", "f")
	ch := Diff(before, after)

	summary := ch.NoticeText("summary", 5)
	if strings.Contains(summary, "第") && strings.Contains(summary, "列") {
		t.Fatalf("summary 端点不应携带行列：%s", summary)
	}

	moved := ch.NoticeText("moved", 1)
	if !strings.Contains(moved, "第1行第4列") {
		t.Fatalf("moved 应至少给出 d 的新位置：%s", moved)
	}
	if !strings.Contains(moved, "其余") {
		t.Fatalf("超出 maxDetail 应有尾部汇总：%s", moved)
	}

	all := ch.NoticeText("all", 0)
	for _, id := range []string{"a", "b", "c", "d", "e", "f"} {
		it, _ := after.ByID(id)
		if !strings.Contains(all, it.Pos.String()) {
			t.Fatalf("all 文案应包含 %s 的位置 %s：%s", id, it.Pos, all)
		}
	}
}

func TestDiffNilLayouts(t *testing.T) {
	ch := Diff(nil, Grid("x", 1, "a"))
	if len(ch.Added) != 1 || ch.Severity() != SeverityNone {
		t.Fatalf("nil before 应只算新增：%+v severity=%s", ch, ch.Severity())
	}
	ch2 := Diff(Grid("x", 1, "a"), nil)
	if len(ch2.Removed) != 1 {
		t.Fatalf("nil after 应只算移除：%+v", ch2.Removed)
	}
}
