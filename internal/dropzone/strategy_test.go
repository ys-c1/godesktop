package dropzone

import (
	"errors"
	"testing"
)

func TestStrategyContract(t *testing.T) {
	// 零值与非法值都不是可用策略：系统不得默认覆盖。
	var zero Strategy
	if zero.Valid() {
		t.Fatal("空策略不应合法")
	}
	if (Strategy("overwrite-everything")).Valid() {
		t.Fatal("未知策略不应合法")
	}
	for _, s := range AllStrategies() {
		if !s.Valid() || s.Label() == "" {
			t.Fatalf("策略 %s 应合法且有中文名", s)
		}
	}
}

// TestPlannerThreeSameNamesIncident 复现事故：三个同名文件进空目录，
// 规划器必须感知批次内链式冲突，且任何模式下都不产生“静默覆盖”动作。
func TestPlannerThreeSameNamesIncident(t *testing.T) {
	srcs := IncidentSourceNames()

	t.Run("ask 默认：两个冲突全部待决策", func(t *testing.T) {
		p := NewPlanner(nil, CaseSensitive)
		plan := p.Plan(PlanRequest{TargetDir: "/drop", Sources: srcs, Mode: StrategyAsk})
		if plan.Counts.Total != 3 || plan.Counts.Place != 1 || plan.Counts.Ask != 2 {
			t.Fatalf("计数不对：%+v", plan.Counts)
		}
		if len(plan.Asks) != 2 {
			t.Fatalf("应有 2 个待询问冲突，got %d", len(plan.Asks))
		}
		for _, a := range plan.Actions {
			if a.Kind == ActionReplace {
				t.Fatal("ask 模式规划阶段不得产出覆盖动作")
			}
		}
	})

	t.Run("rename：三份都保留，序号递增", func(t *testing.T) {
		p := NewPlanner(nil, CaseSensitive)
		plan := p.Plan(PlanRequest{TargetDir: "/drop", Sources: srcs, Mode: StrategyRename})
		if plan.Counts.Rename != 2 || plan.Counts.Place != 1 || plan.Counts.Conflicts != 2 {
			t.Fatalf("计数不对：%+v", plan.Counts)
		}
		got := []string{}
		for _, a := range plan.Actions {
			if a.Kind == ActionPlace {
				got = append(got, "合影.jpg")
			} else if a.Kind == ActionRename {
				got = append(got, a.NewName)
			}
		}
		want := []string{"合影.jpg", "合影 (1).jpg", "合影 (2).jpg"}
		if len(got) != 3 || got[0] != want[0] || got[1] != want[1] || got[2] != want[2] {
			t.Fatalf("最终名字不对：%v want %v", got, want)
		}
	})

	t.Run("overwrite：两次替换都指向同一目标", func(t *testing.T) {
		p := NewPlanner(nil, CaseSensitive)
		plan := p.Plan(PlanRequest{TargetDir: "/drop", Sources: srcs, Mode: StrategyOverwrite})
		if plan.Counts.Replace != 2 {
			t.Fatalf("应有 2 次覆盖规划，got %d", plan.Counts.Replace)
		}
		for _, a := range plan.Actions {
			if a.Kind == ActionReplace && a.Old != "/drop/合影.jpg" {
				t.Fatalf("覆盖目标不对：%+v", a)
			}
		}
	})

	t.Run("skip：首个落地，后两个跳过", func(t *testing.T) {
		p := NewPlanner(nil, CaseSensitive)
		plan := p.Plan(PlanRequest{TargetDir: "/drop", Sources: srcs, Mode: StrategySkip})
		if plan.Counts.Place != 1 || plan.Counts.Skip != 2 {
			t.Fatalf("计数不对：%+v", plan.Counts)
		}
	})

	t.Run("非法模式回落 ask 而非覆盖", func(t *testing.T) {
		p := NewPlanner(nil, CaseSensitive)
		plan := p.Plan(PlanRequest{TargetDir: "/drop", Sources: srcs, Mode: Strategy("")})
		if plan.Mode != StrategyAsk || plan.Counts.Ask != 2 {
			t.Fatalf("空模式必须回落询问，got mode=%s counts=%+v", plan.Mode, plan.Counts)
		}
	})
}

func TestPlannerExistingAndCaseVariant(t *testing.T) {
	// 目标已有 photo.JPG；在不区分大小写规则下 photo.jpg 构成冲突，
	// 且冲突被标记为仅大小写差异。
	p := NewPlanner([]string{"Photo.JPG"}, CaseInsensitive)
	plan := p.Plan(PlanRequest{
		TargetDir: "/d", Sources: []string{"/s/photo.jpg"}, Mode: StrategyAsk,
	})
	if plan.Counts.Conflicts != 1 || len(plan.Asks) != 1 {
		t.Fatalf("应检出 1 个冲突：%+v", plan.Counts)
	}
	c := plan.Asks[0]
	if !c.CaseVariant || c.Name != "Photo.JPG" || c.Sensitive {
		t.Fatalf("大小写变体冲突标记不对：%+v", c)
	}

	// 同样的名字在区分大小写规则下不冲突，直接投放。
	p2 := NewPlanner([]string{"Photo.JPG"}, CaseSensitive)
	plan2 := p2.Plan(PlanRequest{
		TargetDir: "/d", Sources: []string{"/s/photo.jpg"}, Mode: StrategyOverwrite,
	})
	if plan2.Counts.Place != 1 || plan2.Counts.Conflicts != 0 {
		t.Fatalf("Linux 规则下大小写不同应视为两个文件：%+v", plan2.Counts)
	}
}

func TestNeedDecisionErrorIs(t *testing.T) {
	err := &NeedDecisionError{Plan: &Plan{Asks: []Conflict{{ID: "c1"}}}}
	if !errors.Is(err, ErrNeedDecision) {
		t.Fatal("NeedDecisionError 应可被 errors.Is 识别为 ErrNeedDecision")
	}
}
