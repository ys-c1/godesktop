package accessibility_test

import (
	"testing"

	"godesktop/internal/accessibility"
	"godesktop/internal/model"
)

// buildScenario 构建同一份键盘跳转脚本，控件绑定本次运行传入的 sink。
// sink 为 nil 时即无广播版；非 nil 时有广播。共 10 次焦点跳转，其中 4 次落进自绘控件。
func buildScenario(sink accessibility.Sink) []accessibility.Step {
	menu := accessibility.NewMenu("ctx", []string{"新建", "打开", "保存"}, sink)
	list := accessibility.NewList("files", []string{"a.pdf", "b.pdf", "c.pdf"}, sink)
	tray := accessibility.NewTrayWalker([]model.TrayItem{
		{ID: "open", Label: "打开", Enabled: true},
		{ID: "device", Label: "设备", Enabled: true, Children: []model.TrayItem{
			{ID: "printer", Label: "打印机", Enabled: true},
			{ID: "scanner", Label: "扫描仪", Enabled: true},
		}},
	}, sink)
	_ = tray // 托盘层级在符合性测试中单独驱动

	return []accessibility.Step{
		{Name: "原生-确定", Target: "toolbar.ok"},
		{Name: "原生-取消", Target: "toolbar.cancel"},
		{Name: "自绘菜单-展开", Target: "ctx/item-0", Custom: true, Act: menu.Open},
		{Name: "自绘菜单-下一项", Target: "ctx/item-1", Custom: true, Act: func() { _ = menu.Next() }},
		{
			Name:   "自绘菜单收起并进列表",
			Target: "files/row-0",
			Custom: true,
			Act: func() {
				menu.Close()
				list.Enter()
			},
		},
		{Name: "自绘列表-下一行", Target: "files/row-1", Custom: true, Act: func() { _ = list.NextRow() }},
		{Name: "原生-搜索框", Target: "search"},
		{Name: "原生-状态栏", Target: "statusbar"},
		{Name: "原生-首页", Target: "nav.home"},
		{Name: "原生-设置", Target: "nav.settings"},
	}
}

func TestBroadcastDelta(t *testing.T) {
	noRep, noSR, noRec := accessibility.Run(buildScenario, false)
	withRep, withSR, withRec := accessibility.Run(buildScenario, true)

	// 无广播版：4 次自绘跳转全部跟丢，占比四成。
	if noRep.Steps != 10 || noRep.CustomSteps != 4 {
		t.Fatalf("脚本步数不对：%+v", noRep)
	}
	if noRep.Lost != 4 {
		t.Fatalf("无广播版应跟丢 4 次，实为 %d", noRep.Lost)
	}
	if noRep.LostPercent() != 40 {
		t.Fatalf("无广播版跟丢占比应为 40%%，实为 %d%%", noRep.LostPercent())
	}
	if noRep.Events != 0 || noSR.Spoken() != 6 { // 6 次原生跳转仍由系统朗读
		t.Fatalf("无广播版不应有自绘事件，events=%d spoken=%d", noRep.Events, noSR.Spoken())
	}
	if noRec.Len() != 0 {
		t.Fatal("无广播版记录器应为空")
	}

	// 有广播版：自绘跳转全部跟上，零跟丢。
	if withRep.Lost != 0 {
		t.Fatalf("有广播版应零跟丢，实为 %d", withRep.Lost)
	}
	if withRep.LostPercent() != 0 {
		t.Fatalf("有广播版跟丢占比应为 0%%，实为 %d%%", withRep.LostPercent())
	}
	if withRec.Len() != 7 { // 菜单2+下一项1+收起1+列表容器与首行2+下一行1
		t.Fatalf("有广播版应记录 7 条事件，实为 %d", withRec.Len())
	}
	if withSR.Target() != "nav.settings" {
		t.Fatalf("读屏最终应停在最后一个原生控件，实为 %s", withSR.Target())
	}

	// 差值核对：补上广播消除了全部 4 次跟丢。
	if d := accessibility.Delta(noRep, withRep); d != 4 {
		t.Fatalf("两版跟丢次数差值应为 4，实为 %d", d)
	}

	t.Logf("无广播版：%d/%d 跟丢（%d%%）；有广播版：%d/%d 跟丢；差值 %d 次",
		noRep.Lost, noRep.Steps, noRep.LostPercent(),
		withRep.Lost, withRep.Steps, accessibility.Delta(noRep, withRep))
}

func TestRequiredPointsCovered(t *testing.T) {
	pts := accessibility.RequiredPoints()
	if len(pts) != 7 {
		t.Fatalf("必须广播的位置应有 7 个，实为 %d", len(pts))
	}
	seen := map[string]bool{}
	for _, p := range pts {
		if p.ID == "" || p.Role == "" || p.Why == "" {
			t.Fatalf("位置定义不完整：%+v", p)
		}
		if seen[p.ID] {
			t.Fatalf("位置 ID 重复：%s", p.ID)
		}
		seen[p.ID] = true
	}
	for _, id := range []string{
		"window-activate", "menu-open", "menu-item-focus", "menu-close",
		"list-enter", "list-row-focus", "tray-level",
	} {
		if !seen[id] {
			t.Fatalf("缺少必须广播的位置：%s", id)
		}
	}
}

