// Package table 为窗口内的数据表格提供读屏语义层。
//
// 它把“表头与数据单元格必须建立语义关联”这件事落成可执行的判定与核对：
//
//   - Grid/Header/Cell 描述带 1 基网格坐标（与 ARIA aria-rowindex/aria-colindex
//     同口径，表头行也计入行号）的表格，支持多级表头、跨列/跨行单元格、行标题；
//   - Grid.Associate 解析每个数据单元格到表头实例的关联链，MandatoryCellIDs
//     给出“必须关联表头的单元格集合”（全部数据格，含跨页重复表头下的各页数据格）；
//   - Grid.SpeakAssociated / Grid.SpeakFlat 分别产出关联版与不关联版的朗读文案，
//     关联版必带行列位置与表头链；
//   - Grid.Aria / Grid.RenderHTML 输出等价的 ARIA 属性与 HTML（th+headers/scope）；
//   - Book/Paginate 把长表切成页，每页重复同一套表头实例（ID 按页唯一、列身份 Key 不变）；
//   - Navigator/BookNavigator 提供方向键走位、按列直接跳转与表头聚焦；
//   - CheckKeyboardSpeech 核对键盘走位、系统焦点顺序与朗读三者一致
//     （焦点顺序复用 internal/accessibility.FocusOrderOK）。
//
// 实验核对台（两版对照、48% 锚点标定、关联后错列次数）在 experiment.go，
// 命令行入口在 cmd/tablesim。
package table

import (
	"fmt"
	"html"
	"sort"
	"strings"
)

// Pos 是 1 基网格坐标。第 1 行是表头带的第一行，因此单行表头下第一个数据格在第 2 行。
type Pos struct {
	Row int `json:"row"`
	Col int `json:"col"`
}

// Valid 报告坐标是否合法（1 基）。
func (p Pos) Valid() bool { return p.Row >= 1 && p.Col >= 1 }

// String 返回中文位置，例如“第2行第3列”。
func (p Pos) String() string { return fmt.Sprintf("第%d行第%d列", p.Row, p.Col) }

// HeaderScope 是表头的语义作用域，对应 <th scope>。
type HeaderScope string

const (
	// ScopeCol 列标题（th[scope=col]），包括多级表头的叶子列头。
	ScopeCol HeaderScope = "col"
	// ScopeColGroup 跨列分组标题（th[scope=colgroup]，如“2026年”覆盖 Q1..Q4）。
	ScopeColGroup HeaderScope = "colgroup"
	// ScopeRow 行标题（th[scope=row]，每行的行名，如指标名）。
	ScopeRow HeaderScope = "row"
)

// Header 是一个表头实例。跨页重复时每页生成新的 ID，但 Key/Text 保持一致，
// 这样语义上是“同一列的重复表头”，DOM/AX 树上又是各自可被引用的具体实例。
type Header struct {
	ID      string      `json:"id"`
	Key     string      `json:"key"`  // 列身份键，跨页/重复不变，如 "amount"
	Text    string      `json:"text"` // 表头可读名
	Scope   HeaderScope `json:"scope"`
	Row     int         `json:"row"`     // 起始网格行（1 基）
	Col     int         `json:"col"`     // 起始网格列（1 基）
	RowSpan int         `json:"rowSpan"` // 默认 1
	ColSpan int         `json:"colSpan"` // 默认 1
	Page    int         `json:"page"`    // 所属页号（1 基）；0 表示未分页单表
}

// NormSpan 把 <=0 的跨度归一为 1。
func normSpan(n int) int {
	if n < 1 {
		return 1
	}
	return n
}

// RowRange 返回表头覆盖的闭区间行。
func (h Header) RowRange() (int, int) {
	return h.Row, h.Row + normSpan(h.RowSpan) - 1
}

// ColRange 返回表头覆盖的闭区间列。
func (h Header) ColRange() (int, int) {
	return h.Col, h.Col + normSpan(h.ColSpan) - 1
}

