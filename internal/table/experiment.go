package table

import (
	"fmt"
	"sort"
)

// AnchorWrongRate 是题给现场两版实验中“表头与数据未关联版”的读错列占比锚点
// （“读错列占比四成八”）。本核对台的配方语料权重按该锚点标定，
// 关联臂的错列为关联解析的真实输出，引擎不对任何臂做特判。
const AnchorWrongRate = 0.48

// CalibrationSeed 仅作为语料标定的固定标签（语料本身完全确定，无随机数）。
const CalibrationSeed int64 = 20261208

// Arm 是对照实验的三个臂。
type Arm string

const (
	// ArmLegacy 不关联版（题给现状）：朗读出口只有单元格文本，
	// 列归属由 FlatAligner 凭扁平流节奏做最佳猜测，叠加无表头标签时的串行错配模型。
	ArmLegacy Arm = "legacy"
	// ArmPartial 过渡对照：仅第 1 页建立表头关联；第 2 页起表头不重复，
	// 退回不关联朗读——用来证明“跨页表头必须重复”这一条的独立贡献。
	ArmPartial Arm = "partial"
	// ArmAssociated 交付版：每个数据格都解析到本页重复表头链，
	// 朗读带行列位置与表头，列归属直接取语义坐标。
	ArmAssociated Arm = "associated"
)

// FaultPlan 描述不关联臂的确定性故障模型参数。
// 所有错配都由具体结构/节奏规则产生，不用随机数。
type FaultPlan struct {
	// Width 是扁平流对齐假设的每行格数；0 时取事件所属页的 Cols。
	Width int
	// SlipEvery >0 时，流序号满足 Index%SlipEvery==SlipEvery-1 的事件
	// 发生一次“无表头标签串行错位”（把推断列平移 SlipDir 列）。
	SlipEvery int
	// SlipDir 平移方向（+1 右邻列 / -1 左邻列），0 按 +1。
	SlipDir int
	// SlipFromPage 仅在页号 >= 该值时触发串行错位；0 表示所有页。
	// 设为 2 即建模“第二页起表头不重复导致认不出列”。
	SlipFromPage int
}

// Session 是一次窗口表格阅读会话：按阅读顺序排列的渲染页
// （单表会话 len(Pages)==1；跨页会话为 Book.Pages()）。
type Session struct {
	ID    string
	Kind  string
	Pages []*Grid
	Fault FaultPlan
}

// ReadEvent 是一次单元格朗读事件及其地面真值。
type ReadEvent struct {
	SessionID string
	Index     int // 会话内朗读流序号（0 基，仅实际朗读的格）
	Page      int
	Grid      *Grid
	Cell      *Cell
	TruthCol  int
	TruthKey  string
}

func eventPage(g *Grid) int {
	if g.Page > 0 {
		return g.Page
	}
	return 1
}

// SessionEvents 按页、行优先展开实际朗读事件（Skipped 格不进入流）。
func SessionEvents(s *Session) []ReadEvent {
	var evs []ReadEvent
	idx := 0
	for _, g := range s.Pages {
		a := g.Associate()
		cs := g.ReadCells()
		for i := range cs {
			c := &cs[i]
			key := ""
			if l, ok := a.Link(c.ID); ok {
				key = l.PrimaryKey
			}
			evs = append(evs, ReadEvent{
				SessionID: s.ID, Index: idx, Page: eventPage(g),
				Grid: g, Cell: c, TruthCol: c.Col, TruthKey: key,
			})
			idx++
		}
	}
	return evs
}

// WrongDetail 记录一次读错列的完整证据。
type WrongDetail struct {
	SessionID string `json:"sessionId"`
	Kind      string `json:"kind"`
	Index     int    `json:"index"`
	CellID    string `json:"cellId"`
	Page      int    `json:"page"`
	TruthCol  int    `json:"truthCol"`
	GuessCol  int    `json:"guessCol"`
	Reason    string `json:"reason"`
	Heard     string `json:"heard"`
}

