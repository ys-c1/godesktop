// Package menu 是键控的层级菜单树与文案陈旧普查。
//
// 核心事实：节点只持有 i18n key 与最近一次解析出的 Label 缓存。
// 菜单文案在启动时被解析成字符串后，语言包切换不会自动改写这些字符串，
// 必须有对应的刷新点调用 Refresh 重新解析；层级树里漏掉某个子树刷新单元，
// 那一整棵子树都会停在旧语言。
package menu

// Node 是菜单树节点：顶层菜单、一级菜单项、二级子菜单容器同构。
type Node struct {
	ID       string
	Key      string // i18n key；空串表示纯容器（如菜单栏根），不参与文案普查
	Label    string // 最近一次解析的文案；未刷新时就是启动语言的旧缓存
	Level    int    // 0=顶层菜单，1=一级菜单项，2=二级子菜单项；根容器为 -1
	Children []*Node
}

// New 建一个节点，children 为其子节点。
func New(id, key string, level int, children ...*Node) *Node {
	return &Node{ID: id, Key: key, Level: level, Children: children}
}

// Walk 深度优先遍历整棵树（含 n 自身）。
func (n *Node) Walk(fn func(*Node)) {
	if n == nil {
		return
	}
	fn(n)
	for _, c := range n.Children {
		c.Walk(fn)
	}
}

// Keyed 返回所有带文案 key 的节点，按 DFS 顺序。
func (n *Node) Keyed() []*Node {
	var out []*Node
	n.Walk(func(x *Node) {
		if x.Key != "" {
			out = append(out, x)
		}
	})
	return out
}

// Refresh 用 tr 递归重解析整棵树，返回重解析的文案节点数。
// 这是“刷新版”的正确动作：一次遍历到达每一个层级的每一个节点。
func (n *Node) Refresh(tr func(key string) string) int {
	cnt := 0
	n.Walk(func(x *Node) {
		if x.Key != "" {
			x.Label = tr(x.Key)
			cnt++
		}
	})
	return cnt
}

// RefreshUpToLevel 只重解析 Level <= maxLevel 的节点。
//
// 这是对线上故障里“浅层刷新”的建模：刷新接线只覆盖到顶层菜单与一级菜单项，
// 二级及更深的子菜单刷新点漏接，那些节点的 Label 保持启动时的旧语言。
// 遍历仍走完整棵树，只是深层节点不重新取词。
func (n *Node) RefreshUpToLevel(tr func(key string) string, maxLevel int) int {
	cnt := 0
	n.Walk(func(x *Node) {
		if x.Key != "" && x.Level <= maxLevel {
			x.Label = tr(x.Key)
			cnt++
		}
	})
	return cnt
}

// RefreshExceptSubtree 全量刷新，但跳过 ID 等于 skipID 的节点及其整棵子树。
//
// 用于证明“少触发一个子树刷新点 → 整棵子树停在旧语言”：
// skipID 对应的菜单对象是一个独立刷新单元，它的刷新动作本应递归覆盖整棵子树。
// 找不到 skipID 时等价于全量 Refresh。
func (n *Node) RefreshExceptSubtree(skipID string, tr func(key string) string) int {
	cnt := 0
	var walk func(x *Node, skipped bool)
	walk = func(x *Node, skipped bool) {
		if x.ID == skipID {
			skipped = true
		}
		if !skipped && x.Key != "" {
			x.Label = tr(x.Key)
			cnt++
		}
		for _, c := range x.Children {
			walk(c, skipped)
		}
	}
	walk(n, false)
	return cnt
}

// Find 按 ID 找节点，找不到返回 nil。
func (n *Node) Find(id string) *Node {
	var found *Node
	n.Walk(func(x *Node) {
		if x.ID == id {
			found = x
		}
	})
	return found
}

// SubtreeIDs 返回以 id 为根的子树中全部带 key 节点的 ID（DFS 顺序）。
func (n *Node) SubtreeIDs(id string) []string {
	found := n.Find(id)
	if found == nil {
		return nil
	}
	var ids []string
	found.Walk(func(x *Node) {
		if x.Key != "" {
			ids = append(ids, x.ID)
		}
	})
	return ids
}

// Row 是一个菜单节点的普查行。
type Row struct {
	ID       string
	Key      string
	Level    int
	Rendered string // 树里当前缓存的文案
	Expected string // 当前语言包对 key 的期望值
	Stale    bool   // 缓存文案与当前语言不一致
}

// LevelStat 是某一层的陈旧统计。
type LevelStat struct {
	Total int
	Stale int
}

// Report 是一次菜单文案普查结果。
type Report struct {
	Total  int
	Stale  int
	Levels map[int]LevelStat
	Rows   []Row
}

// Census 把每个节点当前缓存的 Label 与 tr(key) 的当前语言期望值逐一比对。
// Census 本身不触发刷新，只做取证。
func Census(n *Node, tr func(key string) string) Report {
	r := Report{Levels: map[int]LevelStat{}}
	n.Walk(func(x *Node) {
		if x.Key == "" {
			return
		}
		expected := tr(x.Key)
		stale := x.Label != expected
		r.Rows = append(r.Rows, Row{
			ID: x.ID, Key: x.Key, Level: x.Level,
			Rendered: x.Label, Expected: expected, Stale: stale,
		})
		r.Total++
		st := r.Levels[x.Level]
		st.Total++
		if stale {
			r.Stale++
			st.Stale++
		}
		r.Levels[x.Level] = st
	})
	return r
}

// StaleIDs 返回仍停在旧语言的节点 ID（DFS 顺序）。
func (r Report) StaleIDs() []string {
	var out []string
	for _, row := range r.Rows {
		if row.Stale {
			out = append(out, row.ID)
		}
	}
	return out
}

// StaleRatio 返回旧文案占比（0..1）。
func (r Report) StaleRatio() float64 {
	if r.Total == 0 {
		return 0
	}
	return float64(r.Stale) / float64(r.Total)
}

// LevelStaleRatio 返回某一层的陈旧占比；该层无节点时返回 0。
func (r Report) LevelStaleRatio(level int) float64 {
	st := r.Levels[level]
	if st.Total == 0 {
		return 0
	}
	return float64(st.Stale) / float64(st.Total)
}
