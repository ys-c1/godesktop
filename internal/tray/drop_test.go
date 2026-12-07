package tray

import (
	"reflect"
	"strings"
	"sync"
	"testing"

	"godesktop/internal/accessibility"
	"godesktop/internal/dropzone"
)

// newTestController 建一套主窗口/托盘共用管线的装配，返回托盘控制器、
// 共用管线与内存注册器。
func newTestController(t *testing.T) (*DropController, *dropzone.Pipeline, *MemoryRegistrar, *dropzone.RecordingSink) {
	t.Helper()
	rules := dropzone.DefaultRules()
	sink := dropzone.NewRecordingSink()
	pipe := dropzone.NewPipeline(rules, sink)
	reg := NewMemoryRegistrar()
	c := NewDropController("tray-main", pipe, reg)
	return c, pipe, reg, sink
}

func TestRegisterRecordsSameRulesAsMain(t *testing.T) {
	c, pipe, reg, _ := newTestController(t)
	if c.Registered() {
		t.Fatal("新建控制器不应已注册")
	}
	regRec, err := c.Register()
	if err != nil {
		t.Fatal(err)
	}
	if !c.Registered() {
		t.Fatal("Register 后应为已注册")
	}
	if regRec.Surface != SurfaceTrayIcon || regRec.TargetID != "tray-main" {
		t.Fatalf("注册面/目标不对：%+v", regRec)
	}
	if len(regRec.Payloads) != 1 || regRec.Payloads[0] != PayloadFilePaths {
		t.Fatalf("应注册文件路径载荷：%+v", regRec.Payloads)
	}
	if regRec.RulesFingerprint != pipe.Rules().Fingerprint() {
		t.Fatal("托盘注册记录的规则指纹必须取自共用管线")
	}
	if !reflect.DeepEqual(regRec.AllowExt, pipe.Rules().AllowExtCopy()) {
		t.Fatal("注册白名单应与共用规则一致")
	}
	got, ok := reg.Get(SurfaceTrayIcon)
	if !ok || got.RulesFingerprint != pipe.Rules().Fingerprint() {
		t.Fatalf("注册器应落账托盘目标：%+v ok=%v", got, ok)
	}
	// 重复注册幂等，注册表里仍只有一个托盘面。
	if _, err := c.Register(); err != nil {
		t.Fatal(err)
	}
	if len(reg.Registrations()) != 1 {
		t.Fatalf("同面重复注册应覆盖而非新增：%+v", reg.Registrations())
	}
}

func TestUnregisteredTrayDropIsNoResponse(t *testing.T) {
	c, pipe, _, sink := newTestController(t)
	iconBefore := c.Icon()

	ev := c.Drop([]string{"a.png", "b.exe"})
	if ev.Kind != OutcomeNoResponse {
		t.Fatalf("未注册投放应为 no-response，实得 %s", ev.Kind)
	}
	if len(ev.Accepted) != 0 || len(ev.Rejected) != 0 {
		t.Fatal("未注册时不得做判定")
	}
	if len(pipe.Records()) != 0 {
		t.Fatal("未注册时不得进入共用管线")
	}
	if sink.Count() != 0 {
		t.Fatal("未注册时不得交付任何文件")
	}
	if c.Icon().Color != iconBefore.Color {
		t.Fatal("未注册时图标不应变色")
	}
}

func TestUnregisterStopsResponse(t *testing.T) {
	c, _, reg, _ := newTestController(t)
	if _, err := c.Register(); err != nil {
		t.Fatal(err)
	}
	if err := c.Unregister(); err != nil {
		t.Fatal(err)
	}
	if c.Registered() {
		t.Fatal("注销后 Registered 应为 false")
	}
	if _, ok := reg.Get(SurfaceTrayIcon); ok {
		t.Fatal("注册器中应已移除托盘记录")
	}
	ev := c.Drop([]string{"a.png"})
	if ev.Kind != OutcomeNoResponse {
		t.Fatalf("注销后投放应无响应，实得 %s", ev.Kind)
	}
	if err := c.Unregister(); err == nil {
		t.Fatal("重复注销应返回错误（目标不存在）")
	}
}

