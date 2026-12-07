package audit

import (
	"fmt"
	"strings"
	"testing"

	"godesktop/internal/narration"
)

// 这些 golden 数字由确定性语料 + 状态机产出，改动语料/策略时必须同步评估，
// 而不是随手改断言。
const (
	goldenCorpusEpisodes = 175 // 8 黄金 + 167 标定配方
	goldenLegacyEligible = 521
	goldenLegacyWrong    = 229 // 229/521 = 44.0%，对齐题给现场锚点
	goldenHotEpisodes    = 58  // 8 黄金 + 50 个高错配配方副本：不打断时每个贡献 1 次旧句错读
)

func TestCorpusShape(t *testing.T) {
	c := DefaultCorpus()
	if len(c) != goldenCorpusEpisodes {
		t.Fatalf("语料片段数变化：%d，期望 %d", len(c), goldenCorpusEpisodes)
	}
	if len(AnchorProfiles()) != 167 {
		t.Fatalf("配方片段应为 167，实为 %d", len(AnchorProfiles()))
	}
	if got := AnchorWrongRate; got != 0.44 {
		t.Fatalf("锚点常量应为 0.44，实为 %v", got)
	}
	// 每个强制场景至少有一条黄金片段。
	mandatory := map[narration.Scenario]bool{}
	for _, ep := range MandatoryEpisodes() {
		mandatory[ep.Kind] = true
	}
	for _, k := range narration.MandatoryScenarios() {
		if !mandatory[k] {
			t.Fatalf("黄金片段缺少强制场景 %s", k)
		}
	}
}

func TestLegacyArmReproducesAnchor(t *testing.T) {
	cfg := narration.DefaultConfig()
	cfg.Mode = narration.ModeLegacy
	s := RunCorpus(DefaultCorpus(), cfg, "legacy")
	if s.Episodes != goldenCorpusEpisodes {
		t.Fatalf("片段数 %d", s.Episodes)
	}
	if s.Eligible != goldenLegacyEligible || s.Wrong != goldenLegacyWrong {
		t.Fatalf("基线 golden 数字变化：E=%d W=%d（期望 E=%d W=%d）",
			s.Eligible, s.Wrong, goldenLegacyEligible, goldenLegacyWrong)
	}
	if rate := s.WrongRate(); fmt.Sprintf("%.1f%%", rate*100) != "44.0%" {
		t.Fatalf("基线错读率应对齐锚点 44.0%%，实为 %.2f%%（%d/%d）", rate*100, s.Wrong, s.Eligible)
	}
}

func TestPolicyArmZeroWrongOnFullCorpus(t *testing.T) {
	s := RunCorpus(DefaultCorpus(), narration.DefaultConfig(), "policy")
	if s.Wrong != 0 {
		var ids []string
		for _, r := range s.Results {
			ids = append(ids, r.StaleWrong...)
		}
		t.Fatalf("交付策略在标定语料上必须零错读，实为 %d 次：%v", s.Wrong, ids)
	}
	if s.PositionedNotices != goldenCorpusEpisodes {
		t.Fatalf("每个片段都应有 1 条带位置通知，实为 %d", s.PositionedNotices)
	}
	if s.Interrupted != goldenCorpusEpisodes {
		t.Fatalf("每个片段应打断 1 条在途旧句，实为打断 %d", s.Interrupted)
	}
	// 朝向延迟必须落在动画+稳定窗口的量级，且 p95 不超过 1s（本模型）。
	if m := MeanMS(s.NoticeLatencyMS); m < 200 || m > 600 {
		t.Fatalf("默认朝向延迟均值异常：%.0fms", m)
	}
	if p95 := PercentileMS(s.NoticeLatencyMS, 0.95); p95 > 800 {
		t.Fatalf("朝向延迟 p95 异常：%dms", p95)
	}
}

func TestMandatoryGoldenScenariosZeroWrong(t *testing.T) {
	cfg := narration.DefaultConfig()
	for _, ep := range MandatoryEpisodes() {
		res := RunEpisode(ep, cfg)
		if res.Wrong != 0 {
			t.Fatalf("强制场景 %s 仍有 %d 次错读：%v", ep.Kind, res.Wrong, res.StaleWrong)
		}
		if res.PositionedNotices != 1 {
			t.Fatalf("%s 应有 1 条带位置通知，实为 %d", ep.Kind, res.PositionedNotices)
		}
		if !res.Finished {
			t.Fatalf("%s 未跑完", ep.Kind)
		}
	}
}

