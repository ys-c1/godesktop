package menu

// Catalog 是 godesktop 主菜单树的标准目录（菜单栏根 + 四个顶层菜单）。
//
// 数量结构是故障普查的固定基线，改动它会改变“旧文案六成”的复现口径：
//
//	Level 0 顶层菜单            4 个（文件/编辑/视图/帮助）
//	Level 1 一级菜单项         12 个（其中 4 个是二级子菜单容器）
//	Level 2 二级子菜单项       24 个（4 棵子树各 6 个）
//
// 带文案节点合计 40。旧接线的浅层刷新只覆盖 Level<=1（16 个），
// 漏掉的 Level 2 恰为 24 个：24/40 = 60%；二级层陈旧率 24/24 = 100%，
// 一级层与顶层均为 0% —— 与实测“旧文案占比六成，二级菜单更严重”一致。
func Catalog() *Node {
	bar := New("bar", "", -1)

	file := New("menu.file", "menu.file", 0,
		New("file.new", "file.new", 1),
		New("file.open", "file.open", 1),
		New("file.recent", "file.recent", 1,
			New("file.recent.projects", "file.recent.projects", 2),
			New("file.recent.folders", "file.recent.folders", 2),
			New("file.recent.files", "file.recent.files", 2),
			New("file.recent.workspace", "file.recent.workspace", 2),
			New("file.recent.export", "file.recent.export", 2),
			New("file.recent.clear", "file.recent.clear", 2),
		),
		New("file.exit", "file.exit", 1),
	)

	edit := New("menu.edit", "menu.edit", 0,
		New("edit.undo", "edit.undo", 1),
		New("edit.redo", "edit.redo", 1),
		New("edit.clipboard", "edit.clipboard", 1,
			New("edit.clipboard.cut", "edit.clipboard.cut", 2),
			New("edit.clipboard.copy", "edit.clipboard.copy", 2),
			New("edit.clipboard.paste", "edit.clipboard.paste", 2),
			New("edit.clipboard.selectall", "edit.clipboard.selectall", 2),
			New("edit.clipboard.copyplain", "edit.clipboard.copyplain", 2),
			New("edit.clipboard.pasteplain", "edit.clipboard.pasteplain", 2),
		),
		New("edit.find", "edit.find", 1),
	)

	view := New("menu.view", "menu.view", 0,
		New("view.reload", "view.reload", 1),
		New("view.appearance", "view.appearance", 1,
			New("view.appearance.light", "view.appearance.light", 2),
			New("view.appearance.dark", "view.appearance.dark", 2),
			New("view.appearance.system", "view.appearance.system", 2),
			New("view.appearance.fontsmall", "view.appearance.fontsmall", 2),
			New("view.appearance.fontmedium", "view.appearance.fontmedium", 2),
			New("view.appearance.fontlarge", "view.appearance.fontlarge", 2),
		),
	)

	help := New("menu.help", "menu.help", 0,
		New("help.docs", "help.docs", 1),
		New("help.about", "help.about", 1,
			New("help.about.license", "help.about.license", 2),
			New("help.about.version", "help.about.version", 2),
			New("help.about.checkupdate", "help.about.checkupdate", 2),
			New("help.about.feedback", "help.about.feedback", 2),
			New("help.about.docs", "help.about.docs", 2),
			New("help.about.shortcuts", "help.about.shortcuts", 2),
		),
	)

	bar.Children = []*Node{file, edit, view, help}
	return bar
}

// CatalogSubtrees 返回四个二级子菜单容器的节点 ID。
// 每个容器都是一个必须被刷新点覆盖的独立子树单元。
func CatalogSubtrees() []string {
	return []string{
		"file.recent",
		"edit.clipboard",
		"view.appearance",
		"help.about",
	}
}

// ContextMain 是主窗口自带的右键/窗口菜单（按窗口重建的菜单面）。
func ContextMain() *Node {
	return New("ctx.main", "", -1,
		New("ctx.main.refresh", "ctx.main.refresh", 0),
		New("ctx.main.openfolder", "ctx.main.openfolder", 0),
		New("ctx.main.copyid", "ctx.main.copyid", 0),
	)
}

// ContextPrefs 是设置窗口自带的右键/窗口菜单。
func ContextPrefs() *Node {
	return New("ctx.prefs", "", -1,
		New("ctx.prefs.reset", "ctx.prefs.reset", 0),
		New("ctx.prefs.export", "ctx.prefs.export", 0),
	)
}
