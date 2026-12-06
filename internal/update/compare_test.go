package update

import (
	"testing"
)

// TestRunCompareAnchors 用固定确定性语料锁定题面给出的对照结论：
// 就地覆盖无法启动 17/100=17%；暂存切换 0/100 且全部可在重启恢复后启动；
// 校验失败回滚成功率 100%；切换窗口断电恢复 100%；跨版本旧暂存全部清扫。
func TestRunCompareAnchors(t *testing.T) {
	rep, err := RunCompare()
	if err != nil {
		t.Fatalf("RunCompare: %v", err)
	}

	if rep.FaultModel.AnchorNaiveNoStartRate != 0.17 {
		t.Fatalf("锚点常量应为 0.17，实为 %v", rep.FaultModel.AnchorNaiveNoStartRate)
	}
	if rep.Naive.Cases != ExpCases || rep.Naive.NoStart != 17 {
		t.Fatalf("就地覆盖臂应为 100 例中 17 例无法启动，实为 cases=%d noStart=%d",
			rep.Naive.Cases, rep.Naive.NoStart)
	}
	if rep.Naive.NoStartRate != 0.17 {
		t.Fatalf("就地覆盖无法启动率应为 0.17，实为 %v", rep.Naive.NoStartRate)
	}
	if len(rep.NaiveRows) != 100 {
		t.Fatalf("应有 100 条落点记录，实为 %d", len(rep.NaiveRows))
	}
	// 17 个失败落点必须恰好是最后 17 个关键写入单元。
	for _, row := range rep.NaiveRows {
		wantStartable := row.Index < ExpCriticalStart
		if row.Startable != wantStartable {
			t.Fatalf("落点 %d（%s）启动判定=%v，期望 %v；原因=%s",
				row.Index, row.CrashTarget, row.Startable, wantStartable, row.Reason)
		}
	}

	if rep.Staged.Cases != 100 || rep.Staged.NoStart != 0 {
		t.Fatalf("暂存切换臂应 0 例无法启动，实为 noStart=%d", rep.Staged.NoStart)
	}
	if rep.Staged.RecoveredAfterBoot != 100 {
		t.Fatalf("重启后应全部恢复可启动，实为 %d", rep.Staged.RecoveredAfterBoot)
	}
	if rep.Staged.StagingDirsCleaned != 100 {
		t.Fatalf("应清扫 100 个遗留暂存目录，实为 %d", rep.Staged.StagingDirsCleaned)
	}
	if rep.Staged.ResidueAfterRecovery != 0 {
		t.Fatalf("恢复后不应有暂存残留，实为 %d", rep.Staged.ResidueAfterRecovery)
	}

	if rep.Rollback.Trials != 19*ExpRollbackRepeats {
		t.Fatalf("回滚试验总数应为 %d，实为 %d", 19*ExpRollbackRepeats, rep.Rollback.Trials)
	}
	if rep.Rollback.Succeeded != rep.Rollback.Trials || rep.Rollback.Rate != 1.0 {
		t.Fatalf("校验失败回滚应全部成功：%d/%d rate=%v failures=%v",
			rep.Rollback.Succeeded, rep.Rollback.Trials, rep.Rollback.Rate, rep.Rollback.Failures)
	}
	for kind, n := range rep.Rollback.ByKind {
		if n != ExpRollbackRepeats {
			t.Fatalf("损坏形态 %s 成功次数应为 %d，实为 %d", kind, ExpRollbackRepeats, n)
		}
	}

	if rep.SwitchCrash.Scenarios != 5 || rep.SwitchCrash.Recovered != 5 || rep.SwitchCrash.Rate != 1.0 {
		t.Fatalf("切换窗口断电应 5/5 恢复，实为 %+v", rep.SwitchCrash)
	}
	for _, row := range rep.SwitchCrash.Rows {
		if !row.Recovered {
			t.Fatalf("切换场景 %s 未恢复：got=%s detail=%s", row.Point, row.GotVer, row.Detail)
		}
	}

	cv := rep.CrossVersion
	if cv.StagingPlanted != 4 || cv.StagingRemoved != 4 || !cv.AllStagingGone ||
		cv.ReleasesPlanted != 3 || cv.ReleasesPruned != 2 || cv.KeptRelease != "godesktop-1.2.0-oldrun" ||
		!cv.LiveStartable {
		t.Fatalf("跨版本清扫结果不符: %+v", cv)
	}
}

// TestRunCompareDeterministic 两次运行的文字报告（不含时间戳）必须一致，
// 保证锚点数字来自确定性语料而非随机抖动。
func TestRunCompareDeterministic(t *testing.T) {
	r1, err := RunCompare()
	if err != nil {
		t.Fatal(err)
	}
	r2, err := RunCompare()
	if err != nil {
		t.Fatal(err)
	}
	if r1.FormatReport() != r2.FormatReport() {
		t.Fatal("对照实验两次运行结果不一致")
	}
}
