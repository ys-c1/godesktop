package narration

import (
	"strings"
	"testing"
	"time"

	"godesktop/internal/layout"
)

// drive 用 1ms 步长把阅读器跑到结束，并在 commitAt 提交布局。
func drive(t *testing.T, r *Reader, commitAt time.Duration, ch *layout.Change) {
	t.Helper()
	const step = time.Millisecond
	committed := false
	for now := time.Duration(0); now <= 120*time.Second; now += step {
		r.Advance(now)
		if !committed && now >= commitAt {
			r.Commit(ch, commitAt)
			committed = true
		}
		if r.Finished() {
			return
		}
	}
	t.Fatal("阅读器在 120s 虚拟时间内未结束")
}

func headlineLayouts() (*layout.Layout, *layout.Layout, *layout.Change) {
	// 旧 3 列：a b c / d(第2行第1列)；新 4 列：a b c d 全在第 1 行。
	before := layout.Grid("panel", 3, "a", "b", "c", "d")
	after := layout.Grid("panel", 4, "a", "b", "c", "d")
	return before, after, layout.Diff(before, after)
}

func TestPolicyPausesNotifiesAndRebuilds(t *testing.T) {
	before, after, ch := headlineLayouts()
	cfg := DefaultConfig() // InterruptCurrent=true, AnchorLastHeard, ScopeMoved
	rec := &Recorder{}
	r, err := NewReader(cfg, rec)
	if err != nil {
		t.Fatal(err)
	}
	// 已读完 a；正在读 b（已播 300ms）。
	r.Prime(before, 1, 300*time.Millisecond)
	d := r.Trigger(ScenarioExpandCollapse, 240, "expand-btn", ch, 0)
	if !d.Pause {
		t.Fatal("展开场景必须暂停")
	}
	tr := r.Trace()
	if len(tr.Interrupts) != 1 || tr.Interrupts[0].ItemID != "b" {
		t.Fatalf("应打断在途的 b：%+v", tr.Interrupts)
	}
	if tr.Discarded != 2 { // 旧队列剩余 c,d
		t.Fatalf("应丢弃旧断点队列 c,d，实际丢弃 %d", tr.Discarded)
	}

	drive(t, r, 240*time.Millisecond, ch)
	heard := rec.Snapshot()

	var notices []Utterance
	var resumed []Utterance
	for _, u := range heard {
		switch u.Kind {
		case UtterNotice:
			notices = append(notices, u)
		case UtterTraversal:
			if u.Start >= 0 { // 排除 t<0 启动的原在途句
				resumed = append(resumed, u)
			}
		}
	}
	if len(notices) != 1 {
		t.Fatalf("应有 1 条布局通知，实为 %d", len(notices))
	}
	if !notices[0].Positioned {
		t.Fatal("默认通知必须带行列")
	}
	if !strings.Contains(notices[0].Text, "d") || !strings.Contains(notices[0].Text, "第1行第4列") {
		t.Fatalf("通知必须给出 d 的新行列：%s", notices[0].Text)
	}
	// 恢复顺序按新布局、从被打断的 b 重新开始：b,c,d，且 d 用新位置 (1,4)。
	if len(resumed) != 3 || resumed[0].ItemID != "b" || resumed[1].ItemID != "c" || resumed[2].ItemID != "d" {
		var ids []string
		for _, u := range resumed {
			ids = append(ids, u.ItemID)
		}
		t.Fatalf("恢复后应按新顺序从 b 重排：%v", ids)
	}
	last := resumed[2]
	if last.Row != 1 || last.Col != 4 {
		t.Fatalf("恢复朗读的 d 必须是新位置 (1,4)，实为 (%d,%d)", last.Row, last.Col)
	}
	// 新布局里的位置与 after 完全一致。
	for _, u := range resumed {
		p, ok := after.PosOf(u.ItemID)
		if !ok || u.Row != p.Row || u.Col != p.Col {
			t.Fatalf("恢复语句 %s 位置 (%d,%d) 与新布局 %+v 不符", u.ItemID, u.Row, u.Col, p)
		}
	}
	tr = r.Trace()
	if !tr.Released || tr.ResumeStart <= tr.TriggerAt {
		t.Fatalf("轨迹应记录恢复：released=%v resumeAt=%v triggerAt=%v", tr.Released, tr.ResumeStart, tr.TriggerAt)
	}
}

