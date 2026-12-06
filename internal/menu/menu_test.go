package menu

import (
	"reflect"
	"testing"

	"godesktop/internal/i18n"
)

// newZHEN 建一个内置中英文包的管理器，初始中文。
func newZHEN(t *testing.T) *i18n.Manager {
	t.Helper()
	m, err := i18n.NewManager(i18n.EmbeddedFetcher{}, i18n.LangZH)
	if err != nil {
		t.Fatalf("建 i18n 管理器失败: %v", err)
	}
	return m
}

// TestCatalogShape 固定普查基线：4 顶层 / 12 一级 / 24 二级，共 40 个文案节点，
// 四个二级子树各 6 个孩子。
func TestCatalogShape(t *testing.T) {
	root := Catalog()
	keyed := root.Keyed()
	if len(keyed) != 40 {
		t.Fatalf("带文案节点应为 40，实为 %d", len(keyed))
	}
	levels := map[int]int{}
	for _, n := range keyed {
		levels[n.Level]++
	}
	if levels[0] != 4 || levels[1] != 12 || levels[2] != 24 {
		t.Fatalf("层级分布应为 4/12/24，实为 %v", levels)
	}
	if got := CatalogSubtrees(); len(got) != 4 {
		t.Fatalf("应有 4 个二级子树容器，实为 %v", got)
	}
	for _, id := range CatalogSubtrees() {
		sub := root.SubtreeIDs(id)
		// 容器自身 + 6 个二级孩子 = 7 个文案节点。
		if len(sub) != 7 {
			t.Fatalf("子树 %s 应含 7 个文案节点，实为 %d: %v", id, len(sub), sub)
		}
	}
}

// TestRefreshVersionAllNew 刷新版：切语言后对整树递归 Refresh，
// 所有节点立即是新语言，普查陈旧数为 0。
func TestRefreshVersionAllNew(t *testing.T) {
	loc := newZHEN(t)
	tree := Catalog()
	tree.Refresh(loc.T) // 启动按中文解析
	if err := loc.Switch(i18n.LangEN); err != nil {
		t.Fatal(err)
	}
	n := tree.Refresh(loc.T) // 正确的全量递归刷新点
	if n != 40 {
		t.Fatalf("应重解析 40 节点，实为 %d", n)
	}
	rep := Census(tree, loc.T)
	if rep.Stale != 0 || rep.Total != 40 {
		t.Fatalf("刷新版应零陈旧：total=%d stale=%d ids=%v", rep.Total, rep.Stale, rep.StaleIDs())
	}
	if tree.Find("file.recent.projects").Label != "Recent Projects" {
		t.Fatalf("二级节点也应刷新为英文，实为 %q", tree.Find("file.recent.projects").Label)
	}
}

// TestCacheAtStartupCounterexample 反例：菜单文案在启动时缓存成字符串，
// 切语言后不触发任何刷新 —— 整棵树 40/40 停在旧语言。
func TestCacheAtStartupCounterexample(t *testing.T) {
	loc := newZHEN(t)
	tree := Catalog()
	tree.Refresh(loc.T) // 启动缓存：Label 全部固化为中文
	if err := loc.Switch(i18n.LangEN); err != nil {
		t.Fatal(err)
	}
	// 故意不调用 tree.Refresh：模拟“文案在启动时缓存”。
	rep := Census(tree, loc.T)
	t.Logf("缓存版切语言后普查：%d/%d 仍旧语言，占比 %.0f%%", rep.Stale, rep.Total, rep.StaleRatio()*100)
	if rep.Stale != 40 {
		t.Fatalf("纯缓存反例应 40/40 旧，实为 stale=%d", rep.Stale)
	}
	// 抽查顶层与二级：缓存字符串确实是中文。
	if tree.Find("menu.file").Label != "文件" {
		t.Fatalf("顶层缓存应为中文，实为 %q", tree.Find("menu.file").Label)
	}
	if tree.Find("help.about.shortcuts").Label != "快捷键" {
		t.Fatalf("二级缓存应为中文，实为 %q", tree.Find("help.about.shortcuts").Label)
	}
}