func TestIconFeedbackStatesAndA11y(t *testing.T) {
	c, _, _, _ := newTestController(t)
	_, _ = c.Register()

	h := c.DragEnter()
	if h.Color != IconHover || h.Hex != ColorHexHover || !h.Hover {
		t.Fatalf("拖拽进入应变 hover 蓝：%+v", h)
	}
	if got := c.Icon().A11yText(); got == "" || !strings.Contains(got, "悬停") {
		t.Fatalf("hover 无障碍文案不对：%q", got)
	}
	labels := []accessibility.Label{{Control: "tray-icon", Text: c.Icon().A11yText(), Role: "button"}}
	if missing := accessibility.Missing(labels); len(missing) != 0 {
		t.Fatalf("托盘图标缺少可读名称：%v", missing)
	}

	// 全部接受 → 绿。
	ev := c.Drop([]string{"a.png", "b.jpg"})
	if ev.Color != IconAccept || ev.Hex != ColorHexAccept {
		t.Fatalf("全接受应绿色反馈：%+v", ev)
	}
	if got := c.Icon().A11yText(); !strings.Contains(got, "已接收 2 个文件") {
		t.Fatalf("接受文案不对：%q", got)
	}

	// 混合 → 琥珀。
	ev = c.Drop([]string{"a.png", "b.exe"})
	if ev.Color != IconPartial || ev.Hex != ColorHexPartial {
		t.Fatalf("混合批次应琥珀反馈：%+v", ev)
	}
	if got := c.Icon().A11yText(); !strings.Contains(got, "接收 1 个文件") || !strings.Contains(got, "拒绝 1 个") {
		t.Fatalf("部分接收文案不对：%q", got)
	}

	// 全部拒绝 → 红。
	ev = c.Drop([]string{"x.exe", "y.bat"})
	if ev.Color != IconReject || ev.Hex != ColorHexReject {
		t.Fatalf("全拒绝应红色反馈：%+v", ev)
	}
	if got := c.Icon().A11yText(); !strings.Contains(got, "2 个文件均不在支持类型") {
		t.Fatalf("拒绝文案不对：%q", got)
	}

	// 离开/复位回到常态灰。
	if s := c.DragLeave(); s.Color != IconDefault || s.Hex != ColorHexDefault {
		t.Fatalf("DragLeave 应复位：%+v", s)
	}
	if s := c.ResetFeedback(); s.Color != IconDefault {
		t.Fatalf("ResetFeedback 应复位：%+v", s)
	}
}

func TestTenFilesOneBatchSameRules(t *testing.T) {
	c, pipe, _, sink := newTestController(t)
	_, _ = c.Register()

	ten := []string{
		"drop/img01.png", "drop/img02.jpg", "drop/img03.jpeg",
		"drop/img04.gif", "drop/img05.webp", "drop/doc01.pdf",
		"drop/setup.exe", "drop/run.bat", "drop/README", "drop/invoice.pdf.exe",
	}
	ev := c.Drop(ten)
	if ev.Kind != OutcomeHandled {
		t.Fatal("十文件批次应被处理")
	}
	if len(ev.Paths) != 10 {
		t.Fatalf("事件应携带全部 10 个路径，实得 %d", len(ev.Paths))
	}
	if len(ev.Accepted) != 6 || len(ev.Rejected) != 4 {
		t.Fatalf("十文件应 6 接 4 拒，实得 %d/%d：%+v", len(ev.Accepted), len(ev.Rejected), ev)
	}
	if ev.Color != IconPartial {
		t.Fatalf("混合十文件应琥珀色，实得 %s", ev.Color)
	}
	// 整批只进一次管线、一次 sink 交付（不是拆成十个文件各一次）。
	recs := pipe.Records()
	if len(recs) != 1 || len(recs[0].Paths) != 10 {
		t.Fatalf("十文件应作为一个批次一条记录：%+v", recs)
	}
	ds := sink.Deliveries()
	if len(ds) != 1 || len(ds[0].Paths) != 6 {
		t.Fatalf("sink 应一次收到 6 个 Accepted：%+v", ds)
	}

	// 十个全部合法时应全绿、一次交付 10 个。
	allOK := []string{"a.png", "b.jpg", "c.jpeg", "d.gif", "e.webp", "f.pdf",
		"g.PNG", "h.JPG", "i.PDF", "j.png"}
	ev2 := c.Drop(allOK)
	if len(ev2.Accepted) != 10 || len(ev2.Rejected) != 0 || ev2.Color != IconAccept {
		t.Fatalf("十个合法文件应全接受绿色：%+v", ev2)
	}
	if sink.Count() != 6+10 {
		t.Fatalf("sink 累计应收到 16 个文件，实得 %d", sink.Count())
	}
}

