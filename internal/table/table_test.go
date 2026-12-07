package table

import (
	"fmt"
	"strings"
	"testing"
)

// 标准书的关键坐标（与 CanonicalBook 的构造约定一致）：
// 每页表头占网格第 1 行，页内第 li 个数据行在网格第 2+li 行。

func TestCanonicalBookMandatorySetAndRepeatedHeaders(t *testing.T) {
	b := CanonicalBook()
	if got := b.TotalPages(); got != 3 {
		t.Fatalf("12 行每页 5 应得 3 页，实为 %d", got)
	}
	pages := b.Pages()
	if len(pages) != 3 {
		t.Fatalf("页数应为 3，实为 %d", len(pages))
	}

	// 必须关联集合 = 全部数据单元格：12 行 × 5 列 = 60，跨页并集。
	ids := b.MandatoryCellIDs()
	if len(ids) != 60 {
		t.Fatalf("必须关联单元格集合应为 60 个，实为 %d", len(ids))
	}
	seen := map[string]bool{}
	for _, id := range ids {
		if seen[id] {
			t.Fatalf("必关联集合出现重复 ID：%s", id)
		}
		seen[id] = true
	}

	// 每页重复 5 个表头实例，ID 按页唯一、Key/Text 跨页一致。
	if len(pages[1].Headers) != 5 || len(pages[2].Headers) != 5 {
		t.Fatalf("每页都应重复 5 个表头，实页1=%d 页2=%d 页3=%d",
			len(pages[0].Headers), len(pages[1].Headers), len(pages[2].Headers))
	}
	for ci, col := range b.Columns {
		for pi, p := range pages {
			h := p.Headers[ci]
			if h.Key != col.Key || h.Text != col.Title {
				t.Fatalf("第%d页第%d列表头身份不一致：%+v vs %+v", pi+1, ci+1, h, col)
			}
			wantID := fmt.Sprintf("metrics-p%d-h-c%d", pi+1, ci+1)
			if h.ID != wantID {
				t.Fatalf("重复表头实例 ID 应按页唯一：want %s got %s", wantID, h.ID)
			}
		}
	}

	// 每个数据格都解析到本页重复表头，无缺失。
	for _, p := range pages {
		a := p.Associate()
		if !a.Complete() {
			t.Fatalf("第%d页存在无法关联表头的单元格：%v", p.Page, a.Missing())
		}
		for _, l := range a.Links {
			wantHeaderID := p.Headers[l.Col-1].ID
			if len(l.HeaderIDs) != 1 || l.HeaderIDs[0] != wantHeaderID {
				t.Fatalf("页%d 格 %s 应关联本页第%d列重复表头 %s，实为 %v",
					p.Page, l.CellID, l.Col, wantHeaderID, l.HeaderIDs)
			}
		}
	}

	// 核心核对点：第二页全局第 7 行（12-07）第 4 列成交额，
	// 网格坐标 (3,4)，关联的是第二页的重复表头实例 metrics-p2-h-c4。
	p2 := pages[1]
	cell, ok := p2.CellByID("metrics-p2-r07-c4")
	if !ok {
		t.Fatal("缺少核心核对格 metrics-p2-r07-c4")
	}
	link, _ := p2.Associate().Link(cell.ID)
	if link.Row != 3 || link.Col != 4 {
		t.Fatalf("核心格网格坐标应为 (3,4)，实为 (%d,%d)", link.Row, link.Col)
	}
	if len(link.HeaderIDs) != 1 || link.HeaderIDs[0] != "metrics-p2-h-c4" {
		t.Fatalf("核心格应关联第二页重复表头 metrics-p2-h-c4，实为 %v", link.HeaderIDs)
	}
	if link.PrimaryKey != "amount" || len(link.HeaderTexts) != 1 || link.HeaderTexts[0] != "成交额(元)" {
		t.Fatalf("核心格表头链错误：key=%s texts=%v", link.PrimaryKey, link.HeaderTexts)
	}
}