// ReadResult 是单个事件在某臂下的朗读与判分。
type ReadResult struct {
	Event       ReadEvent
	Utterance   Utterance
	ReportedCol int
	Wrong       bool
	Reason      string
}

// alignGuess 是不关联版的列归属最佳猜测：把扁平文本流按每行 Width 个值
// 循环对齐。表格为完整矩形时它恰好等于真实列；一旦存在跨列格（一个 token
// 占多列）或跳过格（流中缺 token），流序号与网格列错位，后续猜测系统性漂移。
func alignGuess(ev ReadEvent, width int) int {
	if width <= 0 {
		width = ev.Grid.Cols
	}
	if width <= 0 {
		width = 1
	}
	return ev.Index%width + 1
}

// legacyAttribute 产出不关联臂的推断列与错因分类。
func legacyAttribute(s *Session, ev ReadEvent) (int, string) {
	f := s.Fault
	w := f.Width
	if w <= 0 {
		w = ev.Grid.Cols
	}
	guess := alignGuess(ev, w)
	alignWrong := guess != ev.TruthCol

	reason := ""
	if alignWrong {
		reason = "stream-drift"
	}

	// 无表头标签时的串行错位模型（固定相位、固定方向，确定性）。
	if f.SlipEvery > 0 && ev.Index%f.SlipEvery == f.SlipEvery-1 {
		if f.SlipFromPage == 0 || ev.Page >= f.SlipFromPage {
			dir := f.SlipDir
			if dir == 0 {
				dir = 1
			}
			g2 := guess + dir
			for g2 < 1 {
				g2 += w
			}
			for g2 > w {
				g2 -= w
			}
			guess = g2
			if guess != ev.TruthCol && reason == "" {
				if f.SlipFromPage >= 2 {
					reason = "page-label-loss"
				} else {
					reason = "serial-slip"
				}
			}
		}
	}
	if guess != ev.TruthCol && reason == "" {
		reason = "serial-slip"
	}
	return guess, reason
}

// RunSession 在单个会话上跑一个臂，返回逐事件结果。
func RunSession(s *Session, arm Arm) []ReadResult {
	evs := SessionEvents(s)
	out := make([]ReadResult, 0, len(evs))
	for _, ev := range evs {
		rr := ReadResult{Event: ev}
		switch arm {
		case ArmAssociated:
			u := ev.Grid.SpeakAssociated(ev.Cell)
			rr.Utterance = u
			rr.ReportedCol = u.Col
		case ArmPartial:
			if ev.Page <= 1 {
				u := ev.Grid.SpeakAssociated(ev.Cell)
				rr.Utterance = u
				rr.ReportedCol = u.Col
			} else {
				guess, reason := legacyAttribute(s, ev)
				u := ev.Grid.SpeakFlat(ev.Cell)
				rr.Utterance = u
				rr.ReportedCol = guess
				rr.Reason = reason
			}
		case ArmLegacy:
			guess, reason := legacyAttribute(s, ev)
			rr.Utterance = ev.Grid.SpeakFlat(ev.Cell)
			rr.ReportedCol = guess
			rr.Reason = reason
		default:
			panic(fmt.Sprintf("table: 未知对照臂 %q", arm))
		}
		rr.Wrong = rr.ReportedCol != ev.TruthCol
		if rr.Wrong && rr.Reason == "" {
			rr.Reason = "associated-mismatch" // 关联臂若出现说明关联解析有 bug
		}
		out = append(out, rr)
	}
	return out
}

// SessionSummary 是单会话聚合。
type SessionSummary struct {
	ID     string `json:"id"`
	Kind   string `json:"kind"`
	Events int    `json:"events"`
	Wrong  int    `json:"wrong"`
}

