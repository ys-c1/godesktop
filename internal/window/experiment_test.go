package window

import "testing"

// TestABComparison 用固定确定性语料验证任务给出的对照结论：
// 无校验（且旧字段按新结构解析）时错位占比 70%；
// 迁移+版本/字段校验后，坏快照整体丢弃回默认布局，错位为 0。
func TestABComparison(t *testing.T) {
	r := RunExperiment()

	if r.TotalCases != 1000 {
		t.Fatalf("语料总数应为 1000，实为 %d", r.TotalCases)
	}
	if got := r.Naive.Misplaced; got != 700 {
		t.Fatalf("无校验版错位应为 700（70%%），实为 %d，报告:\n%s", got, r.FormatReport())
	}
	if r.Naive.MisplaceRate != 0.70 {
		t.Fatalf("无校验错位率应为 0.70，实为 %v", r.Naive.MisplaceRate)
	}
	if r.Guarded.Misplaced != 0 {
		t.Fatalf("校验版错位应为 0，实为 %d，报告:\n%s", r.Guarded.Misplaced, r.FormatReport())
	}
	if r.Guarded.Rejected != expCorruptN || r.Guarded.Defaulted != expCorruptN {
		t.Fatalf("校验版应拒绝并回默认 %d 条坏快照，实为 rejected=%d defaulted=%d",
			expCorruptN, r.Guarded.Rejected, r.Guarded.Defaulted)
	}
	if r.Guarded.Restored != expLegacyN+expTopologyN+expCleanN {
		t.Fatalf("校验版应恢复 %d 条合法用例，实为 %d",
			expLegacyN+expTopologyN+expCleanN, r.Guarded.Restored)
	}

	// 类别级结论：三类结构性问题在无校验版全部错位，在校验版各有正确去向。
	wantOutcome := map[string]string{
		"legacy-v0":              "migrated",
		"topology-unplug":        "clamped",
		"clean-v1":               "valid",
		"corrupt-zero-size":      "defaulted",
		"corrupt-future-version": "defaulted",
	}
	for _, row := range r.Guarded.Rows {
		if want, ok := wantOutcome[row.Category]; ok && row.GuardedOutcome != want {
			t.Fatalf("类别 %s 校验版去向应为 %s，实为 %s", row.Category, want, row.GuardedOutcome)
		}
		if row.GuardedMisplaced != 0 {
			t.Fatalf("类别 %s 校验版出现 %d 个错位", row.Category, row.GuardedMisplaced)
		}
	}

	h := r.HistoryDemo
	if h.AfterPrune != h.MaxRecords || h.ActiveNow != h.MaxRecords || h.AncientRestored != 0 {
		t.Fatalf("历史上限演示不符合预期: %+v", h)
	}
}

// TestExperimentReportStable 两次运行结果一致（确定性语料）。
func TestExperimentReportStable(t *testing.T) {
	a := RunExperiment()
	b := RunExperiment()
	if a.Naive.Misplaced != b.Naive.Misplaced || a.Guarded.Misplaced != b.Guarded.Misplaced {
		t.Fatal("实验结果不确定")
	}
}