// Cell 是一个数据单元格。
type Cell struct {
	ID      string `json:"id"`
	Text    string `json:"text"`
	Row     int    `json:"row"` // 起始网格行（1 基）
	Col     int    `json:"col"` // 起始网格列（1 基）
	RowSpan int    `json:"rowSpan"`
	ColSpan int    `json:"colSpan"`
	Page    int    `json:"page"`
	// Skipped 表示该格存在于网格但不在线性朗读流中（虚拟滚动/离屏未渲染）；
	// 导航仍可定位到它，关联集合仍包含它。
	Skipped bool `json:"skipped,omitempty"`
}

// RowRange / ColRange 返回单元格覆盖的闭区间。
func (c Cell) RowRange() (int, int) { return c.Row, c.Row + normSpan(c.RowSpan) - 1 }
func (c Cell) ColRange() (int, int) { return c.Col, c.Col + normSpan(c.ColSpan) - 1 }

// Grid 是一张已渲染的表格（未分页的整表，或分页后的某一页——每页自带重复表头）。
type Grid struct {
	Name       string   `json:"name"`
	Caption    string   `json:"caption"`    // 表格可读名（<caption>/aria-label）
	Cols       int      `json:"cols"`       // 叶子列数
	HeaderRows int      `json:"headerRows"` // 表头带占用行数（单行表头为 1）
	Page       int      `json:"page"`       // 页号（1 基）；0 表示整表
	TotalPages int      `json:"totalPages"` // 总页数（单表为 0 或 1）
	Headers    []Header `json:"headers"`
	Cells      []Cell   `json:"cells"`
}

// NewGrid 建一张 cols 列的空表。
func NewGrid(name, caption string, cols int) *Grid {
	if cols < 1 {
		cols = 1
	}
	return &Grid{Name: name, Caption: caption, Cols: cols, HeaderRows: 1}
}

// AddColumn 添加单行列表头（Row=1，Scope=col），返回 g 便于链式构造。
func (g *Grid) AddColumn(key, text string, col int) *Grid {
	g.Headers = append(g.Headers, Header{
		ID: fmt.Sprintf("%s-h-c%d", g.Name, col), Key: key, Text: text,
		Scope: ScopeCol, Row: 1, Col: col,
	})
	if g.HeaderRows < 1 {
		g.HeaderRows = 1
	}
	return g
}

// AddHeader 添加任意表头（多级/分组/行标题/跨页实例）。
func (g *Grid) AddHeader(h Header) *Grid {
	if h.RowSpan == 0 {
		h.RowSpan = 1
	}
	if h.ColSpan == 0 {
		h.ColSpan = 1
	}
	g.Headers = append(g.Headers, h)
	if h.Scope != ScopeRow {
		if r1, _ := h.RowRange(); r1 > g.HeaderRows {
			g.HeaderRows = r1
		}
	}
	return g
}

// AddCell 添加一个普通数据格（跨度 1）。
func (g *Grid) AddCell(id, text string, row, col int) *Grid {
	g.Cells = append(g.Cells, Cell{ID: id, Text: text, Row: row, Col: col})
	return g
}

// AddSpannedCell 添加带跨度的数据格。
func (g *Grid) AddSpannedCell(id, text string, row, col, rowSpan, colSpan int) *Grid {
	g.Cells = append(g.Cells, Cell{
		ID: id, Text: text, Row: row, Col: col, RowSpan: rowSpan, ColSpan: colSpan,
	})
	return g
}

// MaxRow 返回网格占用的最大行号（表头与数据格的跨度末端取最大）。
func (g *Grid) MaxRow() int {
	m := g.HeaderRows
	for _, h := range g.Headers {
		if _, r1 := h.RowRange(); r1 > m {
			m = r1
		}
	}
	for _, c := range g.Cells {
		if _, r1 := c.RowRange(); r1 > m {
			m = r1
		}
	}
	return m
}

