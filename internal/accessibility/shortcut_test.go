package accessibility

import (
	"strings"
	"testing"
)

func TestParseChordShortcut(t *testing.T) {
	cases := map[string]string{
		"ctrl+shift+k":       "Ctrl+Shift+K",
		" K + ALT + CTRL ":   "Ctrl+Alt+K",
		"win+space":          "Super+SPACE",
		"escape":             "ESCAPE",
		"ctrl+,":             "Ctrl+COMMA",
		"shift+ctrl+shift+q": "Ctrl+Shift+Q",
	}
	for in, want := range cases {
		c, err := ParseChord(in)
		if err != nil {
			t.Fatalf("解析 %s 报错：%v", in, err)
		}
		if got := c.Canonical(); got != want {
			t.Fatalf("%s 规范化为 %s，期望 %s", in, got, want)
		}
	}
	for _, in := range []string{"", "  ", "Ctrl+", "+", "A+B+K"} {
		if _, err := ParseChord(in); err == nil {
			t.Fatalf("%q 应报错", in)
		}
	}
}

// 快捷键必须本地化：中文用户不该听到英文键名。
func TestSpeakChordLocalized(t *testing.T) {
	c := MustChord("Ctrl+Shift+Space")
	if got := SpeakChord(c, LocaleZH); got != "Ctrl 加 Shift 加 空格键" {
		t.Fatalf("中文播报应为中文键名，实为 %q", got)
	}
	if got := SpeakChord(c, LocaleEN); got != "Control plus Shift plus Space" {
		t.Fatalf("英文播报不对：%q", got)
	}
	// 英文键名不得混进中文播报。
	zh := SpeakChord(MustChord("Ctrl+Escape"), LocaleZH)
	if strings.Contains(zh, "Escape") || !strings.Contains(zh, "退出键") {
		t.Fatalf("中文播报混入英文键名：%q", zh)
	}
}

// 六成锚点：label-only 版 6/10 不知道快捷键，described 版 0/10。
func TestUnknownShortcutRateAnchor(t *testing.T) {
	panel := ShortcutPanel()
	reg := NewBindings()
	if got := UnknownRatePercent(panel, ModeLabelOnly, reg); got != 60 {
		t.Fatalf("只写标签版应有六成（60%%）不知道快捷键，实为 %.1f%%", got)
	}
	if got := UnknownRatePercent(panel, ModeDescribed, reg); got != 0 {
		t.Fatalf("进入描述版应为 0%%，实为 %.1f%%", got)
	}
	req := RequiredShortcutSet(panel)
	if len(req) != 6 {
		t.Fatalf("必须播报快捷键的控件应为 6 个，实为 %d", len(req))
	}
	want := []string{"main.help", "main.save", "main.cancel", "tray.open", "tray.settings", "tray.exit"}
	got := UnknownShortcuts(panel, ModeLabelOnly, reg)
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("必须播报集合不对：%v，want %v", got, want)
	}
}

// 描述必须同时包含名称与键位，且键位读到的是本地化口语名。
func TestAnnouncementContainsShortcut(t *testing.T) {
	panel := ShortcutPanel()
	reg := NewBindings()
	for _, c := range RequiredShortcutSet(panel) {
		lease := Announcement(c, ModeDescribed, LocaleZH, reg)
		if !strings.Contains(lease, c.NameZH) {
			t.Fatalf("%s 描述缺名称：%q", c.ID, lease)
		}
		if !strings.Contains(lease, "快捷键") {
			t.Fatalf("%s 描述缺快捷键短句：%q", c.ID, lease)
		}
		if strings.Contains(lease, "Ctrl+S") && c.ID == "main.save" {
			t.Fatalf("描述不应原样读英文规范串：%q", lease)
		}
	}
	save := Announcement(panel[1], ModeDescribed, LocaleZH, reg)
	if save != "保存，快捷键 Ctrl 加 S" {
		t.Fatalf("保存按钮描述不对：%q", save)
	}
	if got := Announcement(panel[1], ModeLabelOnly, LocaleZH, reg); got != "保存" {
		t.Fatalf("label-only 版不应读出键位：%q", got)
	}
}

// 自定义键位后，描述必须立即变化。
func TestRebindUpdatesAnnouncement(t *testing.T) {
	cs := ShortcutPanel()
	reg := NewBindings()
	before := Announcement(cs[1], ModeDescribed, LocaleZH, reg)
	if _, err := reg.Rebind("main.save", "Ctrl+Alt+S"); err != nil {
		t.Fatal(err)
	}
	after := Announcement(cs[1], ModeDescribed, LocaleZH, reg)
	if before == after || !strings.Contains(after, "Alt") {
		t.Fatalf("改键后描述未更新：before=%q after=%q", before, after)
	}
	if _, err := reg.Rebind("main.save", ""); err == nil {
		t.Fatal("空键位应报错")
	}
}

