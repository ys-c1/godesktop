package dropzone

import (
	"strings"
	"testing"
)

// TestReportHeadlineNumbers 核对策略表中的关键数字必须与推演一致，
// 任何对语料或策略语义的改动都会在这里暴露。
func TestReportHeadlineNumbers(t *testing.T) {
	r := BuildReport()
	if len(r.Corpus) != 100 || r.UnwantedTotal() != 40 || r.WantedTotal() != 60 {
		t.Fatalf("语料校准应为 100 事件 / 40 误覆盖 / 60 更新，got %d/%d/%d",
			len(r.Corpus), r.UnwantedTotal(), r.WantedTotal())
	}

	byStrategy := map[Strategy]Metrics{}
	for _, m := range r.Rows {
		byStrategy[Strategy(m.Strategy)] = m
	}

	over := byStrategy[StrategyOverwrite]
	if over.Overwrites != 100 || over.Recycled != 100 || over.MistakenOverwrite != 40 ||
		over.RecoverableMistake != 40 || over.Prompts != 0 || over.ConfirmRate != 0 {
		t.Fatalf("overwrite 行数字不对：%+v", over)
	}

	legacy := r.LegacyRow
	if legacy.Overwrites != 100 || legacy.MistakenOverwrite != 40 || legacy.Recycled != 0 ||
		legacy.RecoverableMistake != 0 {
		t.Fatalf("旧版覆盖行数字不对：%+v", legacy)
	}

	rename := byStrategy[StrategyRename]
	if rename.Renamed != 100 || rename.Overwrites != 0 || rename.Prompts != 0 {
		t.Fatalf("rename 行数字不对：%+v", rename)
	}

	skip := byStrategy[StrategySkip]
	if skip.Skipped != 100 || skip.MissedUpdate != 60 {
		t.Fatalf("skip 行应跳过 100 且挡下 60 次真更新：%+v", skip)
	}

	ask := byStrategy[StrategyAsk]
	if ask.Prompts != 100 || ask.ConfirmRate != 1 || ask.Overwrites != 60 ||
		ask.Renamed != 40 || ask.MistakenOverwrite != 0 {
		t.Fatalf("ask 行数字不对：%+v", ask)
	}

	// 记住模式：只弹一次（1%），后续按记忆策略自动执行。
	if len(r.RememberRows) != 3 {
		t.Fatalf("应有 3 种记忆变体，got %d", len(r.RememberRows))
	}
	for _, row := range r.RememberRows {
		if row.Metrics.Prompts != 1 || row.Metrics.ConfirmRate != 0.01 {
			t.Fatalf("记住 %s 的弹窗/确认率应为 1 次/1%%：%+v", row.Remembered, row.Metrics)
		}
	}
	var memRename *RememberRow
	for i := range r.RememberRows {
		if r.RememberRows[i].Remembered == StrategyRename {
			memRename = &r.RememberRows[i]
		}
	}
	if memRename == nil || memRename.Metrics.Renamed != 100 {
		t.Fatal("记住 rename 应全部改名")
	}

	// 事故复现：overwrite 2 次覆盖 2 件回收；rename/ask 各 2 次改名。
	inc := map[Strategy]IncidentMetrics{}
	for _, m := range r.IncidentRows {
		inc[m.Mode] = m
	}
	if inc[StrategyOverwrite].Overwrites != 2 || inc[StrategyOverwrite].Recycled != 2 {
		t.Fatalf("事故 overwrite 应为 2 覆盖 2 回收：%+v", inc[StrategyOverwrite])
	}
	if inc[StrategyRename].Renamed != 2 || len(inc[StrategyRename].LandedNames) != 3 {
		t.Fatalf("事故 rename 应为 2 改名：%+v", inc[StrategyRename])
	}
	if inc[StrategyAsk].Prompts != 2 || inc[StrategyAsk].Renamed != 2 {
		t.Fatalf("事故 ask 应询问 2 次并改名 2 次：%+v", inc[StrategyAsk])
	}

	// 平台矩阵：Linux 敏感下大小写变体全部“不同”，Windows/macOS 全部“同名”。
	for _, row := range r.CaseMatrixRows {
		if row.Pair.A == row.Pair.B {
			if !row.LinuxSame || !row.WindowsSame || !row.DarwinSame {
				t.Fatalf("精确同名在所有平台都应冲突：%+v", row)
			}
			continue
		}
		if row.Pair.Desc == "不同名（对照，不应冲突）" {
			if row.LinuxSame || row.WindowsSame || row.DarwinSame {
				t.Fatalf("不同基名不应冲突：%+v", row)
			}
			continue
		}
		if row.LinuxSame {
			t.Errorf("Linux 区分大小写，%q vs %q 不应同名", row.Pair.A, row.Pair.B)
		}
		if !row.WindowsSame || !row.DarwinSame {
			t.Errorf("Windows/macOS 默认不区分，%q vs %q 应同名", row.Pair.A, row.Pair.B)
		}
	}

	// Markdown 报告应包含关键表与数字。
	md := r.RenderMarkdown()
	for _, want := range []string{"覆盖次数", "确认率", "40.0%", "100.0%", "合影 (2).jpg", "恢复"} {
		if !strings.Contains(md, want) {
			t.Errorf("报告 Markdown 缺少 %q", want)
		}
	}
}