// CellByID 按 ID 取数据格。
func (g *Grid) CellByID(id string) (*Cell, bool) {
	for i := range g.Cells {
		if g.Cells[i].ID == id {
			return &g.Cells[i], true
		}
	}
	return nil, false
}

// HeaderByID 按 ID 取表头实例。
func (g *Grid) HeaderByID(id string) (Header, bool) {
	for _, h := range g.Headers {
		if h.ID == id {
			return h, true
		}
	}
	return Header{}, false
}

// CellAt 返回占据网格坐标 (row,col) 的数据格（考虑跨行跨列）；无则 nil。
func (g *Grid) CellAt(row, col int) *Cell {
	for i := range g.Cells {
		c := &g.Cells[i]
		r0, r1 := c.RowRange()
		c0, c1 := c.ColRange()
		if row >= r0 && row <= r1 && col >= c0 && col <= c1 {
			return c
		}
	}
	return nil
}

// HeaderAt 返回占据坐标的表头；无则零值与 false。
func (g *Grid) HeaderAt(row, col int) (Header, bool) {
	for _, h := range g.Headers {
		r0, r1 := h.RowRange()
		c0, c1 := h.ColRange()
		if row >= r0 && row <= r1 && col >= c0 && col <= c1 {
			return h, true
		}
	}
	return Header{}, false
}

// RowMajorCells 返回按（起始行、起始列）行优先排序的数据格副本。
func (g *Grid) RowMajorCells() []Cell {
	out := append([]Cell(nil), g.Cells...)
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Row != out[j].Row {
			return out[i].Row < out[j].Row
		}
		return out[i].Col < out[j].Col
	})
	return out
}

// RowMajorIDs 返回行优先顺序的数据格 ID——这是视觉顺序，也是朗读与键盘顺序。
func (g *Grid) RowMajorIDs() []string {
	cs := g.RowMajorCells()
	ids := make([]string, 0, len(cs))
	for _, c := range cs {
		ids = append(ids, c.ID)
	}
	return ids
}

// ReadCells 返回线性朗读流中的数据格（排除 Skipped），行优先。
func (g *Grid) ReadCells() []Cell {
	var out []Cell
	for _, c := range g.RowMajorCells() {
		if !c.Skipped {
			out = append(out, c)
		}
	}
	return out
}

// Link 是一个数据单元格到表头集合的语义关联结果。
type Link struct {
	CellID      string   `json:"cellId"`
	Page        int      `json:"page"`
	Row         int      `json:"row"`
	Col         int      `json:"col"`
	HeaderIDs   []string `json:"headerIds"`   // 关联的表头实例 ID（HTML headers / aria-labelledby）
	HeaderKeys  []string `json:"headerKeys"`  // 对应的列身份键
	HeaderTexts []string `json:"headerTexts"` // 朗读用表头链（分组根 -> 叶子列头 -> 行标题）
	PrimaryKey  string   `json:"primaryKey"`  // 起始列的叶子列头 Key
	Complete    bool     `json:"complete"`    // 至少解析到一个列作用域表头
}

// Association 是整张表的关联结果。
type Association struct {
	Grid  *Grid  `json:"-"`
	Links []Link `json:"links"`
	byID  map[string]Link
}

// Link 按单元格 ID 取关联。
func (a *Association) Link(cellID string) (Link, bool) {
	l, ok := a.byID[cellID]
	return l, ok
}

// MandatoryCellIDs 返回“必须关联表头的单元格集合”：
// 表中每一个数据单元格都是集合成员（表头本身是关联目标，不在集合内）；
// 分页时由各页 Grid 分别给出，Book.MandatoryCellIDs 为跨页并集。
func (a *Association) MandatoryCellIDs() []string {
	ids := make([]string, 0, len(a.Links))
	for _, l := range a.Links {
		ids = append(ids, l.CellID)
	}
	return ids
}

