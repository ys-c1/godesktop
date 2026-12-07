// Package layout 描述网格布局快照、行列位置以及两次布局之间的差异。
//
// 无障碍约定：所有面向朗读的位置一律使用 1 基行列（第 1 行第 1 列），
// 与辅助技术的 grid-row / grid-col 语义一致。布局变化通知必须携带
// 每个（或每个被移动的）控件在新布局中的行列，只报“布局已变化”视为无效通知。
package layout

import (
	"fmt"
	"sort"
	"strings"
)

// Position 是 1 基的行列位置。
type Position struct {
	Row int `json:"row"`
	Col int `json:"col"`
}

// Valid 报告行列是否为合法的 1 基位置。
func (p Position) Valid() bool { return p.Row >= 1 && p.Col >= 1 }

// String 返回中文位置描述，例如“第 2 行第 3 列”。
func (p Position) String() string {
	return fmt.Sprintf("第%d行第%d列", p.Row, p.Col)
}

// Item 是布局中的一个控件；Label 用于朗读，ID 用于跨布局配对。
type Item struct {
	ID    string
	Label string
	Pos   Position
}

// Layout 是某一时刻的网格布局快照。
type Layout struct {
	Name  string
	Items []Item
}

// Grid 按 cols 列把 ids 依次填入网格（行优先），标签缺省用 ID。
// cols < 1 时按 1 列处理。
func Grid(name string, cols int, ids ...string) *Layout {
	if cols < 1 {
		cols = 1
	}
	items := make([]Item, 0, len(ids))
	for i, id := range ids {
		label := id
		items = append(items, Item{
			ID:    id,
			Label: label,
			Pos:   Position{Row: i/cols + 1, Col: i%cols + 1},
		})
	}
	return &Layout{Name: name, Items: items}
}

// New 用显式条目建布局。
func New(name string, items ...Item) *Layout {
	return &Layout{Name: name, Items: append([]Item(nil), items...)}
}

// ByID 按 ID 取控件。
func (l *Layout) ByID(id string) (Item, bool) {
	if l == nil {
		return Item{}, false
	}
	for _, it := range l.Items {
		if it.ID == id {
			return it, true
		}
	}
	return Item{}, false
}

// PosOf 返回控件在该布局中的行列。
func (l *Layout) PosOf(id string) (Position, bool) {
	it, ok := l.ByID(id)
	if !ok {
		return Position{}, false
	}
	return it.Pos, true
}

// Order 返回行优先（先比行、再比列）的控件 ID 序列，
// 这是视觉顺序，也是屏幕阅读器应当采用的朗读顺序。
func (l *Layout) Order() []string {
	items := append([]Item(nil), l.Items...)
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].Pos.Row != items[j].Pos.Row {
			return items[i].Pos.Row < items[j].Pos.Row
		}
		return items[i].Pos.Col < items[j].Pos.Col
	})
	ids := make([]string, 0, len(items))
	for _, it := range items {
		ids = append(ids, it.ID)
	}
	return ids
}

// Ordinal 返回 ID 在行优先顺序中的 0 基序号；不存在返回 -1。
func (l *Layout) Ordinal(id string) int {
	for i, x := range l.Order() {
		if x == id {
			return i
		}
	}
	return -1
}

// Severity 是布局变化对朗读顺序的影响等级。
type Severity int

const (
	// SeverityNone 行列与顺序均未变化（如纯颜色/透明度动画）。
	SeverityNone Severity = iota
	// SeverityMove 有控件的行列发生变化，但行优先序号未整体置换。
	SeverityMove
	// SeverityReflow 出现行号变化或阅读顺序置换（展开、重排、排序等）。
	SeverityReflow
)

// String 供日志与报告使用。
func (s Severity) String() string {
	switch s {
	case SeverityReflow:
		return "reflow"
	case SeverityMove:
		return "move"
	default:
		return "none"
	}
}

// Move 描述单个控件从旧位置到新位置的迁移；To 一定是 After 中的真实行列。
type Move struct {
	ID        string
	Label     string
	From      Position
	To        Position
	FromOrder int // 旧布局行优先 0 基序号，-1 表示新增
	ToOrder   int // 新布局行优先 0 基序号，-1 表示移除
}

// Change 是 Before → After 的布局差异。
type Change struct {
	Kind    string  // 场景标识（由 narration 层填写）
	Before  *Layout // 动画/变化前布局
	After   *Layout // 动画结束后的当前布局
	Moves   []Move
	Added   []Item
	Removed []Item
}

