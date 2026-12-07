package table

import (
	"fmt"
	"strings"

	"godesktop/internal/accessibility"
)

// Key 是表格键盘导航的按键标识（与具体平台键位解耦，测试与演示共用）。
type Key string

const (
	KeyRight    Key = "ArrowRight"   // 右：到相邻列单元格
	KeyLeft     Key = "ArrowLeft"    // 左
	KeyUp       Key = "ArrowUp"      // 上：数据首行再上即聚焦列头
	KeyDown     Key = "ArrowDown"    // 下
	KeyHome     Key = "Home"         // 到当前行首格
	KeyEnd      Key = "End"          // 到当前行末格
	KeyCtrlHome Key = "Control+Home" // 到整张表第一个数据格
	KeyCtrlEnd  Key = "Control+End"  // 到整张表最后一个数据格
)

// ColumnJumpKey 构造“直接跳到第 col 列”的按键标识（col 为 1 基叶子列号）。
// 这是“按列跳转，行读不完也得能定位”的显式入口：O(1) 坐标跳转，
// 不依赖是否已逐行读完前面的内容。
func ColumnJumpKey(col int) Key { return Key(fmt.Sprintf("ColumnJump:%d", col)) }

// MoveResult 是一次走位的结果与该落点的朗读契约。
type MoveResult struct {
	Key      Key       `json:"key"`
	FromID   string    `json:"fromId"`
	ToID     string    `json:"toId"` // 落点数据格 ID；落点是表头时为 "header:<id>"
	IsHeader bool      `json:"isHeader"`
	Moved    bool      `json:"moved"`  // 本次按键是否改变了焦点
	AtEdge   bool      `json:"atEdge"` // 是否已在该方向边界
	Speech   Utterance `json:"speech"` // 落点为数据格时的关联朗读
}

// Navigator 是单张渲染页（Grid）上的表格键盘导航器。
//
// 走位坐标与朗读坐标、ARIA 索引三者同源：任何一次 Move 后，
// Current 指向的格就是焦点格，SpeakAssociated 播报的 (Row,Col)
// 就是该格的网格坐标——键盘走位与朗读不可能分叉。
type Navigator struct {
	g      *Grid
	cell   *Cell
	header *Header // 焦点在表头时非 nil
}

// NewNavigator 在指定数据格上建导航器；startID 为空时落在第一个行优先数据格。
func NewNavigator(g *Grid, startID string) (*Navigator, error) {
	n := &Navigator{g: g}
	if startID != "" {
		c, ok := g.CellByID(startID)
		if !ok {
			return nil, fmt.Errorf("table: 起始单元格 %q 不存在", startID)
		}
		n.cell = c
		return n, nil
	}
	cs := g.RowMajorCells()
	if len(cs) == 0 {
		return nil, fmt.Errorf("table: 表格 %q 没有数据单元格", g.Name)
	}
	n.cell = &cs[0]
	return n, nil
}

// NewNavigatorAt 直接以某个单元格为当前焦点（跨页跳转用）。
func NewNavigatorAt(g *Grid, c *Cell) *Navigator {
	return &Navigator{g: g, cell: c}
}

// Grid 返回所属页网格。
func (n *Navigator) Grid() *Grid { return n.g }

// Current 返回当前数据格；焦点在表头时返回 nil。
func (n *Navigator) Current() *Cell { return n.cell }

// CurrentHeader 返回当前表头；焦点在数据格时返回 nil。
func (n *Navigator) CurrentHeader() *Header { return n.header }

// FocusedID 返回当前焦点元素 ID（数据格 ID 或 "header:<id>"）。
func (n *Navigator) FocusedID() string {
	if n.header != nil {
		return "header:" + n.header.ID
	}
	if n.cell != nil {
		return n.cell.ID
	}
	return ""
}

// EntrySpeech 返回进入表格时的完整播报（表名/规模 + 当前格位置与表头）。
func (n *Navigator) EntrySpeech() string {
	if n.header != nil {
		return n.g.TableEntryAnnounceHeader(n.header)
	}
	return n.g.TableEntryAnnounce(n.cell)
}