func TestInterruptFalseCompletesStaleUtterance(t *testing.T) {
	before, after, ch := headlineLayouts()
	cfg := DefaultConfig()
	cfg.InterruptCurrent = false // 端点：等当前句读完
	rec := &Recorder{}
	r, err := NewReader(cfg, rec)
	if err != nil {
		t.Fatal(err)
	}
	// 已读完 a,b,c；在途的是 d，且 d 在旧布局位于 (2,1)。
	r.Prime(before, 3, 200*time.Millisecond)
	r.Trigger(ScenarioExpandCollapse, 240, "expand-btn", ch, 0)
	if len(r.Trace().Interrupts) != 0 {
		t.Fatal("InterruptCurrent=false 不应打断")
	}
	drive(t, r, 240*time.Millisecond, ch)

	heard := rec.Snapshot()
	var inflightD *Utterance
	var resumedD *Utterance
	for i := range heard {
		u := heard[i]
		if u.ItemID == "d" {
			if u.Start < 0 {
				inflightD = &heard[i]
			} else if u.Kind == UtterTraversal {
				resumedD = &heard[i]
			}
		}
	}
	if inflightD == nil {
		t.Fatal("应记录 t0 时在途的旧 d 语句")
	}
	if inflightD.Row != 2 || inflightD.Col != 1 {
		t.Fatalf("在途旧句应携带旧位置 (2,1)，实为 (%d,%d)", inflightD.Row, inflightD.Col)
	}
	if inflightD.End <= 0 {
		t.Fatalf("在途句应在动画期间结束：End=%v", inflightD.End)
	}
	if resumedD == nil || resumedD.Row != 1 || resumedD.Col != 4 {
		t.Fatalf("恢复后应按新布局重读 d@(1,4)：%+v", resumedD)
	}
	_ = after
}

func TestLegacyBaselineKeepsStaleOrderAndPosition(t *testing.T) {
	before, _, ch := headlineLayouts()
	cfg := DefaultConfig()
	cfg.Mode = ModeLegacy
	rec := &Recorder{}
	r, err := NewReader(cfg, rec)
	if err != nil {
		t.Fatal(err)
	}
	r.Prime(before, 1, 300*time.Millisecond) // 在途 b，剩余 c,d
	d := r.Trigger(ScenarioExpandCollapse, 240, "expand", ch, 0)
	if d.Pause {
		t.Fatal("legacy 模式不应暂停")
	}
	r.Commit(ch, 240*time.Millisecond) // 应被忽略
	drive(t, r, 240*time.Millisecond, ch)

	heard := rec.Snapshot()
	var notices int
	var lastD *Utterance
	for _, u := range heard {
		if u.Kind == UtterNotice {
			notices++
		}
		if u.ItemID == "d" && u.Kind == UtterTraversal && u.Start >= 0 {
			lastD = &u
		}
	}
	if notices != 0 {
		t.Fatalf("legacy 不应有通知，实为 %d 条", notices)
	}
	if lastD == nil || lastD.Row != 2 || lastD.Col != 1 {
		t.Fatalf("legacy 应继续念旧位置 d@(2,1)，实为 %+v", lastD)
	}
}

func TestNotifyOnlyAnnouncesButKeepsStaleTraversal(t *testing.T) {
	before, _, ch := headlineLayouts()
	cfg := DefaultConfig()
	cfg.Mode = ModeNotifyOnly
	rec := &Recorder{}
	r, err := NewReader(cfg, rec)
	if err != nil {
		t.Fatal(err)
	}
	r.Prime(before, 1, 300*time.Millisecond) // 在途 b，剩余 c,d
	r.Trigger(ScenarioExpandCollapse, 240, "expand", ch, 0)
	drive(t, r, 240*time.Millisecond, ch)

	heard := rec.Snapshot()
	var notice *Utterance
	var staleD *Utterance
	for i := range heard {
		u := heard[i]
		if u.Kind == UtterNotice && notice == nil {
			notice = &heard[i]
		}
		if u.ItemID == "d" && u.Kind == UtterTraversal && u.Start >= 0 {
			staleD = &heard[i]
		}
	}
	if notice == nil || !notice.Positioned || !strings.Contains(notice.Text, "第1行第4列") {
		t.Fatalf("notify-only 应有带新行列的通知：%+v", notice)
	}
	if staleD == nil || staleD.Row != 2 || staleD.Col != 1 {
		t.Fatalf("只通知不暂停时，后续遍历仍念旧位置 d@(2,1)：%+v", staleD)
	}
}