// Diff 按 ID 配对两个布局，产出带新旧行列与序号的差异。
// before/after 为 nil 时按空布局处理。
func Diff(before, after *Layout) *Change {
	c := &Change{Before: before, After: after}
	old := map[string]Item{}
	if before != nil {
		for _, it := range before.Items {
			old[it.ID] = it
		}
	}
	new := map[string]Item{}
	if after != nil {
		for _, it := range after.Items {
			new[it.ID] = it
		}
	}
	oldOrder := map[string]int{}
	if before != nil {
		for i, id := range before.Order() {
			oldOrder[id] = i
		}
	}
	newOrder := map[string]int{}
	if after != nil {
		for i, id := range after.Order() {
			newOrder[id] = i
		}
	}

	seen := map[string]bool{}
	if after != nil {
		for _, it := range after.Items {
			seen[it.ID] = true
			o, existed := old[it.ID]
			if !existed {
				c.Added = append(c.Added, it)
				c.Moves = append(c.Moves, Move{
					ID: it.ID, Label: it.Label,
					From: Position{}, To: it.Pos,
					FromOrder: -1, ToOrder: newOrder[it.ID],
				})
				continue
			}
			if o.Pos != it.Pos || oldOrder[it.ID] != newOrder[it.ID] {
				c.Moves = append(c.Moves, Move{
					ID: it.ID, Label: it.Label,
					From: o.Pos, To: it.Pos,
					FromOrder: oldOrder[it.ID], ToOrder: newOrder[it.ID],
				})
			}
		}
	}
	if before != nil {
		for _, it := range before.Items {
			if !seen[it.ID] {
				c.Removed = append(c.Removed, it)
				c.Moves = append(c.Moves, Move{
					ID: it.ID, Label: it.Label,
					From: it.Pos, To: Position{},
					FromOrder: oldOrder[it.ID], ToOrder: -1,
				})
			}
		}
	}
	// 稳定排序：按新序号，便于通知与测试。
	sort.SliceStable(c.Moves, func(i, j int) bool {
		ai, aj := c.Moves[i].ToOrder, c.Moves[j].ToOrder
		if ai < 0 {
			ai = 1 << 30
		}
		if aj < 0 {
			aj = 1 << 30
		}
		if ai != aj {
			return ai < aj
		}
		return c.Moves[i].ID < c.Moves[j].ID
	})
	return c
}

// MovedCount 返回位置或序号发生变化的共有控件数（不含纯增删）。
func (c *Change) MovedCount() int {
	n := 0
	for _, m := range c.Moves {
		if m.FromOrder >= 0 && m.ToOrder >= 0 && (m.From != m.To || m.FromOrder != m.ToOrder) {
			n++
		}
	}
	return n
}

// RowChangedCount 返回发生跨行移动的控件数。
func (c *Change) RowChangedCount() int {
	n := 0
	for _, m := range c.Moves {
		if m.FromOrder >= 0 && m.ToOrder >= 0 && m.From.Row != m.To.Row {
			n++
		}
	}
	return n
}

// Reordered 报告行优先阅读顺序是否发生置换（含行列变化导致的序号变化）。
func (c *Change) Reordered() bool {
	for _, m := range c.Moves {
		if m.FromOrder >= 0 && m.ToOrder >= 0 && m.FromOrder != m.ToOrder {
			return true
		}
	}
	return false
}

// Severity 给出变化等级：跨行/顺序置换为 Reflow，仅同格或列移动为 Move。
func (c *Change) Severity() Severity {
	if c == nil || len(c.Moves) == 0 {
		return SeverityNone
	}
	if c.Reordered() || c.RowChangedCount() > 0 {
		return SeverityReflow
	}
	for _, m := range c.Moves {
		if m.FromOrder >= 0 && m.ToOrder >= 0 && m.From != m.To {
			return SeverityMove
		}
	}
	return SeverityNone
}

// PositionedMoves 返回带新旧行列的移动项（增删项也带新/旧位置）。
func (c *Change) PositionedMoves() []Move {
	if c == nil {
		return nil
	}
	out := make([]Move, 0, len(c.Moves))
	for _, m := range c.Moves {
		if m.To.Valid() || m.From.Valid() {
			out = append(out, m)
		}
	}
	return out
}

// NoticeText 生成布局变化通知文案。
//
// scope 取值：
//   - "summary"：只报变化数量（端点值，不含新行列，不满足通知契约，仅用于对照）；
//   - "moved"：逐项播报被移动控件的“新行列”，超过 maxDetail 条时尾部汇总；
//   - "all"：按新行优先顺序播报全部控件的新行列（最完整但最长）。
//
// maxDetail 仅对 "moved" 生效；<=0 时不逐项展开。
func (c *Change) NoticeText(scope string, maxDetail int) string {
	if c == nil || c.After == nil {
		return "布局已更新"
	}
	moved := c.MovedCount()
	var b strings.Builder
	fmt.Fprintf(&b, "布局已更新：共 %d 个控件位置变化", moved)
	if len(c.Added) > 0 {
		fmt.Fprintf(&b, "，新增 %d 项", len(c.Added))
	}
	if len(c.Removed) > 0 {
		fmt.Fprintf(&b, "，移除 %d 项", len(c.Removed))
	}
	b.WriteString("。")

	switch scope {
	case "all":
		ids := c.After.Order()
		for i, id := range ids {
			it, _ := c.After.ByID(id)
			label := it.Label
			if strings.TrimSpace(label) == "" {
				label = id
			}
			if i > 0 {
				b.WriteString("；")
			}
			fmt.Fprintf(&b, "%s在%s", label, it.Pos)
		}
		b.WriteString("。")
	case "moved":
		ms := c.PositionedMoves()
		limit := maxDetail
		if limit < 0 {
			limit = 0
		}
		if limit > len(ms) {
			limit = len(ms)
		}
		shown := 0
		for _, m := range ms[:limit] {
			label := m.Label
			if strings.TrimSpace(label) == "" {
				label = m.ID
			}
			if m.To.Valid() {
				fmt.Fprintf(&b, "“%s”移到%s；", label, m.To)
			} else if m.From.Valid() {
				fmt.Fprintf(&b, "“%s”已从%s移除；", label, m.From)
			}
			shown++
		}
		if shown < len(ms) {
			fmt.Fprintf(&b, "其余 %d 项的新位置已按当前顺序重排，可继续浏览；", len(ms)-shown)
		}
		b.WriteString("请按新的行列位置浏览。")
	default: // summary：刻意不含行列，作为“只说变了”的对照端点。
		b.WriteString("请按当前布局继续浏览。")
	}
	return b.String()
}