func TestAssociationMultiRowHeaderChain(t *testing.T) {
	g := multiHeaderGrid()
	a := g.Associate()
	// 数据格 mh-r1-c2 位于网格第 3 行第 2 列，上方是“2026年”分组头 + “Q2”叶子头。
	l, ok := a.Link("mh-r1-c2")
	if !ok {
		t.Fatal("缺少 mh-r1-c2 关联")
	}
	wantIDs := []string{"mh-year", "mh-q2"}
	if strings.Join(l.HeaderIDs, ",") != strings.Join(wantIDs, ",") {
		t.Fatalf("多级表头关联链应为 %v，实为 %v", wantIDs, l.HeaderIDs)
	}
	wantTexts := []string{"2026年", "Q2"}
	if strings.Join(l.HeaderTexts, "/") != strings.Join(wantTexts, "/") {
		t.Fatalf("朗读表头链应为 %v，实为 %v", wantTexts, l.HeaderTexts)
	}
	if l.PrimaryKey != "q2" {
		t.Fatalf("叶子列头 Key 应为 q2，实为 %s", l.PrimaryKey)
	}
	am := g.Aria()
	attrs := am.CellAttrs["mh-r1-c2"]
	if attrs["aria-rowindex"] != "3" || attrs["aria-colindex"] != "2" {
		t.Fatalf("ARIA 行列索引错误：%v", attrs)
	}
	if attrs["aria-labelledby"] != "mh-year mh-q2" {
		t.Fatalf("aria-labelledby 应同时指向两级表头：%q", attrs["aria-labelledby"])
	}
	if am.HeaderAttrs["mh-year"]["scope"] != "colgroup" {
		t.Fatalf("分组表头 scope 应为 colgroup：%v", am.HeaderAttrs["mh-year"])
	}
}

func TestColSpanCellAssociatesAllCoveredHeaders(t *testing.T) {
	g := colspanGrid()
	a := g.Associate()
	l, _ := a.Link("cs-r2-span")
	// 跨列格占据 (2,2)-(2,3)，必须同时关联“一月”(实例 colspan-h-c2) 与“二月”(colspan-h-c3)。
	if len(l.HeaderIDs) != 2 || l.HeaderIDs[0] != "colspan-h-c2" || l.HeaderIDs[1] != "colspan-h-c3" {
		t.Fatalf("跨列格必须关联覆盖的全部列表头，实为 %v", l.HeaderIDs)
	}
	if strings.Join(l.HeaderTexts, "/") != "一月/二月" {
		t.Fatalf("跨列格表头链应为 一月/二月，实为 %v", l.HeaderTexts)
	}
	if !a.Complete() {
		t.Fatalf("跨列表所有格都应完整关联，缺失 %v", a.Missing())
	}
	htmlOut := g.RenderHTML(true)
	if !strings.Contains(htmlOut, `headers="colspan-h-c2 colspan-h-c3"`) {
		t.Fatalf("关联版 HTML 中跨列格应 headers 引用两个表头实例：\n%s", htmlOut)
	}
}

func TestRowHeaderLinkedToRowCells(t *testing.T) {
	g := rowHeaderGrid()
	a := g.Associate()
	// rh-r1-c2 位于第 2 网格行第 2 列，是“访问”列（m1）的第一个数据；
	// 该行第 1 列是行标题“一月”（rh-name-1, scope=row）。
	l, _ := a.Link("rh-r1-c2")
	if l.PrimaryKey != "m1" {
		t.Fatalf("列头应为 m1(访问)，实为 %s", l.PrimaryKey)
	}
	if !containsStr(l.HeaderIDs, "rh-name-1") {
		t.Fatalf("行内数据格必须关联本行 th[scope=row]（rh-name-1 一月），实为 %v", l.HeaderIDs)
	}
	if !containsStr(l.HeaderTexts, "一月") || !containsStr(l.HeaderTexts, "访问") {
		t.Fatalf("朗读链应同时含列头“访问”与行标题“一月”，实为 %v", l.HeaderTexts)
	}
	// 第 4 列“营收”格同样关联行标题。
	l4, _ := a.Link("rh-r1-c4")
	if l4.PrimaryKey != "m3" || !containsStr(l4.HeaderIDs, "rh-name-1") {
		t.Fatalf("营收格应关联 m3 与行标题，key=%s ids=%v", l4.PrimaryKey, l4.HeaderIDs)
	}
	// 行标题自身的 ARIA role 应为 rowheader。
	if g.Aria().HeaderAttrs["rh-name-1"]["role"] != "rowheader" {
		t.Fatal("ScopeRow 表头应映射为 rowheader 角色")
	}
}