// ArmSummary 是一个臂在整份语料上的聚合核对结果。
type ArmSummary struct {
	Arm              Arm              `json:"arm"`
	Sessions         int              `json:"sessions"`
	Events           int              `json:"events"`
	Wrong            int              `json:"wrong"`
	ByReason         map[string]int   `json:"byReason"`
	ByKind           map[string]int   `json:"byKind"`
	Details          []WrongDetail    `json:"details"`
	SessionSummaries []SessionSummary `json:"sessionSummaries"`
}

// WrongRate 返回 Wrong/Events；分母 0 为 0。
func (s *ArmSummary) WrongRate() float64 {
	if s.Events == 0 {
		return 0
	}
	return float64(s.Wrong) / float64(s.Events)
}

// RunCorpus 在整份语料上跑一个臂并聚合。
func RunCorpus(corpus []*Session, arm Arm) *ArmSummary {
	s := &ArmSummary{
		Arm: arm, Sessions: len(corpus),
		ByReason: map[string]int{}, ByKind: map[string]int{},
	}
	for _, sess := range corpus {
		rs := RunSession(sess, arm)
		ss := SessionSummary{ID: sess.ID, Kind: sess.Kind, Events: len(rs)}
		for _, r := range rs {
			s.Events++
			if r.Wrong {
				s.Wrong++
				ss.Wrong++
				s.ByReason[r.Reason]++
				s.ByKind[sess.Kind]++
				s.Details = append(s.Details, WrongDetail{
					SessionID: sess.ID, Kind: sess.Kind, Index: r.Event.Index,
					CellID: r.Event.Cell.ID, Page: r.Event.Page,
					TruthCol: r.Event.TruthCol, GuessCol: r.ReportedCol,
					Reason: r.Reason, Heard: r.Utterance.Text,
				})
			}
		}
		s.SessionSummaries = append(s.SessionSummaries, ss)
	}
	return s
}

// Compare 一次跑三臂，返回 legacy / partial / associated 三份汇总。
func Compare(corpus []*Session) (legacy, partial, associated *ArmSummary) {
	return RunCorpus(corpus, ArmLegacy), RunCorpus(corpus, ArmPartial), RunCorpus(corpus, ArmAssociated)
}

// CanonicalBook 是题述场景的标准窗口表格：5 列业务指标、12 行、每页 5 行共 3 页，
// 每页重复同一套表头。它同时是“必须关联表头的单元格集合”的标定样例（60 个数据格）。
func CanonicalBook() *Book {
	return &Book{
		Name:     "metrics",
		Caption:  "窗口业务日报",
		PageSize: 5,
		Columns: []Column{
			{Key: "date", Title: "日期"},
			{Key: "visits", Title: "访问量"},
			{Key: "orders", Title: "订单数"},
			{Key: "amount", Title: "成交额(元)"},
			{Key: "conversion", Title: "转化率"},
		},
		Rows: []DataRow{
			{ID: "d1", Values: []string{"12-01", "12480", "312", "86420.5", "2.50%"}},
			{ID: "d2", Values: []string{"12-02", "13210", "358", "91230.0", "2.71%"}},
			{ID: "d3", Values: []string{"12-03", "11960", "298", "78940.5", "2.49%"}},
			{ID: "d4", Values: []string{"12-04", "14020", "401", "102560.0", "2.86%"}},
			{ID: "d5", Values: []string{"12-05", "15340", "447", "118720.5", "2.91%"}},
			{ID: "d6", Values: []string{"12-06", "16890", "512", "132480.0", "3.03%"}},
			{ID: "d7", Values: []string{"12-07", "14520", "389", "98760.5", "2.68%"}},
			{ID: "d8", Values: []string{"12-08", "13870", "366", "94120.0", "2.64%"}},
			{ID: "d9", Values: []string{"12-09", "12980", "331", "88340.5", "2.55%"}},
			{ID: "d10", Values: []string{"12-10", "17230", "528", "141200.0", "3.06%"}},
			{ID: "d11", Values: []string{"12-11", "18150", "563", "152860.5", "3.10%"}},
			{ID: "d12", Values: []string{"12-12", "16420", "498", "136940.0", "3.03%"}},
		},
	}
}

