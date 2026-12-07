package table

import (
	"fmt"
	"testing"
)

// 这些 golden 数字由确定性语料 + 两臂引擎产出，改动语料/故障规则/标定权重时
// 必须同步评估，而不是随手改断言。口径与 cmd/tablesim、docs 报告一致。
const (
	goldenCorpusSessions  = 67 // 8 手工黄金 + 59 标定配方副本
	goldenRosterCopies    = 59
	goldenLegacyEvents    = 1625
	goldenLegacyWrong     = 780 // 780/1625 = 48.0%，对齐题给“读错列占比四成八”
	goldenPartialWrong    = 164 // 仅首页关联：跨页表头不重复时残留
	goldenAssociatedWrong = 0   // 全量关联后读错列次数
)

// 不关联臂错因分布（合计 780）。
var goldenLegacyReasons = map[string]int{
	"stream-drift":    361, // 跨列格/跳过格导致扁平流列对齐漂移
	"serial-slip":     267, // 无表头标签时数字串串行错位
	"page-label-loss": 152, // 第二页起表头不重复、页标签丢失
}

func TestAnchorConstantAndCorpusShape(t *testing.T) {
	if AnchorWrongRate != 0.48 {
		t.Fatalf("锚点常量应为 0.48，实为 %v", AnchorWrongRate)
	}
	corpus := DefaultCorpus()
	if len(corpus) != goldenCorpusSessions {
		t.Fatalf("语料会话数变化：%d，期望 %d", len(corpus), goldenCorpusSessions)
	}
	if got := len(AnchorSessions()); got != goldenRosterCopies {
		t.Fatalf("配方副本应为 %d，实为 %d", goldenRosterCopies, got)
	}
	copies := 0
	for _, p := range AnchorRoster() {
		copies += p.copies
	}
	if copies != goldenRosterCopies {
		t.Fatalf("配方副本权重合计应为 %d，实为 %d", goldenRosterCopies, copies)
	}
	if len(GoldenSessions()) != 8 {
		t.Fatalf("手工黄金场景应为 8 条，实为 %d", len(GoldenSessions()))
	}
	// 每条黄金场景的关联臂都必须可跑且零错列（在下面的测试里逐条断言）。
}

func TestLegacyArmReproducesAnchor48(t *testing.T) {
	s := RunCorpus(DefaultCorpus(), ArmLegacy)
	if s.Events != goldenLegacyEvents || s.Wrong != goldenLegacyWrong {
		t.Fatalf("基线 golden 数字变化：E=%d W=%d（期望 E=%d W=%d）",
			s.Events, s.Wrong, goldenLegacyEvents, goldenLegacyWrong)
	}
	if rate := fmt.Sprintf("%.1f%%", s.WrongRate()*100); rate != "48.0%" {
		t.Fatalf("不关联臂错列率应对齐锚点 48.0%%，实为 %s（%d/%d）", rate, s.Wrong, s.Events)
	}
	if s.WrongRate() != 0.48 { // 780/1625 恰为 0.48
		t.Fatalf("780/1625 应精确等于 0.48，实为 %.12f", s.WrongRate())
	}
	if len(s.ByReason) != len(goldenLegacyReasons) {
		t.Fatalf("错因分类数变化：%v", s.ByReason)
	}
	sum := 0
	for reason, want := range goldenLegacyReasons {
		got := s.ByReason[reason]
		if got != want {
			t.Fatalf("错因 %s golden 应为 %d，实为 %d", reason, want, got)
		}
		sum += got
	}
	if sum != s.Wrong {
		t.Fatalf("错因计数合计 %d 与错列总数 %d 不符", sum, s.Wrong)
	}
}

func TestAssociatedArmZeroWrongOnFullCorpus(t *testing.T) {
	s := RunCorpus(DefaultCorpus(), ArmAssociated)
	if s.Events != goldenLegacyEvents {
		t.Fatalf("关联臂事件数应与基线同口径：%d", s.Events)
	}
	if s.Wrong != goldenAssociatedWrong {
		var ids []string
		for _, d := range s.Details {
			ids = append(ids, fmt.Sprintf("%s/%s", d.SessionID, d.CellID))
		}
		t.Fatalf("全量关联后必须零读错列，实为 %d 次：%v", s.Wrong, ids)
	}
	// 关联臂的每条朗读都必须携带行列位置与表头链（契约级断言）。
	for _, sess := range DefaultCorpus() {
		for _, r := range RunSession(sess, ArmAssociated) {
			u := r.Utterance
			if u.Row <= 0 || u.Col != r.Event.TruthCol {
				t.Fatalf("关联朗读坐标与真值不符：cell=%s u=(%d,%d) truthCol=%d text=%q",
					r.Event.Cell.ID, u.Row, u.Col, r.Event.TruthCol, u.Text)
			}
			if len(u.Headers) == 0 {
				t.Fatalf("关联朗读缺少表头链：%s", u.Text)
			}
			if !u.Associated {
				t.Fatalf("关联臂朗读必须标记 Associated：%s", u.Text)
			}
		}
	}
}

func TestPartialArmShowsPageRepeatContribution(t *testing.T) {
	p := RunCorpus(DefaultCorpus(), ArmPartial)
	if p.Wrong != goldenPartialWrong {
		t.Fatalf("仅首页关联臂 golden 错列应为 %d，实为 %d", goldenPartialWrong, p.Wrong)
	}
	if p.Wrong >= goldenLegacyWrong || p.Wrong <= goldenAssociatedWrong {
		t.Fatalf("三臂代价关系应满足 0(关联) < %d(部分) < %d(不关联)", p.Wrong, goldenLegacyWrong)
	}
	if p.ByReason["page-label-loss"] != 152 {
		t.Fatalf("仅首页关联时跨页页标签丢失应残留 152 次，实为 %d", p.ByReason["page-label-loss"])
	}
	// 过渡臂残留的错全部来自第 2 页及以后（首页已关联）。
	for _, d := range p.Details {
		if d.Page < 2 {
			t.Fatalf("首页已建立关联，不应在过渡臂出错：%+v", d)
		}
	}
}