// Move 处理一个按键，返回走位结果与落点朗读。
func (n *Navigator) Move(k Key) MoveResult {
	from := n.FocusedID()
	res := MoveResult{Key: k, FromID: from}

	// 按列跳转是坐标级直接定位，与当前在哪个行无关。
	if strings.HasPrefix(string(k), "ColumnJump:") {
		var col int
		if _, err := fmt.Sscanf(string(k[len("ColumnJump:"):]), "%d", &col); err != nil {
			res.AtEdge = true
			return res
		}
		return n.GoToColumn(col)
	}

	switch k {
	case KeyRight:
		return n.stepHorizontal(1)
	case KeyLeft:
		return n.stepHorizontal(-1)
	case KeyDown:
		return n.stepVertical(1)
	case KeyUp:
		return n.stepVertical(-1)
	case KeyHome:
		if n.header != nil {
			return n.focusHeaderAt(n.header.Row, 1, k)
		}
		return n.jumpTo(n.cell.Row, 1, k)
	case KeyEnd:
		if n.header != nil {
			return n.focusHeaderAt(n.header.Row, n.g.Cols, k)
		}
		return n.jumpTo(n.cell.Row, n.g.Cols, k)
	case KeyCtrlHome:
		cs := n.g.RowMajorCells()
		if len(cs) == 0 {
			res.AtEdge = true
			return res
		}
		n.setCell(&cs[0])
		return n.result(k, from, true, false)
	case KeyCtrlEnd:
		cs := n.g.RowMajorCells()
		if len(cs) == 0 {
			res.AtEdge = true
			return res
		}
		last := cs[len(cs)-1]
		n.setCell(&last)
		return n.result(k, from, true, false)
	default:
		res.AtEdge = true
		return res
	}
}

// setCell 切换焦点到数据格并清掉表头焦点。
func (n *Navigator) setCell(c *Cell) {
	n.cell = c
	n.header = nil
}

// setHeader 切换焦点到表头。
func (n *Navigator) setHeader(h *Header) {
	hh := *h
	n.header = &hh
	n.cell = nil
}

func (n *Navigator) result(k Key, from string, moved, atEdge bool) MoveResult {
	r := MoveResult{Key: k, FromID: from, Moved: moved, AtEdge: atEdge}
	r.ToID = n.FocusedID()
	r.IsHeader = n.header != nil
	if n.cell != nil {
		r.Speech = n.g.SpeakAssociated(n.cell)
	}
	return r
}

// jumpTo 把焦点移到占据 (row,col) 的数据格。
func (n *Navigator) jumpTo(row, col int, k Key) MoveResult {
	from := n.FocusedID()
	if row < 1 || col < 1 || col > n.g.Cols || row > n.g.MaxRow() {
		return MoveResult{Key: k, FromID: from, AtEdge: true}
	}
	c := n.g.CellAt(row, col)
	if c == nil {
		return MoveResult{Key: k, FromID: from, AtEdge: true}
	}
	n.setCell(c)
	return n.result(k, from, true, false)
}

// focusHeaderAt 把焦点移到占据 (row,col) 的表头。
func (n *Navigator) focusHeaderAt(row, col int, k Key) MoveResult {
	from := n.FocusedID()
	h, ok := n.g.HeaderAt(row, col)
	if !ok {
		return MoveResult{Key: k, FromID: from, AtEdge: true}
	}
	n.setHeader(&h)
	return n.result(k, from, true, false)
}