func TestAnchorRestartAndTrigger(t *testing.T) {
	before, _, ch := headlineLayouts()

	// Restart：恢复后第一条遍历是 a（即使触发控件是 d）。
	cfg := DefaultConfig()
	cfg.Resume = AnchorRestart
	rec := &Recorder{}
	r, _ := NewReader(cfg, rec)
	r.Prime(before, 3, 100*time.Millisecond)
	r.Trigger(ScenarioExpandCollapse, 200, "d", ch, 0)
	drive(t, r, 200*time.Millisecond, ch)
	var firstResumed string
	for _, u := range rec.Snapshot() {
		if u.Kind == UtterTraversal && u.Start >= 0 {
			firstResumed = u.ItemID
			break
		}
	}
	if firstResumed != "a" {
		t.Fatalf("Restart 锚点应从 a 开始，实为 %s", firstResumed)
	}

	// Trigger：从触发控件 d 的新位置开始。
	cfg2 := DefaultConfig()
	cfg2.Resume = AnchorTrigger
	rec2 := &Recorder{}
	r2, _ := NewReader(cfg2, rec2)
	r2.Prime(before, 1, 100*time.Millisecond)
	r2.Trigger(ScenarioExpandCollapse, 200, "d", ch, 0)
	drive(t, r2, 200*time.Millisecond, ch)
	var ids []string
	for _, u := range rec2.Snapshot() {
		if u.Kind == UtterTraversal && u.Start >= 0 {
			ids = append(ids, u.ItemID)
		}
	}
	if len(ids) == 0 || ids[0] != "d" {
		t.Fatalf("Trigger 锚点应从 d 开始，实为 %v", ids)
	}
}

func TestScenarioPolicyTable(t *testing.T) {
	cfg := DefaultConfig()
	for _, k := range MandatoryScenarios() {
		d := cfg.Decide(k, 300, nil)
		if !d.Pause {
			t.Fatalf("场景 %s 必须暂停", k)
		}
	}
	for _, k := range []Scenario{ScenarioHover, ScenarioValueTick, ScenarioOpacity} {
		if d := cfg.Decide(k, 500, nil); d.Pause {
			t.Fatalf("场景 %s 无行列变化，不应暂停", k)
		}
	}
	// 未登记兜底：短动画不暂停（即便有重排）；足够时长 + 多项重排才暂停。
	_, _, headline := headlineLayouts()
	if d := cfg.Decide(ScenarioGeneric, 50, headline); d.Pause {
		t.Fatal("短于 MinAnimMS=120 的通用事件不应暂停")
	}
	big := layout.Diff(
		layout.Grid("b", 3, "a", "b", "c", "d", "e", "f", "g", "h"),
		layout.Grid("a", 4, "a", "b", "c", "d", "e", "f", "g", "h"),
	)
	if d := cfg.Decide(ScenarioGeneric, 400, big); !d.Pause {
		t.Fatal("长动画 + 多项重排的通用事件应暂停")
	}
}

func TestConfigValidate(t *testing.T) {
	if err := DefaultConfig().Validate(); err != nil {
		t.Fatalf("默认配置应合法：%v", err)
	}
	bad := DefaultConfig()
	bad.SettleMS = 1001
	if err := bad.Validate(); err == nil {
		t.Fatal("SettleMS 越界应报错")
	}
	bad = DefaultConfig()
	bad.Announce = "verbose"
	if err := bad.Validate(); err == nil {
		t.Fatal("非法 Announce 应报错")
	}
	bad = DefaultConfig()
	bad.Resume = "offset"
	if err := bad.Validate(); err == nil {
		t.Fatal("非法 Resume 应报错")
	}
	if _, err := NewReader(DefaultConfig(), nil); err == nil {
		t.Fatal("缺 Speaker 应报错")
	}
}