func TestMenuOpenCloseBroadcasts(t *testing.T) {
	rec := &accessibility.Recorder{}
	menu := accessibility.NewMenu("ctx", []string{"新建", "打开", "保存"}, rec)

	menu.Open()
	evs := rec.Events()
	if len(evs) != 2 || evs[0].Kind != accessibility.EventMenuOpen || evs[1].Kind != accessibility.EventFocus {
		t.Fatalf("展开应先广播 menu-open 再广播首项焦点，实为 %+v", evs)
	}
	if evs[1].Name != "新建" || evs[1].Index != 0 || evs[1].Count != 3 {
		t.Fatalf("首项广播内容不对：%+v", evs[1])
	}

	if err := menu.Next(); err != nil {
		t.Fatal(err)
	}
	if last, _ := rec.Last(); last.Name != "打开" || last.Index != 1 {
		t.Fatalf("下一项广播不对：%+v", last)
	}

	menu.Close()
	last, _ := rec.Last()
	if last.Kind != accessibility.EventMenuClose || last.Control != "ctx" {
		t.Fatalf("收起必须广播 menu-close，实为 %+v", last)
	}

	// 无广播版：同样操作零事件，读屏停在旧位置。
	m2 := accessibility.NewMenu("ctx2", []string{"a"}, nil)
	m2.Open()
	_ = m2.Next()
	m2.Close()
}

func TestListAnnouncesEveryRowAndCount(t *testing.T) {
	rec := &accessibility.Recorder{}
	list := accessibility.NewList("files", []string{"a.pdf", "b.pdf", "c.pdf"}, rec)

	list.Enter()
	evs := rec.Events()
	// 进入时先容器后首行；容器带总行数，避免用户以为只有一行。
	if len(evs) != 2 || evs[0].Role != accessibility.RoleList || evs[0].Count != 3 {
		t.Fatalf("进入列表应先广播带总数的容器，实为 %+v", evs)
	}
	if evs[1].Role != accessibility.RoleListItem || evs[1].Index != 0 || evs[1].Count != 3 || evs[1].Name != "a.pdf" {
		t.Fatalf("首行广播不对：%+v", evs[1])
	}

	_ = list.NextRow()
	last, _ := rec.Last()
	if last.Index != 1 || last.Name != "b.pdf" || last.Count != 3 {
		t.Fatalf("逐行移动必须广播新行并带序号总数：%+v", last)
	}
	_ = list.NextRow()
	if last, _ := rec.Last(); last.Index != 2 || last.Name != "c.pdf" {
		t.Fatalf("第三行广播不对：%+v", last)
	}

	if err := list.NextRow(); err == nil {
		t.Fatal("越界移动应报错")
	}
}

func TestTrayHierarchyBroadcastsLevelAndPath(t *testing.T) {
	rec := &accessibility.Recorder{}
	tray := accessibility.NewTrayWalker([]model.TrayItem{
		{ID: "open", Label: "打开", Enabled: true},
		{ID: "device", Label: "设备", Enabled: true, Children: []model.TrayItem{
			{ID: "printer", Label: "打印机", Enabled: true, Checked: true},
			{ID: "scanner", Label: "扫描仪", Enabled: true},
		}},
	}, rec)

	tray.Open()
	first, _ := rec.Last()
	if first.Level != 1 || first.Name != "打开" || first.Path != "打开" {
		t.Fatalf("顶层项层级/路径不对：%+v", first)
	}

	_ = tray.Next() // 到"设备"
	_ = tray.Descend()
	child, _ := rec.Last()
	if child.Level != 2 || child.Name != "打印机" || child.Path != "设备 / 打印机" {
		t.Fatalf("子菜单必须广播层级 2 与完整路径，实为 %+v", child)
	}
	if !child.Checked {
		t.Fatal("勾选状态应随事件广播")
	}

	_ = tray.Next() // 扫描仪
	if last, _ := rec.Last(); last.Path != "设备 / 扫描仪" || last.Index != 1 || last.Count != 2 {
		t.Fatalf("子菜单内移动广播不对：%+v", last)
	}

	_ = tray.Ascend()
	back, _ := rec.Last()
	if back.Level != 1 || back.Name != "设备" {
		t.Fatalf("退回上层后应广播第 1 层父项，实为 %+v", back)
	}

	// 叶子项不可再深入。
	tray2 := accessibility.NewTrayWalker([]model.TrayItem{{ID: "x", Label: "x", Enabled: true}}, &accessibility.Recorder{})
	tray2.Open()
	if err := tray2.Descend(); err == nil {
		t.Fatal("叶子项深入子菜单应报错")
	}
}