func TestInterruptFalseEndpointCost(t *testing.T) {
	cfg := narration.DefaultConfig()
	cfg.InterruptCurrent = false
	s := RunCorpus(DefaultCorpus(), cfg, "no-cut")
	if s.Wrong != goldenHotEpisodes {
		t.Fatalf("不打断当前句时应恰好留下 %d 次在途旧句错读，实为 %d", goldenHotEpisodes, s.Wrong)
	}
	if s.Interrupted != 0 {
		t.Fatalf("InterruptCurrent=false 不应有打断记录，实为 %d", s.Interrupted)
	}
	// 不打断端点的错读次数必须显著高于交付默认（0），且不超过基线。
	def := RunCorpus(DefaultCorpus(), narration.DefaultConfig(), "default")
	if !(s.Wrong > def.Wrong && s.Wrong < RunCorpus(DefaultCorpus(), legacyConfig(), "legacy").Wrong) {
		t.Fatalf("端点代价关系不对：noCut=%d default=%d legacy=%d", s.Wrong, def.Wrong,
			RunCorpus(DefaultCorpus(), legacyConfig(), "legacy").Wrong)
	}
}

func TestTailCorpusSettleTradeoff(t *testing.T) {
	tail := TailEpisodes()
	if len(tail) != 16 {
		t.Fatalf("尾帧语料应为 16 片段，实为 %d", len(tail))
	}
	interruptsBySettle := map[int]int{}
	for _, settle := range []int{0, 80, 120, 200, 500} {
		cfg := narration.DefaultConfig()
		cfg.SettleMS = settle
		s := RunCorpus(tail, cfg, "tail")
		if s.Wrong != 0 {
			t.Fatalf("SettleMS=%d 尾帧语料出现 %d 次错读", settle, s.Wrong)
		}
		interruptsBySettle[settle] = s.Interrupted
	}
	// 稳定窗口短于尾帧到达时，尾提交在恢复后到达，触发第二轮暂停（更多打断）；
	// 窗口足以合并尾帧时只有首轮打断。
	if interruptsBySettle[0] <= interruptsBySettle[120] {
		t.Fatalf("Settle=0 的重入打断应多于 Settle=120：%d vs %d",
			interruptsBySettle[0], interruptsBySettle[120])
	}
	if interruptsBySettle[120] != len(tail) {
		t.Fatalf("Settle=120 应把尾帧全部合并，打断数=片段数 %d，实为 %d", len(tail), interruptsBySettle[120])
	}
}

func TestSweepCoverageAndInvariants(t *testing.T) {
	rows := Sweep(DefaultCorpus())
	if len(rows) != 18 {
		t.Fatalf("扫描行应为 18（6+3+3+2+4），实为 %d", len(rows))
	}
	var sawNoCutWrong, sawZeroSettle []int
	for _, r := range rows {
		if r.Axis == "InterruptCurrent" && r.Value == "false" {
			sawNoCutWrong = append(sawNoCutWrong, r.Wrong)
		}
		if r.Axis == "SettleMS" {
			sawZeroSettle = append(sawZeroSettle, r.Wrong)
			if r.Wrong != 0 {
				t.Fatalf("SettleMS=%s 政策扫描不应有错读，实为 %d", r.Value, r.Wrong)
			}
		}
	}
	if len(sawNoCutWrong) != 1 || sawNoCutWrong[0] != goldenHotEpisodes {
		t.Fatalf("扫描中 Interrupt=false 行错读应为 %d，实为 %v", goldenHotEpisodes, sawNoCutWrong)
	}
	if len(sawZeroSettle) != 6 {
		t.Fatalf("应有 6 个 Settle 扫描点，实为 %d", len(sawZeroSettle))
	}
}

func TestTranscriptContract(t *testing.T) {
	ep := MandatoryEpisodes()[0] // gold-expand
	res, heard := RunTranscript(ep, narration.DefaultConfig())
	if res.Wrong != 0 {
		t.Fatalf("黄金片段不应错读：%v", res.StaleWrong)
	}
	var notice string
	var sawNewPos bool
	for _, u := range heard {
		if u.Kind == narration.UtterNotice {
			notice = u.Text
		}
		if u.Kind == narration.UtterTraversal && u.ItemID == "d" && u.Row == 1 && u.Col == 4 && u.Start >= 0 {
			sawNewPos = true
		}
	}
	if notice == "" || !strings.Contains(notice, "第1行第4列") {
		t.Fatalf("通知必须含 d 的新行列：%q", notice)
	}
	if !sawNewPos {
		t.Fatal("恢复后的 d 必须按新布局 (1,4) 朗读")
	}
}

func legacyConfig() narration.Config {
	c := narration.DefaultConfig()
	c.Mode = narration.ModeLegacy
	return c
}