// Missing 返回解析不到任何列表头的数据格 ID——这些格在当前结构下无法建立关联。
func (a *Association) Missing() []string {
	var out []string
	for _, l := range a.Links {
		if !l.Complete {
			out = append(out, l.CellID)
		}
	}
	return out
}

// Complete 报告是否每个数据格都有关联列头。
func (a *Association) Complete() bool { return len(a.Missing()) == 0 }

// Associate 解析表头-单元格语义关联。
//
// 规则（与 HTML 表格算法一致）：
//   - 对数据格覆盖的每个网格列，找表头带内占据该列的列作用域表头
//     （Scope=col/colgroup）；多级表头按行号从高到低…实际按 Row 升序排成
//     “分组根 -> 叶子列头”的链；
//   - 跨列数据格合并其覆盖各列的表头并去重（按 Row、Col 排序），
//     因此跨列格必须关联整组列头，而不是只关联第一列；
//   - 行作用域表头（Scope=row）按数据格所在行匹配，追加到链尾；
//   - 每个数据格都产出一条 Link；解析不到列头时 Complete=false。
func (g *Grid) Associate() *Association {
	a := &Association{Grid: g, byID: map[string]Link{}}
	for _, c := range g.RowMajorCells() {
		link := Link{CellID: c.ID, Page: c.Page, Row: c.Row, Col: c.Col}

		// 列作用域表头链（含跨列格覆盖的所有列）。
		var colHits []Header
		seenH := map[string]bool{}
		c0, c1 := c.ColRange()
		for cc := c0; cc <= c1; cc++ {
			for _, h := range g.Headers {
				if h.Scope == ScopeRow {
					continue
				}
				_, hc1 := h.ColRange()
				hc0 := h.Col
				if cc < hc0 || cc > hc1 {
					continue
				}
				if seenH[h.ID] {
					continue
				}
				seenH[h.ID] = true
				colHits = append(colHits, h)
			}
		}
		sort.SliceStable(colHits, func(i, j int) bool {
			if colHits[i].Row != colHits[j].Row {
				return colHits[i].Row < colHits[j].Row
			}
			return colHits[i].Col < colHits[j].Col
		})
		for _, h := range colHits {
			link.HeaderIDs = append(link.HeaderIDs, h.ID)
			link.HeaderKeys = append(link.HeaderKeys, h.Key)
			link.HeaderTexts = append(link.HeaderTexts, strings.TrimSpace(h.Text))
		}
		if len(colHits) > 0 {
			link.Complete = true
			// PrimaryKey：起始列上最深（Row 最大）的列头即叶子列头。
			var leaf *Header
			for i := range colHits {
				h := colHits[i]
				if h.Col <= c.Col && h.Col+normSpan(h.ColSpan)-1 >= c.Col {
					if leaf == nil || h.Row > leaf.Row {
						hh := h
						leaf = &hh
					}
				}
			}
			if leaf != nil {
				link.PrimaryKey = leaf.Key
			} else {
				link.PrimaryKey = colHits[len(colHits)-1].Key
			}
		}

		// 行作用域表头（th[scope=row]）按行成员关系关联：行标题通常位于
		// 首列，但它标注的是整行，因此只要行区间与本格相交即收录，
		// 不要求列区间相交（否则首列行标题无法关联同行其余列的格）。
		cr0, cr1 := c.RowRange()
		var rowHits []Header
		for _, h := range g.Headers {
			if h.Scope != ScopeRow {
				continue
			}
			hr0, hr1 := h.RowRange()
			if cr1 < hr0 || cr0 > hr1 {
				continue
			}
			rowHits = append(rowHits, h)
		}
		sort.SliceStable(rowHits, func(i, j int) bool { return rowHits[i].Col < rowHits[j].Col })
		for _, h := range rowHits {
			link.HeaderIDs = append(link.HeaderIDs, h.ID)
			link.HeaderKeys = append(link.HeaderKeys, h.Key)
			link.HeaderTexts = append(link.HeaderTexts, strings.TrimSpace(h.Text))
		}

		a.Links = append(a.Links, link)
		a.byID[c.ID] = link
	}
	return a
}