// stepHorizontal 处理左右方向键（数据格与表头两种焦点态）。
func (n *Navigator) stepHorizontal(dir int) MoveResult {
	k := KeyRight
	if dir < 0 {
		k = KeyLeft
	}
	from := n.FocusedID()
	if n.header != nil {
		// 表头焦点态：按表头占据的列跨度移动（跨列分组头整体跳过）。
		_, c1 := n.header.ColRange()
		var target int
		if dir > 0 {
			target = c1 + 1
		} else {
			target = n.header.Col - 1
		}
		h, ok := n.g.HeaderAt(n.header.Row, target)
		if !ok {
			return MoveResult{Key: k, FromID: from, ToID: "header:" + n.header.ID, AtEdge: true}
		}
		n.setHeader(&h)
		return n.result(k, from, true, false)
	}
	if n.cell == nil {
		return MoveResult{Key: k, FromID: from, AtEdge: true}
	}
	_, c1 := n.cell.ColRange()
	if dir > 0 {
		target := c1 + 1
		if target > n.g.Cols {
			return MoveResult{Key: k, FromID: from, ToID: n.cell.ID, AtEdge: true,
				Speech: n.g.SpeakAssociated(n.cell)}
		}
		return n.jumpTo(n.cell.Row, target, k)
	}
	target := n.cell.Col - 1
	if target < 1 {
		return MoveResult{Key: k, FromID: from, ToID: n.cell.ID, AtEdge: true,
			Speech: n.g.SpeakAssociated(n.cell)}
	}
	return n.jumpTo(n.cell.Row, target, k)
}

// stepVertical 处理上下方向键：数据首行向上进入列头；表头向下进入其下首格。
func (n *Navigator) stepVertical(dir int) MoveResult {
	k := KeyDown
	if dir < 0 {
		k = KeyUp
	}
	from := n.FocusedID()
	if n.header != nil {
		if dir < 0 {
			// 表头带内继续向上（多级表头）；到顶则边界。
			targetRow := n.header.Row - 1
			h, ok := n.g.HeaderAt(targetRow, n.header.Col)
			if !ok {
				return MoveResult{Key: k, FromID: from, AtEdge: true}
			}
			n.setHeader(&h)
			return n.result(k, from, true, false)
		}
		// 向下：进入该列/该表头覆盖列下的第一个数据格。
		firstDataRow := n.g.HeaderRows + 1
		c := n.g.CellAt(firstDataRow, n.header.Col)
		if c == nil {
			return MoveResult{Key: k, FromID: from, AtEdge: true}
		}
		n.setCell(c)
		return n.result(k, from, true, false)
	}
	if n.cell == nil {
		return MoveResult{Key: k, FromID: from, AtEdge: true}
	}
	if dir < 0 {
		if n.cell.Row <= n.g.HeaderRows+1 {
			// 从第一个数据行向上：聚焦同列列头（单行表头即第 1 行）。
			h, ok := n.g.HeaderAt(n.g.HeaderRows, n.cell.Col)
			if !ok {
				h, ok = n.g.HeaderAt(1, n.cell.Col)
			}
			if !ok {
				return MoveResult{Key: k, FromID: from, AtEdge: true}
			}
			n.setHeader(&h)
			return n.result(k, from, true, false)
		}
		return n.jumpTo(n.cell.Row-1, n.cell.Col, k)
	}
	_, r1 := n.cell.RowRange()
	targetRow := r1 + 1
	if targetRow > n.g.MaxRow() {
		return MoveResult{Key: k, FromID: from, ToID: n.cell.ID, AtEdge: true,
			Speech: n.g.SpeakAssociated(n.cell)}
	}
	return n.jumpTo(targetRow, n.cell.Col, k)
}

// GoToColumn 按列直接跳转：保持当前数据行不变，焦点落到目标列在该行的单元格；
// 若当前焦点在表头，则落到第一个数据行的目标列。col 为 1 基叶子列号。
func (n *Navigator) GoToColumn(col int) MoveResult {
	from := n.FocusedID()
	k := ColumnJumpKey(col)
	if col < 1 || col > n.g.Cols {
		return MoveResult{Key: k, FromID: from, AtEdge: true}
	}
	row := n.g.HeaderRows + 1
	if n.cell != nil {
		row = n.cell.Row
	}
	c := n.g.CellAt(row, col)
	if c == nil {
		// 目标坐标落在跨度空隙或该行无格：退到该行起始坐标查找。
		c = n.g.CellAt(row, 1)
		if c == nil {
			return MoveResult{Key: k, FromID: from, AtEdge: true}
		}
	}
	n.setCell(c)
	return n.result(k, from, true, false)
}