func TestSpeakContractAssociatedVsFlat(t *testing.T) {
	p2 := CanonicalBook().Pages()[1]
	cell := p2.CellAt(3, 4)
	flat := p2.SpeakFlat(cell)
	if flat.Text != "98760.5" || flat.Associated || flat.Row != 0 {
		t.Fatalf("不关联版应只念单元格内容：%+v", flat)
	}
	linked := p2.SpeakAssociated(cell)
	want := "第2页（共3页），第3行第4列，成交额(元)：98760.5"
	if linked.Text != want {
		t.Fatalf("关联版朗读文案不符：\n got %q\nwant %q", linked.Text, want)
	}
	if linked.Row != 3 || linked.Col != 4 || !linked.Associated || len(linked.Headers) != 1 {
		t.Fatalf("关联朗读元数据错误：%+v", linked)
	}
	entry := p2.TableEntryAnnounce(cell)
	if !strings.Contains(entry, "表格“窗口业务日报”") || !strings.Contains(entry, "第2页共3页") ||
		!strings.Contains(entry, "第3行第4列") || !strings.Contains(entry, "成交额(元)") {
		t.Fatalf("焦点落表播报应含表名/页/行列/表头：%s", entry)
	}
}

func TestRenderHTMLTwoVersions(t *testing.T) {
	p2 := CanonicalBook().Pages()[1]
	on := p2.RenderHTML(true)
	off := p2.RenderHTML(false)
	if !strings.Contains(on, `<th id="metrics-p2-h-c4" scope="col">成交额(元)</th>`) {
		t.Fatal("关联版必须把表头渲染为带 id/scope 的 th")
	}
	if !strings.Contains(on, `aria-rowindex="3" aria-colindex="4"`) {
		t.Fatal("关联版数据格必须带 aria-rowindex/aria-colindex")
	}
	if !strings.Contains(on, `headers="metrics-p2-h-c4"`) {
		t.Fatal("关联版数据格必须用 headers 关联重复表头实例")
	}
	if strings.Contains(off, "<th") || strings.Contains(off, "headers=") ||
		strings.Contains(off, "aria-rowindex") || strings.Contains(off, `scope=`) {
		t.Fatalf("不关联版不得出现 th/headers/aria 关联语义：\n%s", off)
	}
	if !strings.Contains(off, "<td>98760.5</td>") {
		t.Fatal("不关联版应只输出裸单元格文本")
	}
}

func TestAssociationMissingDetected(t *testing.T) {
	g := NewGrid("bare", "无表头表", 3)
	g.AddCell("x1", "1", 2, 1)
	g.AddCell("x2", "2", 2, 2)
	a := g.Associate()
	if a.Complete() {
		t.Fatal("没有任何表头时关联必须不完整")
	}
	miss := a.Missing()
	if len(miss) != 2 || !containsStr(miss, "x1") || !containsStr(miss, "x2") {
		t.Fatalf("缺失集合应为 x1,x2，实为 %v", miss)
	}
}