// TestTrayAndMainIdenticalVerdicts 直接对十个固定批次做面间 parity：
// 同一 Rules、同一判定函数，托盘控制器与主窗口管线的判定必须逐条一致。
func TestTrayAndMainIdenticalVerdicts(t *testing.T) {
	_, pipe, reg, _ := newTestController(t)
	c := NewDropController("tray-main", pipe, reg)
	_, _ = c.Register()

	for _, b := range corpusBatches() {
		mainRec := pipe.Handle(dropzone.SourceMainWindow, b.Files)
		trayEv := c.Drop(b.Files)
		if !reflect.DeepEqual(mainRec.Verdict.Accepted, trayEv.Accepted) {
			t.Fatalf("批次 %s 接受列表不一致：main=%v tray=%v", b.ID, mainRec.Verdict.Accepted, trayEv.Accepted)
		}
		if !reflect.DeepEqual(mainRec.Verdict.Rejected, trayEv.Rejected) {
			t.Fatalf("批次 %s 拒绝列表不一致：main=%v tray=%v", b.ID, mainRec.Verdict.Rejected, trayEv.Rejected)
		}
		for p, reason := range mainRec.Verdict.Reason {
			if trayEv.Reasons[p] != reason {
				t.Fatalf("批次 %s 路径 %s 拒绝原因不一致：%q vs %q", b.ID, p, reason, trayEv.Reasons[p])
			}
		}
	}
}