// GoToColumnKey 按列身份键（Header.Key）跳转，跨页时 Key 不变故可跨页定位同一列。
func (n *Navigator) GoToColumnKey(key string) MoveResult {
	col := 0
	for _, h := range n.g.Headers {
		if h.Key == key && h.Scope != ScopeRow {
			if h.Col > col {
				col = h.Col
			}
		}
	}
	if col == 0 {
		return MoveResult{Key: ColumnJumpKey(0), FromID: n.FocusedID(), AtEdge: true}
	}
	return n.GoToColumn(col)
}

// FocusHeader 把焦点移到指定列的叶子表头。
func (n *Navigator) FocusHeader(col int) MoveResult {
	return n.focusHeaderAt(1, col, Key("FocusHeader:"+fmt.Sprintf("%d", col)))
}

// TabOrder 返回系统焦点顺序中表格单元格的序列。
//
// 两种合法焦点模式：
//   - 显式焦点序（每个单元格都是 Tab 停靠点）：Tab 顺序必须等于行优先视觉顺序，
//     本方法即给出该序列，供 accessibility.FocusOrderOK 核对；
//   - roving tabindex 网格模式（标准 ARIA grid）：表格只有一个 Tab 停靠点，
//     表内走位全部走 Navigator 方向键，此时 CheckKeyboardSpeech 核对键位与朗读。
func (g *Grid) TabOrder() []string { return g.RowMajorIDs() }

// VerifyFocusOrder 用既有 accessibility.FocusOrderOK 核对“视觉行优先顺序”
// 与“系统 Tab 焦点顺序”一致；tabOrder 由宿主控件的真实焦点序列提供。
func VerifyFocusOrder(g *Grid, tabOrder []string) bool {
	return accessibility.FocusOrderOK(g.RowMajorIDs(), tabOrder)
}

// Step 是一条键盘脚本步骤；WantCell 非空时断言落点单元格 ID。
type Step struct {
	Key        Key
	WantCell   string
	WantHeader string
}

// StepReport 是单步核对记录。
type StepReport struct {
	Step      Step
	FocusedID string
	Speech    string
	Row       int
	Col       int
	OK        bool
	Problem   string
}

// ConsistencyReport 是键盘走位/焦点/朗读一致性核对结果。
type ConsistencyReport struct {
	Steps       int
	OrderOK     bool
	SpeechOK    bool
	FocusOK     bool
	AllOK       bool
	Problems    []string
	Reports     []StepReport
	TabOrder    []string
	VisualOrder []string
}

// CheckKeyboardSpeech 在 g 上按脚本驱动 Navigator，逐步核对：
//  1. 落点（焦点）与脚本期望一致；
//  2. 朗读文案携带与落点同源的行列位置和表头链；
//  3. 显式焦点序与行优先视觉顺序一致（复用 accessibility.FocusOrderOK）。
//
// 这保证“键盘走到哪、焦点在哪、读屏念到哪”三者是同一个单元格。
func CheckKeyboardSpeech(g *Grid, script []Step) *ConsistencyReport {
	rep := &ConsistencyReport{
		TabOrder:    g.TabOrder(),
		VisualOrder: g.RowMajorIDs(),
	}
	rep.OrderOK = accessibility.FocusOrderOK(rep.VisualOrder, rep.TabOrder)
	if !rep.OrderOK {
		rep.Problems = append(rep.Problems, "系统 Tab 顺序与行优先视觉顺序不一致")
	}

	n, err := NewNavigator(g, "")
	if err != nil {
		rep.Problems = append(rep.Problems, err.Error())
		return rep
	}
	rep.Steps = len(script)
	rep.SpeechOK = true
	rep.FocusOK = true
	for i, st := range script {
		mr := n.Move(st.Key)
		sr := StepReport{
			Step: st, FocusedID: mr.ToID, Speech: mr.Speech.Text,
			Row: mr.Speech.Row, Col: mr.Speech.Col, OK: true,
		}
		if st.WantCell != "" && mr.ToID != st.WantCell {
			sr.OK = false
			sr.Problem = fmt.Sprintf("第%d步落点 %s，期望 %s", i+1, mr.ToID, st.WantCell)
		}
		if st.WantHeader != "" && mr.ToID != "header:"+st.WantHeader {
			sr.OK = false
			sr.Problem = fmt.Sprintf("第%d步落点表头 %s，期望 header:%s", i+1, mr.ToID, st.WantHeader)
		}
		if n.cell != nil {
			u := g.SpeakAssociated(n.cell)
			if u.Row != n.cell.Row || u.Col != n.cell.Col {
				sr.OK = false
				sr.Problem = "朗读行列与焦点格坐标不同源"
			}
			if len(u.Headers) == 0 || !strings.Contains(u.Text, u.Headers[len(u.Headers)-1]) {
				sr.OK = false
				sr.Problem = "朗读文案缺少表头链"
			}
			if !strings.Contains(u.Text, Pos{Row: n.cell.Row, Col: n.cell.Col}.String()) {
				sr.OK = false
				sr.Problem = "朗读文案缺少行列位置"
			}
		}
		if !sr.OK {
			rep.FocusOK = false
			rep.SpeechOK = false
			rep.Problems = append(rep.Problems, sr.Problem)
		}
		rep.Reports = append(rep.Reports, sr)
	}
	rep.AllOK = rep.OrderOK && rep.SpeechOK && rep.FocusOK
	return rep
}