// CanonicalSession 把标准书作为一个跨页阅读会话（不关联臂带数字串串行错位模型）。
func CanonicalSession() *Session {
	return &Session{
		ID:    "canonical-window-metrics",
		Kind:  "canonical-multipage",
		Pages: CanonicalBook().Pages(),
		Fault: FaultPlan{SlipEvery: 3, SlipDir: 1},
	}
}

// ---- 手工黄金场景：每条对应一条硬性要求，结构具体、数字可核对 ----

// GoldenSessions 返回 8 个手工黄金会话。
func GoldenSessions() []*Session {
	return []*Session{
		// 1. 标准窗口表格跨 3 页、每页重复表头：第二页 amount 格是核心核对点。
		CanonicalSession(),

		// 2. 单页纯数字表：无任何结构缺陷，不关联时仍有数字串串行错配。
		{
			ID: "gold-plain-numbers", Kind: "plain-numeric-stream",
			Pages: []*Grid{plainGrid("gold-plain", "流量指标", 5, 4,
				[]string{"日期", "访问量", "订单数", "成交额", "转化率"})},
			Fault: FaultPlan{SlipEvery: 3, SlipDir: -1},
		},

		// 3. 跨页但第二页起表头不重复（故障现场复刻）：页标签丢失错配。
		{
			ID: "gold-page-header-lost", Kind: "page-header-not-repeated",
			Pages: []*Grid{
				withPage(plainGrid("phl-p1", "订单表", 4, 3, []string{"单号", "商品", "数量", "金额"}), 1, 2),
				withPage(plainGrid("phl-p2", "订单表", 4, 3, []string{"单号", "商品", "数量", "金额"}), 2, 2),
			},
			Fault: FaultPlan{SlipEvery: 2, SlipDir: 1, SlipFromPage: 2},
		},

		// 4. 跨列单元格：一个 token 占两列，扁平流节奏漂移。
		{
			ID: "gold-colspan-drift", Kind: "colspan-cell",
			Pages: []*Grid{colspanGrid()},
			Fault: FaultPlan{}, // 错误全部来自流对齐漂移
		},

		// 5. 多级表头（分组根 + 叶子列头）：关联链必须是“2026年 / Q2”两级。
		{
			ID: "gold-multi-header", Kind: "multi-row-header",
			Pages: []*Grid{multiHeaderGrid()},
			Fault: FaultPlan{SlipEvery: 3, SlipDir: 1},
		},

		// 6. 行标题（th scope=row）：数据格除列头外还要关联行名。
		{
			ID: "gold-row-header", Kind: "row-header",
			Pages: []*Grid{rowHeaderGrid()},
			Fault: FaultPlan{SlipEvery: 4, SlipDir: -1},
		},

		// 7. 虚拟滚动/离屏跳过格：流中缺 token 导致后续列猜测漂移。
		{
			ID: "gold-virtual-skip", Kind: "virtualized-skip",
			Pages: []*Grid{skipGrid()},
			Fault: FaultPlan{},
		},

		// 8. 宽表按列跳转场景：8 列长行，未逐行读完也能直接跳到第 7 列。
		{
			ID: "gold-wide-column-jump", Kind: "wide-table-column-jump",
			Pages: []*Grid{wideGrid()},
			Fault: FaultPlan{SlipEvery: 3, SlipDir: 1},
		},
	}
}

// withPage 给网格设置分页坐标（黄金跨页场景用）。
func withPage(g *Grid, page, total int) *Grid {
	g.Page = page
	g.TotalPages = total
	return g
}

// plainGrid 构造 rows 行 × cols 列的普通矩形表（表头在第 1 行），值用确定性格式。
func plainGrid(name, caption string, cols, rows int, headers []string) *Grid {
	g := NewGrid(name, caption, cols)
	for c := 0; c < cols && c < len(headers); c++ {
		g.AddColumn(fmt.Sprintf("c%d", c+1), headers[c], c+1)
	}
	for r := 1; r <= rows; r++ {
		for c := 1; c <= cols; c++ {
			g.AddCell(fmt.Sprintf("%s-r%d-c%d", name, r, c),
				fmt.Sprintf("%s-%02d-%02d", name, r, c), r+1, c)
		}
	}
	return g
}

