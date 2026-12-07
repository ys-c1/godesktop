package dropzone

import (
	"fmt"
	"path/filepath"
	"testing"

	"godesktop/internal/recycle"
)

// TestEvaluationMatchesRealService 让 BuildReport 使用的同一套 100 事件语料
// 逐条经过真实 Service（真实文件、真实回收目录），核对推演表中的
// 覆盖次数、改名/跳过次数与确认次数不是纸面数字，而是代码实际产出。
func TestEvaluationMatchesRealService(t *testing.T) {
	cs := DefaultCorpus()
	strategies := []Strategy{StrategyOverwrite, StrategyRename, StrategySkip, StrategyAsk}

	for _, st := range strategies {
		t.Run(string(st), func(t *testing.T) {
			root := t.TempDir()
			bin, err := recycle.New(filepath.Join(root, "recycle"))
			if err != nil {
				t.Fatal(err)
			}
			svc, err := NewService(ServiceConfig{
				TargetDir: filepath.Join(root, "inbox"),
				Bin:       bin,
				Prefs:     NewPolicyStore(""),
				CaseMode:  CaseSensitive,
			})
			if err != nil {
				t.Fatal(err)
			}

			var sum Counts
			recycled := 0
			askCalls := 0
			for i, c := range cs {
				caseDir := filepath.Join(root, "cases", fmt.Sprintf("case-%03d", i))
				writeSrc(t, caseDir, c.Name, "old-"+c.Note)
				src := writeSrc(t, filepath.Join(root, "src", fmt.Sprintf("%s-%03d", st, i)), c.Incoming, "new")

				req := DropRequest{TargetDir: caseDir, Sources: []string{src}}
				if st == StrategyAsk {
					req.Strategy = StrategyAsk
					req.Ask = func(Conflict) (Decision, error) {
						askCalls++
						return TruthResponder(c), nil
					}
				} else {
					req.Strategy = st
				}
				rep, err := svc.Drop(req)
				if err != nil {
					t.Fatalf("case %d 投放失败：%v", i, err)
				}
				sum.Total += rep.Counts.Total
				sum.Place += rep.Counts.Place
				sum.Replace += rep.Counts.Replace
				sum.Rename += rep.Counts.Rename
				sum.Skip += rep.Counts.Skip
				recycled += len(rep.Entries)
			}

			m := Evaluate(st, cs, EvalOptions{RecycleOnOverwrite: true})
			if sum.Total != m.Events {
				t.Fatalf("处理事件数不符：service=%d eval=%d", sum.Total, m.Events)
			}
			if sum.Replace != m.Overwrites {
				t.Fatalf("覆盖次数不符：service=%d eval=%d", sum.Replace, m.Overwrites)
			}
			if sum.Rename != m.Renamed {
				t.Fatalf("改名次数不符：service=%d eval=%d", sum.Rename, m.Renamed)
			}
			if sum.Skip != m.Skipped {
				t.Fatalf("跳过次数不符：service=%d eval=%d", sum.Skip, m.Skipped)
			}
			if recycled != m.Recycled {
				t.Fatalf("回收条数不符：service=%d eval=%d", recycled, m.Recycled)
			}
			if st == StrategyAsk && askCalls != m.Prompts {
				t.Fatalf("弹窗次数不符：service=%d eval=%d", askCalls, m.Prompts)
			}
			if st == StrategyOverwrite && len(bin.List()) != 100 {
				t.Fatalf("回收目录应留 100 条记录，got %d", len(bin.List()))
			}
		})
	}
}