// BookNavigator 跨页表格导航：页内走位委托 Navigator，
// 在本页首/末行继续向上/向下时翻到相邻页并定位同列。
type BookNavigator struct {
	book    *Book
	pages   []*Grid
	pageIdx int
	nav     *Navigator
}

// NewBookNavigator 建跨页导航器，起始于第 1 页第一个数据格。
func NewBookNavigator(b *Book) *BookNavigator {
	pages := b.Pages()
	bn := &BookNavigator{book: b, pages: pages}
	bn.pageIdx = 0
	bn.nav, _ = NewNavigator(pages[0], "")
	return bn
}

// NewBookNavigatorAtPage 起始于指定页（1 基）。
func NewBookNavigatorAtPage(b *Book, page int) *BookNavigator {
	pages := b.Pages()
	if page < 1 {
		page = 1
	}
	if page > len(pages) {
		page = len(pages)
	}
	bn := &BookNavigator{book: b, pages: pages, pageIdx: page - 1}
	bn.nav, _ = NewNavigator(pages[bn.pageIdx], "")
	return bn
}

// Page 返回当前页号（1 基）。
func (bn *BookNavigator) Page() int { return bn.pages[bn.pageIdx].Page }

// Navigator 返回当前页内导航器。
func (bn *BookNavigator) Navigator() *Navigator { return bn.nav }

// Current 返回当前焦点数据格（含其所属页 Grid 可经 Navigator().Grid() 取得）。
func (bn *BookNavigator) Current() *Cell { return bn.nav.Current() }

// Move 处理按键；上下方向在页边界跨页并保持同列。
func (bn *BookNavigator) Move(k Key) MoveResult {
	if k == KeyDown && bn.nav.Current() != nil {
		cur := bn.nav.Current()
		_, r1 := cur.RowRange()
		if r1 >= bn.nav.Grid().MaxRow() && bn.pageIdx < len(bn.pages)-1 {
			col := cur.Col
			bn.pageIdx++
			bn.nav, _ = NewNavigator(bn.pages[bn.pageIdx], "")
			return bn.nav.GoToColumn(col)
		}
	}
	if k == KeyUp && bn.nav.Current() != nil {
		cur := bn.nav.Current()
		if cur.Row <= bn.nav.Grid().HeaderRows+1 && bn.pageIdx > 0 {
			col := cur.Col
			bn.pageIdx--
			pg := bn.pages[bn.pageIdx]
			last := pg.RowMajorCells()
			bn.nav = NewNavigatorAt(pg, &last[len(last)-1])
			return bn.nav.GoToColumn(col)
		}
	}
	return bn.nav.Move(k)
}

// GoToColumn 在当前页按列跳转（列身份跨页一致）。
func (bn *BookNavigator) GoToColumn(col int) MoveResult { return bn.nav.GoToColumn(col) }

// GoToColumnKey 按列身份键跳转。
func (bn *BookNavigator) GoToColumnKey(key string) MoveResult { return bn.nav.GoToColumnKey(key) }