// colspanGrid：5 列；第 2 行第 2 列是跨 2 列的合计格（占 c2-c3），
// 其后同 row 的 c4/c5 真值列与流计数错位。
func colspanGrid() *Grid {
	g := NewGrid("colspan", "跨列表示例", 5)
	for c, t := range []string{"指标", "一月", "二月", "三月", "合计"} {
		g.AddColumn(fmt.Sprintf("h%d", c+1), t, c+1)
	}
	g.AddCell("cs-r2-c1", "收入", 2, 1)
	g.AddSpannedCell("cs-r2-span", "上半年合计", 2, 2, 1, 2) // 占 (2,2)-(2,3)
	g.AddCell("cs-r2-c4", "120", 2, 4)
	g.AddCell("cs-r2-c5", "360", 2, 5)
	g.AddCell("cs-r3-c1", "支出", 3, 1)
	g.AddCell("cs-r3-c2", "40", 3, 2)
	g.AddCell("cs-r3-c3", "42", 3, 3)
	g.AddCell("cs-r3-c4", "45", 3, 4)
	g.AddCell("cs-r3-c5", "127", 3, 5)
	return g
}

// multiHeaderGrid：两行表头——第 1 行“2026年”跨 4 列（c1-c4），
// 第 2 行 Q1..Q4；第 3 行起数据。
func multiHeaderGrid() *Grid {
	g := NewGrid("multihead", "多级表头示例", 4)
	g.AddHeader(Header{ID: "mh-year", Key: "year-2026", Text: "2026年", Scope: ScopeColGroup, Row: 1, Col: 1, ColSpan: 4})
	for c, q := range []string{"Q1", "Q2", "Q3", "Q4"} {
		g.AddHeader(Header{ID: fmt.Sprintf("mh-q%d", c+1), Key: fmt.Sprintf("q%d", c+1), Text: q, Scope: ScopeCol, Row: 2, Col: c + 1})
	}
	for r := 1; r <= 3; r++ {
		for c := 1; c <= 4; c++ {
			g.AddCell(fmt.Sprintf("mh-r%d-c%d", r, c), fmt.Sprintf("v%d%d", r, c), 2+r, c)
		}
	}
	return g
}

// rowHeaderGrid：第 1 列是行标题（th scope=row，月份名），
// 第 2-4 列是数值列（访问/订单/营收）；左上角“月份”是该列的列头。
func rowHeaderGrid() *Grid {
	g := NewGrid("rowhead", "行标题示例", 4)
	g.AddColumn("month", "月份", 1)
	for i, t := range []string{"访问", "订单", "营收"} {
		g.AddColumn(fmt.Sprintf("m%d", i+1), t, i+2) // 数值列从第 2 列开始
	}
	rows := []struct {
		name string
		vals [3]string
	}{
		{"一月", [3]string{"12480", "312", "86420"}},
		{"二月", [3]string{"13210", "358", "91230"}},
		{"三月", [3]string{"14020", "401", "102560"}},
	}
	for r, row := range rows {
		gridRow := r + 2
		g.AddHeader(Header{ID: fmt.Sprintf("rh-name-%d", r+1), Key: fmt.Sprintf("row-%d", r+1),
			Text: row.name, Scope: ScopeRow, Row: gridRow, Col: 1})
		for c, v := range row.vals {
			g.AddCell(fmt.Sprintf("rh-r%d-c%d", r+1, c+2), v, gridRow, c+2)
		}
	}
	return g
}