func TestMandatorySetIncludesSkippedCells(t *testing.T) {
	g := skipGrid()
	a := g.Associate()
	// Skipped 格仍在网格中、仍属于必须关联集合（导航到它时照样要报列）。
	if !containsStr(a.MandatoryCellIDs(), "sk-r2-c2") {
		t.Fatal("虚拟跳过格仍必须在关联集合内")
	}
	// 但线性朗读流排除它。
	if len(g.ReadCells()) != 15 {
		t.Fatalf("朗读流应为 15 格（16-1 跳过），实为 %d", len(g.ReadCells()))
	}
}

func TestNavigatorArrowsColumnJumpAndHeaderFocus(t *testing.T) {
	p1 := CanonicalBook().Pages()[0]
	n, err := NewNavigator(p1, "")
	if err != nil {
		t.Fatal(err)
	}
	if n.FocusedID() != "metrics-p1-r01-c1" {
		t.Fatalf("初始焦点应在首格，实为 %s", n.FocusedID())
	}
	if r := n.Move(KeyRight); r.ToID != "metrics-p1-r01-c2" || !r.Moved {
		t.Fatalf("右键应到 r01-c2：%+v", r)
	}
	if r := n.Move(KeyRight); r.ToID != "metrics-p1-r01-c3" {
		t.Fatalf("右键应到 r01-c3：%+v", r)
	}
	// 按列直接跳转：从当前行跳到第 5 列（转化率），不经过中间格。
	jr := n.Move(ColumnJumpKey(5))
	if jr.ToID != "metrics-p1-r01-c5" {
		t.Fatalf("列跳转应到 r01-c5，实为 %s", jr.ToID)
	}
	if n.Current().Col != 5 || !strings.Contains(jr.Speech.Text, "转化率") {
		t.Fatal("列跳转落点朗读必须带目标表头")
	}
	// 按列身份键跳转（跨页 Key 不变）。
	if r := n.GoToColumnKey("amount"); r.ToID != "metrics-p1-r01-c4" {
		t.Fatalf("按 Key 跳列应到成交额列，实为 %s", r.ToID)
	}
	// 下到第二数据行，左移到第 4 列。
	if r := n.Move(KeyDown); r.ToID != "metrics-p1-r02-c4" {
		t.Fatalf("下键应到 r02-c4，实为 %s", r.ToID)
	}
	if r := n.Move(KeyLeft); r.ToID != "metrics-p1-r02-c3" {
		t.Fatalf("左键应到 r02-c3，实为 %s", r.ToID)
	}
	// 行首/行尾。
	if r := n.Move(KeyHome); r.ToID != "metrics-p1-r02-c1" {
		t.Fatalf("Home 应到行首，实为 %s", r.ToID)
	}
	if r := n.Move(KeyEnd); r.ToID != "metrics-p1-r02-c5" {
		t.Fatalf("End 应到行尾，实为 %s", r.ToID)
	}
	// 边界：最右再右键不移动。
	r := n.Move(KeyRight)
	if r.Moved || !r.AtEdge || r.ToID != "metrics-p1-r02-c5" {
		t.Fatalf("右边界应停留并标记 AtEdge：%+v", r)
	}
	// Ctrl+End 到整表最后一格（第 5 数据行第 5 列）。
	if r := n.Move(KeyCtrlEnd); r.ToID != "metrics-p1-r05-c5" {
		t.Fatalf("Ctrl+End 应到末格 r05-c5，实为 %s", r.ToID)
	}
	// 从首数据行向上进入列头，再向下回到数据格。
	n2, _ := NewNavigator(p1, "metrics-p1-r01-c1")
	if r := n2.Move(KeyUp); r.ToID != "header:metrics-p1-h-c1" || n2.CurrentHeader() == nil {
		t.Fatalf("首行向上应聚焦列头 metrics-p1-h-c1：%+v", r)
	}
	if r := n2.Move(KeyDown); r.ToID != "metrics-p1-r01-c1" {
		t.Fatalf("从列头向下应回到首数据格，实为 %s", r.ToID)
	}
	// 非法列跳转。
	if r := n.Move(ColumnJumpKey(99)); r.Moved {
		t.Fatal("越界列跳转不应移动焦点")
	}
}