// Utterance 是一次朗读出口的结构化记录（演示与核对台共用）。
type Utterance struct {
	CellID     string   `json:"cellId"`
	Text       string   `json:"text"` // 实际播出文案
	Value      string   `json:"value"`
	Row        int      `json:"row"` // 播报的网格行
	Col        int      `json:"col"` // 播报的网格列
	Page       int      `json:"page"`
	PageCount  int      `json:"pageCount"`
	Headers    []string `json:"headers"`    // 文案携带的表头链
	Associated bool     `json:"associated"` // 是否带表头关联
}

// pagePrefix 生成分页语境前缀；未分页（Page=0）或只有一页时返回空。
func (g *Grid) pagePrefix() string {
	if g.Page > 0 && (g.TotalPages > 1 || g.Page > 1) {
		if g.TotalPages > 0 {
			return fmt.Sprintf("第%d页（共%d页），", g.Page, g.TotalPages)
		}
		return fmt.Sprintf("第%d页，", g.Page)
	}
	return ""
}

// SpeakAssociated 生成关联版朗读：分页语境 + 行列位置 + 表头链 + 单元格值。
// 这正是“表头必须与数据单元格建立语义关联”在朗读通道上的落点。
func (g *Grid) SpeakAssociated(c *Cell) Utterance {
	a := g.Associate()
	link, ok := a.Link(c.ID)
	headers := []string{}
	if ok {
		headers = append(headers, link.HeaderTexts...)
	}
	var b strings.Builder
	b.WriteString(g.pagePrefix())
	fmt.Fprintf(&b, "%s，", Pos{Row: c.Row, Col: c.Col})
	if len(headers) > 0 {
		b.WriteString(strings.Join(headers, " / "))
		b.WriteString("：")
	}
	b.WriteString(c.Text)
	return Utterance{
		CellID: c.ID, Text: b.String(), Value: c.Text,
		Row: c.Row, Col: c.Col, Page: g.Page, PageCount: g.TotalPages,
		Headers: headers, Associated: true,
	}
}

// SpeakFlat 生成不关联版朗读：只有单元格内容（题给现状“只念单元格内容”）。
func (g *Grid) SpeakFlat(c *Cell) Utterance {
	return Utterance{
		CellID: c.ID, Text: c.Text, Value: c.Text,
		Row: 0, Col: 0, Page: g.Page, PageCount: g.TotalPages,
		Headers: nil, Associated: false,
	}
}

// TableEntryAnnounce 是焦点首次落到表格上时的播报：
// 表格名 + 规模 + 当前格的完整位置/表头朗读，保证用户立刻知道“读到哪”。
func (g *Grid) TableEntryAnnounce(c *Cell) string {
	name := strings.TrimSpace(g.Caption)
	if name == "" {
		name = g.Name
	}
	var b strings.Builder
	if name != "" {
		fmt.Fprintf(&b, "表格“%s”，", name)
	}
	fmt.Fprintf(&b, "共%d列、%d行", g.Cols, g.MaxRow())
	if g.Page > 0 && g.TotalPages > 0 {
		fmt.Fprintf(&b, "，第%d页共%d页", g.Page, g.TotalPages)
	}
	b.WriteString("。当前")
	b.WriteString(g.SpeakAssociated(c).Text)
	return b.String()
}