// TestShallowRefreshCensusSixtyPercent 现场复现：旧接线的刷新只覆盖 Level<=1
// （顶层 + 一级），四个二级子树刷新点漏接。普查必须复现“旧文案六成、二级更严重”。
func TestShallowRefreshCensusSixtyPercent(t *testing.T) {
	loc := newZHEN(t)
	tree := Catalog()
	tree.Refresh(loc.T) // 启动中文缓存
	if err := loc.Switch(i18n.LangEN); err != nil {
		t.Fatal(err)
	}
	covered := tree.RefreshUpToLevel(loc.T, 1) // 浅层刷新：只到一级
	if covered != 16 {
		t.Fatalf("浅层刷新应覆盖 4 顶层 + 12 一级 = 16，实为 %d", covered)
	}

	rep := Census(tree, loc.T)
	t.Logf("浅层刷新（漏二级子树点）普查：旧文案 %d/%d = %.1f%%", rep.Stale, rep.Total, rep.StaleRatio()*100)
	for level, st := range rep.Levels {
		t.Logf("  Level %d: 旧 %d/%d = %.0f%%", level, st.Stale, st.Total, rep.LevelStaleRatio(level)*100)
	}

	if rep.Total != 40 || rep.Stale != 24 {
		t.Fatalf("应恰好 24 个二级节点陈旧，实为 total=%d stale=%d", rep.Total, rep.Stale)
	}
	if got := rep.StaleRatio(); got != 0.6 {
		t.Fatalf("旧文案占比应为 60%%，实为 %.3f", got)
	}
	if rep.LevelStaleRatio(0) != 0 || rep.LevelStaleRatio(1) != 0 {
		t.Fatal("顶层与一级被浅层刷新覆盖，不应有旧文案")
	}
	if rep.LevelStaleRatio(2) != 1 {
		t.Fatalf("二级菜单应 100%% 停在旧语言，实为 %.0f%%", rep.LevelStaleRatio(2)*100)
	}
	// 陈旧集合恰好是四个二级子树的 24 个孩子（容器本身在 Level1 已被刷新）。
	want := map[string]bool{}
	for _, sub := range CatalogSubtrees() {
		for _, id := range tree.SubtreeIDs(sub) {
			if tree.Find(id).Level == 2 {
				want[id] = true
			}
		}
	}
	got := map[string]bool{}
	for _, id := range rep.StaleIDs() {
		got[id] = true
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("陈旧节点集合与四个二级子树孩子不一致\ngot=%v\nwant=%v", rep.StaleIDs(), keys(want))
	}
}

// TestOmitOneSubtreePointFreezesWholeSubtree 对每个二级子树刷新单元做遗漏实验：
// 全量刷新但跳过该子树 → 恰好整棵子树（容器 + 6 孩子，7 节点）停旧，其余全新。
func TestOmitOneSubtreePointFreezesWholeSubtree(t *testing.T) {
	for _, skipped := range CatalogSubtrees() {
		t.Run(skipped, func(t *testing.T) {
			loc := newZHEN(t)
			tree := Catalog()
			tree.Refresh(loc.T)
			if err := loc.Switch(i18n.LangEN); err != nil {
				t.Fatal(err)
			}
			tree.RefreshExceptSubtree(skipped, loc.T)
			rep := Census(tree, loc.T)

			wantStale := tree.SubtreeIDs(skipped) // 7 个
			if !reflect.DeepEqual(rep.StaleIDs(), wantStale) {
				t.Fatalf("漏掉刷新点 %s 后陈旧集合应为该子树 %v，实为 %v", skipped, wantStale, rep.StaleIDs())
			}
			if rep.Stale != 7 {
				t.Fatalf("漏一个子树点应冻结 7 个节点，实为 %d", rep.Stale)
			}
			// 子树根（一级容器）自身也停旧：它是该刷新单元的一部分。
			if tree.Find(skipped).Label != locZH(skipped) {
				t.Fatalf("子树根 %s 应停在中文旧文案，实为 %q", skipped, tree.Find(skipped).Label)
			}
			// 抽查子树外的二级节点已是英文。
			other := "help.about.shortcuts"
			if skipped == "help.about" {
				other = "file.recent.clear"
			}
			if tree.Find(other).Label != loc.T(other) {
				t.Fatalf("子树外节点 %s 应已刷新为 %q，实为 %q", other, loc.T(other), tree.Find(other).Label)
			}
		})
	}
}

// TestOmitDeepSubtreeArbitraryDepth 通用深层树：漏掉中间层刷新单元，
// 其下任意深度的整棵子树都停旧，证明结论不依赖目录的固定层数。
func TestOmitDeepSubtreeArbitraryDepth(t *testing.T) {
	loc := newZHEN(t)
	// 复用真实包 key，保证 zh/en 文案确实不同；ID 用独立名字便于定位。
	subD := New("sub-d", "file.recent.clear", 3)
	subC := New("sub-c", "file.recent.projects", 2, subD)
	subB := New("sub-b", "file.recent", 1, subC)
	subA := New("sub-a", "menu.file", 0, subB)
	leafZ := New("leaf-z", "file.exit", 0)
	deep := New("bar", "", -1, subA, leafZ)
	deep.Refresh(loc.T)
	if err := loc.Switch(i18n.LangEN); err != nil {
		t.Fatal(err)
	}
	deep.RefreshExceptSubtree("sub-a", loc.T)
	rep := Census(deep, loc.T)
	want := []string{"sub-a", "sub-b", "sub-c", "sub-d"}
	if !reflect.DeepEqual(rep.StaleIDs(), want) {
		t.Fatalf("漏 sub-a 单元应冻结 sub-a/b/c/d 整链，实为 %v", rep.StaleIDs())
	}
	if got := deep.Find("leaf-z").Label; got != "Exit" {
		t.Fatalf("子树外节点应刷新为 Exit，实为 %q", got)
	}
	if got := deep.Find("sub-d").Label; got != locZH("file.recent.clear") {
		t.Fatalf("最深层 sub-d 应停在中文旧文案，实为 %q", got)
	}
}

// locZH 直接从内嵌中文包取期望值（测试辅助）。
func locZH(key string) string {
	m, err := i18n.NewManager(i18n.EmbeddedFetcher{}, i18n.LangZH)
	if err != nil {
		panic(err)
	}
	return m.T(key)
}

func keys(m map[string]bool) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}