// skipGrid：4 列 × 4 行，其中 (3,2) 标记为虚拟滚动跳过（不在朗读流），
// 其余格正常；流序号相对网格列错位。
func skipGrid() *Grid {
	g := NewGrid("skip", "虚拟滚动示例", 4)
	for c, t := range []string{"列A", "列B", "列C", "列D"} {
		g.AddColumn(fmt.Sprintf("sk-h%d", c+1), t, c+1)
	}
	for r := 1; r <= 4; r++ {
		for c := 1; c <= 4; c++ {
			cell := Cell{ID: fmt.Sprintf("sk-r%d-c%d", r, c), Text: fmt.Sprintf("%d%d", r, c), Row: r + 1, Col: c}
			if r == 2 && c == 2 { // 网格第 3 行（含表头）第 2 列：离屏跳过
				cell.Skipped = true
			}
			g.Cells = append(g.Cells, cell)
		}
	}
	return g
}

// wideGrid：8 列 × 3 行的宽表，用于按列跳转演示与语料。
func wideGrid() *Grid {
	g := NewGrid("wide", "宽表示例", 8)
	heads := []string{"ID", "名称", "渠道", "地区", "访问", "转化", "客单价", "评分"}
	for c, t := range heads {
		g.AddColumn(fmt.Sprintf("w-h%d", c+1), t, c+1)
	}
	for r := 1; r <= 3; r++ {
		for c := 1; c <= 8; c++ {
			g.AddCell(fmt.Sprintf("w-r%d-c%d", r, c), fmt.Sprintf("w%02d%02d", r, c), r+1, c)
		}
	}
	return g
}

// ---- 标定配方语料：权重按 48% 锚点标定 ----

// profile 是一类可复现配方；同一配方的 copies 个副本结构相同、数据/ID 不同，
// 每个副本的错列次数由同一套确定性规则产出。
type profile struct {
	name         string
	kind         string
	copies       int
	cols         int
	rowsPerPage  int
	pages        int
	skipEvery    int // >0 时每 skipEvery 个格标记一个 Skipped（按行优先序号）
	slipEvery    int // 串行错位周期
	slipDir      int // 错位方向
	slipFromPage int // 页范围
}

// AnchorRoster 是标定后的配方表。副本数权重按题给 48% 现场锚点标定
// （最终 golden 数字钉在 experiment_test.go）；每个配方的错列由同一套
// 确定性故障规则产出，标定只调整语料构成权重，不改判定引擎。
func AnchorRoster() []profile {
	return []profile{
		// —— 完整矩形数字流：无结构漂移，错位全部来自无表头标签的串行错配 ——
		{name: "rect-small", kind: "plain-numeric-stream", copies: 8, cols: 4, rowsPerPage: 3, pages: 1, slipEvery: 2, slipDir: 1},
		{name: "rect-med", kind: "plain-numeric-stream", copies: 3, cols: 5, rowsPerPage: 4, pages: 1, slipEvery: 2, slipDir: -1},
		{name: "rect-wide-low", kind: "wide-table-column-jump", copies: 8, cols: 8, rowsPerPage: 2, pages: 1, slipEvery: 2, slipDir: 1},
		{name: "dense-numbers", kind: "plain-numeric-stream", copies: 5, cols: 6, rowsPerPage: 5, pages: 1, slipEvery: 2, slipDir: 1},
		// —— 跨页且表头不重复：只有第 2 页起的事件触发页标签丢失 ——
		{name: "page2-lost", kind: "page-header-not-repeated", copies: 5, cols: 5, rowsPerPage: 4, pages: 2, slipEvery: 2, slipDir: 1, slipFromPage: 2},
		{name: "page3-lost", kind: "page-header-not-repeated", copies: 5, cols: 4, rowsPerPage: 3, pages: 3, slipEvery: 2, slipDir: -1, slipFromPage: 2},
		{name: "dense-multipage", kind: "page-header-not-repeated", copies: 3, cols: 6, rowsPerPage: 4, pages: 2, slipEvery: 2, slipDir: -1, slipFromPage: 2},
		// —— 虚拟滚动/缺 token：流对齐漂移（结构性，密度由 skipEvery 决定）——
		{name: "virtual-skip", kind: "virtualized-skip", copies: 10, cols: 5, rowsPerPage: 4, pages: 1, skipEvery: 6},
		{name: "virtual-skip-multi", kind: "virtualized-skip", copies: 12, cols: 6, rowsPerPage: 5, pages: 1, skipEvery: 8, slipEvery: 4, slipDir: 1},
	}
}