// TableEntryAnnounceHeader 是焦点落在表头时的播报（表名/规模 + 表头行列与名称）。
func (g *Grid) TableEntryAnnounceHeader(h *Header) string {
	name := strings.TrimSpace(g.Caption)
	if name == "" {
		name = g.Name
	}
	var b strings.Builder
	if name != "" {
		fmt.Fprintf(&b, "表格“%s”，", name)
	}
	fmt.Fprintf(&b, "共%d列、%d行", g.Cols, g.MaxRow())
	if g.Page > 0 && g.TotalPages > 0 {
		fmt.Fprintf(&b, "，第%d页共%d页", g.Page, g.TotalPages)
	}
	b.WriteString("。当前焦点在表头：")
	fmt.Fprintf(&b, "%s，%s", Pos{Row: h.Row, Col: h.Col}, strings.TrimSpace(h.Text))
	return b.String()
}

// Attrs 是一组无障碍属性。
type Attrs map[string]string

// AriaModel 是表格的 ARIA 语义模型：表级行列计数、表头 id/scope、
// 每个数据格的 aria-rowindex/aria-colindex 与 aria-labelledby 关联。
type AriaModel struct {
	Role        string           `json:"role"`
	TableAttrs  Attrs            `json:"tableAttrs"`
	HeaderAttrs map[string]Attrs `json:"headerAttrs"`
	CellAttrs   map[string]Attrs `json:"cellAttrs"`
	Association []Link           `json:"association"`
}

// Aria 构建等价于关联版 HTML/ARIA 树的属性模型（导航控件用 role=grid，
// 纯数据表也可把 Role 换成 table，关联属性完全相同）。
func (g *Grid) Aria() *AriaModel {
	a := g.Associate()
	m := &AriaModel{
		Role:        "grid",
		TableAttrs:  Attrs{"aria-rowcount": fmt.Sprintf("%d", g.MaxRow()), "aria-colcount": fmt.Sprintf("%d", g.Cols)},
		HeaderAttrs: map[string]Attrs{},
		CellAttrs:   map[string]Attrs{},
		Association: a.Links,
	}
	if t := strings.TrimSpace(g.Caption); t != "" {
		m.TableAttrs["aria-label"] = t
	}
	for _, h := range g.Headers {
		at := Attrs{"id": h.ID, "role": "columnheader"}
		if h.Scope == ScopeRow {
			at["role"] = "rowheader"
		}
		at["scope"] = string(h.Scope)
		if h.RowSpan > 1 {
			at["rowspan"] = fmt.Sprintf("%d", h.RowSpan)
		}
		if h.ColSpan > 1 {
			at["colspan"] = fmt.Sprintf("%d", h.ColSpan)
		}
		m.HeaderAttrs[h.ID] = at
	}
	for _, l := range a.Links {
		c, _ := g.CellByID(l.CellID)
		at := Attrs{
			"role":          "gridcell",
			"aria-rowindex": fmt.Sprintf("%d", l.Row),
			"aria-colindex": fmt.Sprintf("%d", l.Col),
		}
		if c != nil {
			if c.RowSpan > 1 {
				at["aria-rowspan"] = fmt.Sprintf("%d", c.RowSpan)
			}
			if c.ColSpan > 1 {
				at["aria-colspan"] = fmt.Sprintf("%d", c.ColSpan)
			}
		}
		if len(l.HeaderIDs) > 0 {
			at["aria-labelledby"] = strings.Join(l.HeaderIDs, " ")
		}
		m.CellAttrs[l.CellID] = at
	}
	return m
}