// 菜单每次打开都现算：改键后下一次打开的锚点立即是新键位。
func TestMenuRefreshesOnOpen(t *testing.T) {
	menu := AppTrayMenu()
	reg := NewBindings()
	first := menu.Open(ModeDescribed, LocaleZH, reg, 1)
	exitAnchor := first.FindAnchor(menu.Items, "tray.exit")
	if !strings.Contains(exitAnchor, "Ctrl 加 Q") {
		t.Fatalf("首次打开应读默认键位：%q", exitAnchor)
	}
	if _, err := reg.Rebind("tray.exit", "Alt+F4"); err != nil {
		t.Fatal(err)
	}
	second := menu.Open(ModeDescribed, LocaleZH, reg, 2)
	if got := second.FindAnchor(menu.Items, "tray.exit"); !strings.Contains(got, "Alt 加 F4") {
		t.Fatalf("改键后第二次打开应读新键位，实为 %q", got)
	}
	if strings.Contains(second.FindAnchor(menu.Items, "tray.exit"), "Q") {
		t.Fatal("改键后不应残留旧键位 Q")
	}
	if first.Seq >= second.Seq {
		t.Fatal("打开序号应递增")
	}
}

// 核对误按次数与朗读时长的差值。
func TestMispressAndDurationDelta(t *testing.T) {
	cs := ShortcutPanel()
	reg := NewBindings()
	lo := MispressTotal(cs, ModeLabelOnly, reg)
	de := MispressTotal(cs, ModeDescribed, reg)
	if lo != 6*30 || de != 6*5 {
		t.Fatalf("误按次数应为 180→30，实为 %d→%d", lo, de)
	}
	if saved := MispressSaved(cs, reg); saved != 150 {
		t.Fatalf("误按应减少 150 次，实为 %d", saved)
	}
	for _, loc := range []Locale{LocaleZH, LocaleEN} {
		d := DurationDelta(cs, loc, reg)
		if d <= 0 {
			t.Fatalf("%s 进入描述后朗读时长应增加，实为 %dms", loc, d)
		}
		before := MeasureRead(cs, ModeLabelOnly, loc, reg)
		after := MeasureRead(cs, ModeDescribed, loc, reg)
		if after.Total-before.Total != d || after.PerControl == nil {
			t.Fatalf("%s 时长差值口径不一致", loc)
		}
		ok, maxClause, avg, reasons := ShortcutBudgetOK(cs, loc, reg)
		if !ok {
			t.Fatalf("%s 朗读预算超限：%v（单条 %dms 平均新增 %dms）", loc, reasons, maxClause, avg)
		}
	}
}

// 对比表必须四行齐全，described 版四个关键指标都优于 label-only。
func TestCompareRows(t *testing.T) {
	qs := Compare(ShortcutPanel(), NewBindings())
	if len(qs) != 4 {
		t.Fatalf("应有 4 行（2 语言 × 2 版本），实为 %d", len(qs))
	}
	for _, q := range qs {
		if q.Mode == ModeDescribed {
			if q.UnknownPc != 0 {
				t.Fatalf("%s described 版不应有未知快捷键：%.1f%%", q.Loc, q.UnknownPc)
			}
			if q.Mispress != 30 {
				t.Fatalf("%s described 版误按应为 30，实为 %d", q.Loc, q.Mispress)
			}
		} else if q.Mispress != 180 {
			t.Fatalf("%s label-only 版误按应为 180，实为 %d", q.Loc, q.Mispress)
		}
	}
}

// 没有快捷键的控件不得被强行塞入播报。
func TestNoShortcutNotAnnounced(t *testing.T) {
	cs := ShortcutPanel()
	for _, c := range cs {
		if !c.Chord.Zero() {
			continue
		}
		got := Announcement(c, ModeDescribed, LocaleZH, NewBindings())
		if got != c.NameZH {
			t.Fatalf("%s 无快捷键，描述不应变化：%q", c.ID, got)
		}
	}
}

// 审计 CLI 必须全部断言通过，并输出两版对比的关键行。
func TestShortcutCLIPasses(t *testing.T) {
	var b strings.Builder
	if code := RunShortcutCLI(nil, &b); code != 0 {
		t.Fatalf("审计应通过，退出码 %d：\n%s", code, b.String())
	}
	out := b.String()
	for _, want := range []string{
		"必须播报快捷键的控件集合：6 个",
		"60%",
		"180 → 30",
		"Δ = +7780ms",
		"菜单改键后下一次打开即生效",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("审计报告缺少 %q", want)
		}
	}
	if code := RunShortcutCLI([]string{"--lang", "fr"}, &b); code != 2 {
		t.Fatalf("未知语言应返回 2，实为 %d", code)
	}
}
