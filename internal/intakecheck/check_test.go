package intakecheck

import (
	"testing"

	"godesktop/internal/intake"
)

func TestAnchorReproduces51Percent(t *testing.T) {
	corpus := Corpus()
	leg := RunLegacyCorpus(corpus)
	if leg.RosterPasteTotal != RosterPasteTotal {
		t.Fatalf("标定粘贴语料应为 %d，实为 %d", RosterPasteTotal, leg.RosterPasteTotal)
	}
	if leg.RosterPasteFail != RosterPasteLegacyFail {
		t.Fatalf("旧两套入口粘贴失败应标定为 %d，实为 %d", RosterPasteLegacyFail, leg.RosterPasteFail)
	}
	if got := leg.PasteFailRate(); got != AnchorPasteFailRate {
		t.Fatalf("锚点复现应为 %.1f%%，实为 %.4f%%（%d/%d）",
			AnchorPasteFailRate*100, got*100, leg.RosterPasteFail, leg.RosterPasteTotal)
	}
	// 失败结构（只看标定配方）：40 错路由 + 62 静默。
	rosterLeg := RunLegacyCorpus(CalibratedRoster())
	if rosterLeg.WrongRoute != 40 {
		t.Fatalf("配方中文本列表错路由应为 40，实为 %d", rosterLeg.WrongRoute)
	}
	if rosterLeg.Silent != 62 {
		t.Fatalf("配方中文件格式静默失败应为 62，实为 %d", rosterLeg.Silent)
	}
	if leg.WrongRoute < 40 || leg.Silent < 62 {
		t.Fatalf("整份语料的失败结构异常：错路由 %d 静默 %d", leg.WrongRoute, leg.Silent)
	}
}

func TestUnifiedArmZeroDefects(t *testing.T) {
	ch := NewChain()
	uni := RunUnifiedCorpus(ch, Corpus())
	if uni.Defects != 0 {
		for _, r := range uni.Results {
			if r.Defect {
				t.Errorf("统一臂用例 %s（%s）不符合规格：%s", r.ID, r.Op, r.Detail)
			}
		}
		t.Fatalf("统一臂在 %d 个用例上应有 0 个规格缺陷，实为 %d", uni.Total, uni.Defects)
	}
}

func TestBranchCoverageAndReconciliation(t *testing.T) {
	ch := NewChain()
	uni := RunUnifiedCorpus(ch, Corpus())
	leg := RunLegacyCorpus(Corpus())
	rec := Reconcile(uni, leg)

	if rec.BranchCount != intake.BranchCount() || rec.BranchCount != 11 {
		t.Fatalf("分支数应为 11，实为 %d", rec.BranchCount)
	}
	if rec.CoveredBranches != rec.BranchCount {
		rows := BranchLedger(uni)
		for _, row := range rows {
			if row.Hits == 0 {
				t.Errorf("分支 %s（%s）未被任何语料命中", row.Info.ID, row.Info.Title)
			}
		}
		t.Fatalf("分支覆盖应为 %d/%d，实为 %d", rec.BranchCount, rec.BranchCount, rec.CoveredBranches)
	}
	if rec.UnifiedDefects != 0 {
		t.Fatalf("统一后缺陷失败应为 0，实为 %d", rec.UnifiedDefects)
	}
	if rec.Difference != rec.BranchCount-rec.UnifiedDefects {
		t.Fatalf("差值计算不对：%d", rec.Difference)
	}
	if rec.Difference != 11 {
		t.Fatalf("统一后失败 0、分支 11，差值应为 11，实为 %d", rec.Difference)
	}
	if !rec.IdentityOK {
		t.Fatalf("核对恒等式失败：F=%d D=%d B=%d covered=%d",
			rec.UnifiedDefects, rec.Difference, rec.BranchCount, rec.CoveredBranches)
	}
	if !rec.AnchorOK {
		t.Fatalf("51%% 锚点核对未通过：%.1f%%（%d/%d）", rec.AnchorGotRate*100, rec.AnchorFail, rec.AnchorTotal)
	}
}

func TestGoldSymptomScenario(t *testing.T) {
	ch := NewChain()
	// 题述现象用例：旧臂静默，统一臂正确部分接收并保留 exe 文案。
	golds := GoldScenarios()
	var gold *Scenario
	for i := range golds {
		if golds[i].ID == "gold-paste-explorer-mixed" {
			gold = &golds[i]
		}
	}
	if gold == nil {
		t.Fatal("缺少题述现象黄金用例")
	}
	legacy := RunLegacy(*gold)
	if !legacy.Defect || legacy.DefectKind != DefectSilent {
		t.Fatalf("旧两套入口对资源管理器粘贴应静默失败：%+v", legacy)
	}
	uni := RunUnified(ch, *gold)
	if uni.Defect {
		t.Fatalf("统一链应正确处理现象用例：%s", uni.Detail)
	}
	if uni.Accepted != 1 || len(uni.FaultCodes) != 1 || uni.FaultCodes[0] != "ext-rejected" {
		t.Fatalf("现象用例结果不对：%+v", uni)
	}
}

func TestOperationSetCoversAllEntries(t *testing.T) {
	rows := OperationSet()
	if len(rows) < 6 {
		t.Fatalf("必须统一入口的操作集合至少 6 项，实为 %d", len(rows))
	}
	seen := map[Op]bool{}
	for _, r := range rows {
		seen[r.Op] = true
		if r.RouteBranch == "" || r.Unified == "" || r.Legacy == "" {
			t.Fatalf("操作集合行信息不完整：%+v", r)
		}
	}
	for _, op := range []Op{OpDropFiles, OpPasteExplorer, OpPasteText, OpPasteTextFileList, OpKeyboardActivate, OpIPCForward} {
		if !seen[op] {
			t.Fatalf("操作集合缺少 %s", op)
		}
	}
}