func TestThreeArmMonotonicAndSameEvents(t *testing.T) {
	l, p, a := Compare(DefaultCorpus())
	if l.Events != p.Events || p.Events != a.Events {
		t.Fatalf("三臂必须跑同一批事件：%d/%d/%d", l.Events, p.Events, a.Events)
	}
	if !(a.Wrong == 0 && p.Wrong == goldenPartialWrong && l.Wrong == goldenLegacyWrong) {
		t.Fatalf("三臂 golden 数字不符：legacy=%d partial=%d associated=%d", l.Wrong, p.Wrong, a.Wrong)
	}
}

func TestCanonicalBookVerification(t *testing.T) {
	b := CanonicalBook()
	if ids := b.MandatoryCellIDs(); len(ids) != 60 {
		t.Fatalf("标准书必关联集合应为 60，实为 %d", len(ids))
	}
	sess := CanonicalSession()
	lr := RunSession(sess, ArmLegacy)
	ar := RunSession(sess, ArmAssociated)
	lw := 0
	for _, r := range lr {
		if r.Wrong {
			lw++
		}
	}
	if len(lr) != 60 || lw != 20 {
		t.Fatalf("标准书不关联臂应为 60 事件 20 错列，实为 E=%d W=%d", len(lr), lw)
	}
	if len(ar) != 60 {
		t.Fatalf("标准书关联臂事件数应为 60，实为 %d", len(ar))
	}
	for _, r := range ar {
		if r.Wrong {
			t.Fatalf("标准书关联后不应有错列：%s", r.Event.Cell.ID)
		}
	}
	// 题述核心单元格的两版朗读对照。
	p2 := b.Pages()[1]
	cell := p2.CellAt(3, 4)
	if got := p2.SpeakFlat(cell).Text; got != "98760.5" {
		t.Fatalf("不关联版只念数字：%q", got)
	}
	want := "第2页（共3页），第3行第4列，成交额(元)：98760.5"
	if got := p2.SpeakAssociated(cell).Text; got != want {
		t.Fatalf("关联版朗读不符：\n got %q\nwant %q", got, want)
	}
}

func TestGoldenSessionsEachAssociatedZero(t *testing.T) {
	wantLegacy := map[string]int{
		"canonical-window-metrics": 20,
		"gold-plain-numbers":       6,
		"gold-page-header-lost":    6,
		"gold-colspan-drift":       7,
		"gold-multi-header":        4,
		"gold-row-header":          8,
		"gold-virtual-skip":        10,
		"gold-wide-column-jump":    8,
	}
	totalLegacy := 0
	for _, s := range GoldenSessions() {
		lr := RunSession(s, ArmLegacy)
		ar := RunSession(s, ArmAssociated)
		lw, aw := 0, 0
		for _, r := range lr {
			if r.Wrong {
				lw++
			}
		}
		for _, r := range ar {
			if r.Wrong {
				aw++
			}
		}
		if aw != 0 {
			t.Fatalf("黄金场景 %s 关联臂仍有 %d 次错列", s.ID, aw)
		}
		if want, ok := wantLegacy[s.ID]; ok && lw != want {
			t.Fatalf("黄金场景 %s 不关联错列 golden 应为 %d，实为 %d", s.ID, want, lw)
		}
		totalLegacy += lw
	}
	if totalLegacy != 69 {
		t.Fatalf("8 黄金场景不关联错列合计应为 69，实为 %d", totalLegacy)
	}
}

func TestCorpusDeterministic(t *testing.T) {
	c := DefaultCorpus()
	s1 := RunCorpus(c, ArmLegacy)
	s2 := RunCorpus(c, ArmLegacy)
	if s1.Wrong != s2.Wrong || len(s1.Details) != len(s2.Details) {
		t.Fatal("同一语料两次运行结果必须完全一致")
	}
	for i := range s1.Details {
		if s1.Details[i] != s2.Details[i] {
			t.Fatalf("第 %d 条错列证据不一致：%+v vs %+v", i, s1.Details[i], s2.Details[i])
		}
	}
	// 配方统计同样确定。
	stats1, _, e1, w1, a1 := RosterStats()
	stats2, _, e2, w2, a2 := RosterStats()
	if e1 != e2 || w1 != w2 || a1 != a2 || len(stats1) != len(stats2) {
		t.Fatal("RosterStats 不确定")
	}
	for i := range stats1 {
		if stats1[i] != stats2[i] {
			t.Fatalf("配方统计第 %d 行不确定：%+v vs %+v", i, stats1[i], stats2[i])
		}
	}
}

func TestOracleDistinguishesWrongAttribution(t *testing.T) {
	// 判分口径 sanity：不关联臂在跨页丢表头场景必须被 oracle 判出错列，
	// 而关联臂逐条 ReportedCol==TruthCol（TestAssociatedArmZeroWrong 已全量断言）。
	s := GoldenSessions()[2] // gold-page-header-lost
	rs := RunSession(s, ArmLegacy)
	wrong := 0
	for _, r := range rs {
		if r.Wrong {
			wrong++
			if r.ReportedCol == r.Event.TruthCol {
				t.Fatal("判分错误：标记 Wrong 但列相同")
			}
		}
	}
	if wrong != 6 {
		t.Fatalf("页头丢失黄金场景应判 6 次错列，实为 %d", wrong)
	}
}