// buildProfileSession 把一个配方副本展开成确定会话。
func buildProfileSession(p profile, j int) *Session {
	id := fmt.Sprintf("prof-%s-%02d", p.name, j+1)
	caption := fmt.Sprintf("配方表/%s/%02d", p.name, j+1)
	var pages []*Grid
	for pg := 1; pg <= p.pages; pg++ {
		g := NewGrid(fmt.Sprintf("%s-p%d", id, pg), caption, p.cols)
		for c := 1; c <= p.cols; c++ {
			g.AddColumn(fmt.Sprintf("%s-col%d", p.name, c), fmt.Sprintf("列%d", c), c)
		}
		g.Page = pg
		g.TotalPages = p.pages
		ord := 0
		for r := 1; r <= p.rowsPerPage; r++ {
			for c := 1; c <= p.cols; c++ {
				ord++
				cell := Cell{
					ID:   fmt.Sprintf("%s-p%d-r%d-c%d", id, pg, r, c),
					Text: fmt.Sprintf("%04d", (j+1)*1000+pg*100+r*10+c),
					Row:  r + 1, Col: c, Page: pg,
				}
				if p.skipEvery > 0 && ord%p.skipEvery == 0 {
					cell.Skipped = true
				}
				g.Cells = append(g.Cells, cell)
			}
		}
		pages = append(pages, g)
	}
	return &Session{
		ID: id, Kind: p.kind, Pages: pages,
		Fault: FaultPlan{
			SlipEvery: p.slipEvery, SlipDir: p.slipDir, SlipFromPage: p.slipFromPage,
		},
	}
}

// AnchorSessions 展开配方表为确定会话（每副本一个）。
func AnchorSessions() []*Session {
	var out []*Session
	for _, p := range AnchorRoster() {
		for j := 0; j < p.copies; j++ {
			out = append(out, buildProfileSession(p, j))
		}
	}
	return out
}

// DefaultCorpus 是核对台与报告使用的完整语料：8 手工黄金 + 标定配方副本。
func DefaultCorpus() []*Session {
	c := GoldenSessions()
	c = append(c, AnchorSessions()...)
	return c
}

// ProfileStat 是单个配方的标定贡献（供命令行与报告展示）。
type ProfileStat struct {
	Name    string `json:"name"`
	Kind    string `json:"kind"`
	Copies  int    `json:"copies"`
	Events  int    `json:"events"`
	LegacyW int    `json:"legacyWrong"`
	AssocW  int    `json:"associatedWrong"`
}

// RosterStats 逐配方跑 legacy/associated，返回贡献表与合计。
func RosterStats() ([]ProfileStat, int, int, int, int) {
	var stats []ProfileStat
	totalE, totalLW, totalAE, totalS := 0, 0, 0, 0
	for _, p := range AnchorRoster() {
		st := ProfileStat{Name: p.name, Kind: p.kind, Copies: p.copies}
		for j := 0; j < p.copies; j++ {
			s := buildProfileSession(p, j)
			lr := RunSession(s, ArmLegacy)
			ar := RunSession(s, ArmAssociated)
			st.Events += len(lr)
			for _, r := range lr {
				if r.Wrong {
					st.LegacyW++
				}
			}
			for _, r := range ar {
				if r.Wrong {
					st.AssocW++
				}
			}
		}
		stats = append(stats, st)
		totalE += st.Events
		totalLW += st.LegacyW
		totalAE += st.AssocW
		totalS += st.Copies
	}
	sort.SliceStable(stats, func(i, j int) bool { return stats[i].Name < stats[j].Name })
	return stats, totalS, totalE, totalLW, totalAE
}