// RenderHTML 把表格渲染成 HTML 片段。
//
// associated=true（交付版）：表头是带 id/scope 的 <th>，每个数据 <td> 用
// headers 引用本页重复表头实例，并带 aria-rowindex/aria-colindex；
// associated=false（现状对照版）：所有行都是无 th、无关联、无行列索引的 <td>，
// 辅助技术只能拿到一串单元格文本。
func (g *Grid) RenderHTML(associated bool) string {
	var b strings.Builder
	b.WriteString("<table")
	if associated {
		b.WriteString(` role="grid"`)
		b.WriteString(fmt.Sprintf(` aria-rowcount="%d"`, g.MaxRow()))
		b.WriteString(fmt.Sprintf(` aria-colcount="%d"`, g.Cols))
		if t := strings.TrimSpace(g.Caption); t != "" {
			b.WriteString(` aria-label="` + html.EscapeString(t) + `"`)
		}
	}
	b.WriteString(">\n")
	if t := strings.TrimSpace(g.Caption); associated && t != "" {
		b.WriteString("  <caption>" + html.EscapeString(t) + "</caption>\n")
	}

	maxRow := g.MaxRow()
	// 关联版用 thead/tbody 把表头带与数据体分开（body 内仍可有 scope=row 的行标题 th）。
	if associated {
		b.WriteString("  <thead>\n")
	}
	// 占用表：被跨度覆盖的坐标不再重复输出元素。
	occupied := map[[2]int]bool{}
	type origin struct {
		kind string // "h" / "c"
		h    *Header
		c    *Cell
	}
	origins := map[[2]int]origin{}
	for i := range g.Headers {
		h := &g.Headers[i]
		r0, r1 := h.RowRange()
		c0, c1 := h.ColRange()
		origins[[2]int{h.Row, h.Col}] = origin{kind: "h", h: h}
		for r := r0; r <= r1; r++ {
			for c := c0; c <= c1; c++ {
				if !(r == h.Row && c == h.Col) {
					occupied[[2]int{r, c}] = true
				}
			}
		}
	}
	for i := range g.Cells {
		c := &g.Cells[i]
		r0, r1 := c.RowRange()
		c0, c1 := c.ColRange()
		origins[[2]int{c.Row, c.Col}] = origin{kind: "c", c: c}
		for r := r0; r <= r1; r++ {
			for cc := c0; cc <= c1; cc++ {
				if !(r == c.Row && cc == c.Col) {
					occupied[[2]int{r, cc}] = true
				}
			}
		}
	}

	assoc := map[string]Link{}
	if associated {
		for _, l := range g.Associate().Links {
			assoc[l.CellID] = l
		}
	}

	for r := 1; r <= maxRow; r++ {
		b.WriteString("  <tr>\n")
		for c := 1; c <= g.Cols; c++ {
			if occupied[[2]int{r, c}] {
				continue
			}
			o, ok := origins[[2]int{r, c}]
			if !ok {
				// 空缺坐标（结构异常）补空 td，保证列对齐。
				b.WriteString("    <td></td>\n")
				continue
			}
			switch o.kind {
			case "h":
				h := o.h
				if !associated {
					// 不关联版连表头语义都没有：表头文字退化为普通单元格。
					fmt.Fprintf(&b, "    <td>%s</td>\n", html.EscapeString(h.Text))
					continue
				}
				fmt.Fprintf(&b, "    <th id=%q scope=%q", h.ID, string(h.Scope))
				if h.RowSpan > 1 {
					fmt.Fprintf(&b, ` rowspan="%d"`, h.RowSpan)
				}
				if h.ColSpan > 1 {
					fmt.Fprintf(&b, ` colspan="%d"`, h.ColSpan)
				}
				fmt.Fprintf(&b, ">%s</th>\n", html.EscapeString(h.Text))
			case "c":
				cl := o.c
				if !associated {
					fmt.Fprintf(&b, "    <td>%s</td>\n", html.EscapeString(cl.Text))
					continue
				}
				l := assoc[cl.ID]
				fmt.Fprintf(&b, "    <td")
				fmt.Fprintf(&b, ` aria-rowindex="%d" aria-colindex="%d"`, l.Row, l.Col)
				if cl.RowSpan > 1 {
					fmt.Fprintf(&b, ` aria-rowspan="%d"`, cl.RowSpan)
				}
				if cl.ColSpan > 1 {
					fmt.Fprintf(&b, ` aria-colspan="%d"`, cl.ColSpan)
				}
				if len(l.HeaderIDs) > 0 {
					fmt.Fprintf(&b, ` headers=%q`, strings.Join(l.HeaderIDs, " "))
					fmt.Fprintf(&b, ` aria-labelledby=%q`, strings.Join(l.HeaderIDs, " "))
				}
				fmt.Fprintf(&b, ">%s</td>\n", html.EscapeString(cl.Text))
			}
		}
		b.WriteString("  </tr>\n")
		if associated && r == g.HeaderRows {
			b.WriteString("  </thead>\n  <tbody>\n")
		}
	}
	if associated {
		b.WriteString("  </tbody>\n")
	}
	b.WriteString("</table>\n")
	return b.String()
}