func TestBookNavigatorCrossPageKeepsColumn(t *testing.T) {
	b := CanonicalBook()
	bn := NewBookNavigator(b)
	if r := bn.GoToColumn(4); r.ToID != "metrics-p1-r01-c4" {
		t.Fatalf("首页列跳转落点错误：%s", r.ToID)
	}
	for i := 0; i < 4; i++ {
		bn.Move(KeyDown) // r01-c4 -> r02 -> r03 -> r04 -> r05-c4
	}
	if c := bn.Current(); c.ID != "metrics-p1-r05-c4" {
		t.Fatalf("跨页前应在首页末行 r05-c4，实为 %s", c.ID)
	}
	r := bn.Move(KeyDown) // 再向下翻到第 2 页同列
	if bn.Page() != 2 || r.ToID != "metrics-p2-r06-c4" {
		t.Fatalf("应翻到第2页 r06-c4，page=%d to=%s", bn.Page(), r.ToID)
	}
	if !strings.Contains(r.Speech.Text, "第2页（共3页）") || !strings.Contains(r.Speech.Text, "成交额(元)") {
		t.Fatalf("跨页落点朗读必须带新页语境与重复表头：%s", r.Speech.Text)
	}
	// 向上跨页回到首页末行同列。
	rUp := bn.Move(KeyUp)
	if bn.Page() != 1 || rUp.ToID != "metrics-p1-r05-c4" {
		t.Fatalf("向上应回到首页 r05-c4，page=%d to=%s", bn.Page(), rUp.ToID)
	}
}

func TestCheckKeyboardSpeechConsistency(t *testing.T) {
	p1 := CanonicalBook().Pages()[0]
	script := []Step{
		{Key: KeyRight, WantCell: "metrics-p1-r01-c2"},
		{Key: KeyRight, WantCell: "metrics-p1-r01-c3"},
		{Key: ColumnJumpKey(5), WantCell: "metrics-p1-r01-c5"},
		{Key: KeyDown, WantCell: "metrics-p1-r02-c5"},
		{Key: KeyLeft, WantCell: "metrics-p1-r02-c4"},
		{Key: KeyHome, WantCell: "metrics-p1-r02-c1"},
		{Key: KeyEnd, WantCell: "metrics-p1-r02-c5"},
		{Key: KeyCtrlEnd, WantCell: "metrics-p1-r05-c5"},
	}
	rep := CheckKeyboardSpeech(p1, script)
	if !rep.AllOK {
		t.Fatalf("键盘/焦点/朗读一致性脚本应全过，问题：%v", rep.Problems)
	}
	if len(rep.Reports) != len(script) {
		t.Fatalf("应记录 %d 步，实为 %d", len(script), len(rep.Reports))
	}
	for i, sr := range rep.Reports {
		if !sr.OK {
			t.Fatalf("第 %d 步不一致：%s", i+1, sr.Problem)
		}
	}
	// 系统 Tab 顺序（显式焦点序）必须等于行优先视觉顺序。
	if !VerifyFocusOrder(p1, p1.TabOrder()) {
		t.Fatal("Tab 顺序与视觉顺序一致时应通过")
	}
	swapped := append([]string(nil), p1.TabOrder()...)
	swapped[0], swapped[1] = swapped[1], swapped[0]
	if VerifyFocusOrder(p1, swapped) {
		t.Fatal("Tab 顺序被打乱时必须判为不一致")
	}
}

func TestPositionStringAndEntryAnnounce(t *testing.T) {
	if got := (Pos{Row: 2, Col: 3}).String(); got != "第2行第3列" {
		t.Fatalf("位置文案错误：%s", got)
	}
	if (Pos{}).Valid() {
		t.Fatal("零坐标不应合法")
	}
}

func containsStr(xs []string, x string) bool {
	for _, y := range xs {
		if y == x {
			return true
		}
	}
	return false
}