// TestReportCountsPinned 把题面要求核对的计数钉死在固定语料上。
func TestReportCountsPinned(t *testing.T) {
	r := RunReport()

	if r.CorpusEvents != 20 || r.TrayEvents != 10 || r.MainEvents != 10 {
		t.Fatalf("语料结构应为 20=10 主+10 托，实得 %d/%d/%d", r.CorpusEvents, r.MainEvents, r.TrayEvents)
	}
	if r.TrayEventShare != 0.5 {
		t.Fatalf("托盘事件占比应为五成，实得 %v", r.TrayEventShare)
	}
	if !r.ParityOK || len(r.ParityMismatches) != 0 {
		t.Fatalf("配对一致性应全过：%v", r.ParityMismatches)
	}

	a := r.Variant("unregistered")
	if a == nil {
		t.Fatal("缺少 unregistered 版本")
	}
	if a.NoResponseEvents != 10 || a.NoResponseRate != 0.5 {
		t.Fatalf("不注册版应 10 次无响应/50%%，实得 %d 次 %.2f%%", a.NoResponseEvents, a.NoResponseRate*100)
	}
	if a.MisDeliveredFiles != 0 {
		t.Fatalf("不注册版没有任何交付，误投放应为 0，实得 %d", a.MisDeliveredFiles)
	}
	trayRowsNoResp := 0
	for _, row := range a.Rows {
		if row.Surface == "tray-icon" && row.Outcome == string(OutcomeNoResponse) {
			trayRowsNoResp++
		}
	}
	if trayRowsNoResp != 10 {
		t.Fatalf("不注册版 10 个托盘事件应全部无响应，实得 %d", trayRowsNoResp)
	}

	b := r.Variant("registered-aligned")
	if b == nil {
		t.Fatal("缺少 registered-aligned 版本")
	}
	if !b.TrayRegistered || !b.RulesAligned {
		t.Fatal("修复版应已注册且规则指纹对齐")
	}
	if b.NoResponseEvents != 0 {
		t.Fatalf("注册后无响应应为 0 次，实得 %d", b.NoResponseEvents)
	}
	if b.MisDeliveredFiles != 0 || b.MisDeliveredEvents != 0 {
		t.Fatalf("同规则同管线误投放应为 0，实得 文件=%d 事件=%d", b.MisDeliveredFiles, b.MisDeliveredEvents)
	}
	for _, row := range b.Rows {
		if !row.MatchesExpected {
			t.Fatalf("修复版行 %s 与权威预期不符：%+v", row.EventID, row)
		}
	}
	// 十文件专项计数。
	if r.TenFileBatch.Files != 10 || r.TenFileBatch.Accepted != 6 || r.TenFileBatch.Rejected != 4 {
		t.Fatalf("十文件专项计数不对：%+v", r.TenFileBatch)
	}
	if !r.TenFileBatch.SingleBatchCall || r.TenFileBatch.IconColor != string(IconPartial) {
		t.Fatalf("十文件应整批一次且琥珀反馈：%+v", r.TenFileBatch)
	}

	c := r.Variant("registered-divergent")
	if c == nil {
		t.Fatal("缺少 registered-divergent 对照版本")
	}
	if c.RulesAligned {
		t.Fatal("对照版规则指纹应分叉")
	}
	if c.NoResponseEvents != 0 {
		t.Fatalf("对照版注册本身应消除无响应，实得 %d", c.NoResponseEvents)
	}
	if c.MisDeliveredFiles != 12 || c.MisDeliveredEvents != 7 {
		t.Fatalf("规则分叉对照应误投放 12 个文件/7 个事件，实得 %d 文件/%d 事件",
			c.MisDeliveredFiles, c.MisDeliveredEvents)
	}

	// 结论字段与各版本一致。
	if r.Conclusion.RegisteredNoResponseEvents != 0 || r.Conclusion.RegisteredMisDeliveredFiles != 0 {
		t.Fatalf("结论计数不对：%+v", r.Conclusion)
	}
	if r.Conclusion.UnregisteredNoResponseEvents != 10 || r.Conclusion.DivergentMisDeliveredFiles != 12 {
		t.Fatalf("结论锚点计数不对：%+v", r.Conclusion)
	}
}

func TestReportDeterministic(t *testing.T) {
	r1 := RunReport()
	r2 := RunReport()
	if !reflect.DeepEqual(r1, r2) {
		t.Fatal("RunReport 两次结果必须完全一致（确定性核对）")
	}
}

func TestConcurrentDropsRace(t *testing.T) {
	c, pipe, _, sink := newTestController(t)
	_, _ = c.Register()

	const goroutines = 64
	const perG = 20
	var wg sync.WaitGroup
	for g := 0; g < goroutines; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for i := 0; i < perG; i++ {
				// 每批 2 个合法文件 + 1 个非法文件。
				ev := c.Drop([]string{"ok.png", "ok.pdf", "bad.exe"})
				if ev.Kind != OutcomeHandled || len(ev.Accepted) != 2 || len(ev.Rejected) != 1 {
					t.Errorf("并发投放判定错误：%+v", ev)
					return
				}
			}
		}(g)
	}
	wg.Wait()

	wantEvents := goroutines * perG
	if len(c.Events()) != wantEvents {
		t.Fatalf("事件日志应有 %d 条，实得 %d", wantEvents, len(c.Events()))
	}
	if len(pipe.Records()) != wantEvents {
		t.Fatalf("管线记录应有 %d 条，实得 %d", wantEvents, len(pipe.Records()))
	}
	if sink.Count() != wantEvents*2 {
		t.Fatalf("sink 应收到 %d 个接受文件，实得 %d", wantEvents*2, sink.Count())
	}
}