// Column 是逻辑表的一个叶子列定义（跨页重复表头的模板源）。
type Column struct {
	Key   string `json:"key"`
	Title string `json:"title"`
}

// DataRow 是逻辑表的一行数据，Values 与 Columns 等长、同序。
type DataRow struct {
	ID     string   `json:"id"`
	Values []string `json:"values"`
}

// Book 是一张可分页的逻辑表：长表切页时每页重复同一套表头。
type Book struct {
	Name     string    `json:"name"`    // 用于生成稳定 ID 的 ASCII 名
	Caption  string    `json:"caption"` // 中文表名
	Columns  []Column  `json:"columns"`
	Rows     []DataRow `json:"rows"`
	PageSize int       `json:"pageSize"` // <=0 表示不分页
}

// TotalPages 返回页数。
func (b *Book) TotalPages() int {
	ps := b.PageSize
	if ps <= 0 {
		return 1
	}
	n := len(b.Rows)
	if n == 0 {
		return 1
	}
	return (n + ps - 1) / ps
}

// Pages 把逻辑表切成页；每页都是独立 Grid，带本页专属的重复表头实例
// （ID 含页号，Key/Text 与首页一致），数据格坐标为页内 1 基网格坐标。
func (b *Book) Pages() []*Grid {
	ps := b.PageSize
	if ps <= 0 {
		ps = len(b.Rows)
		if ps == 0 {
			ps = 1
		}
	}
	tp := b.TotalPages()
	var pages []*Grid
	for p := 0; p*ps < len(b.Rows); p++ {
		pageNo := p + 1
		lo := p * ps
		hi := lo + ps
		if hi > len(b.Rows) {
			hi = len(b.Rows)
		}
		g := NewGrid(b.Name, b.Caption, len(b.Columns))
		g.Page = pageNo
		g.TotalPages = tp
		for ci, col := range b.Columns {
			g.AddHeader(Header{
				ID:    fmt.Sprintf("%s-p%d-h-c%d", b.Name, pageNo, ci+1),
				Key:   col.Key,
				Text:  col.Title,
				Scope: ScopeCol,
				Row:   1,
				Col:   ci + 1,
				Page:  pageNo,
			})
		}
		for li, ri := 0, lo; ri < hi; li, ri = li+1, ri+1 {
			row := b.Rows[ri]
			for ci, val := range row.Values {
				id := fmt.Sprintf("%s-p%d-r%02d-c%d", b.Name, pageNo, ri+1, ci+1)
				g.AddCell(id, val, 2+li, ci+1)
			}
		}
		pages = append(pages, g)
	}
	if len(pages) == 0 {
		g := NewGrid(b.Name, b.Caption, len(b.Columns))
		g.Page = 1
		g.TotalPages = 1
		for ci, col := range b.Columns {
			g.AddHeader(Header{
				ID: fmt.Sprintf("%s-p1-h-c%d", b.Name, ci+1), Key: col.Key,
				Text: col.Title, Scope: ScopeCol, Row: 1, Col: ci + 1, Page: 1,
			})
		}
		pages = append(pages, g)
	}
	return pages
}

// MandatoryCellIDs 返回整本书跨所有页的必须关联单元格集合（行优先按页拼接）。
func (b *Book) MandatoryCellIDs() []string {
	var ids []string
	for _, p := range b.Pages() {
		ids = append(ids, p.Associate().MandatoryCellIDs()...)
	}
	return ids
}
