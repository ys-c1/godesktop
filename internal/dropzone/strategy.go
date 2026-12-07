package dropzone

import (
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
)

// Strategy 是同名冲突的显式处理策略。
//
// 设计约束：零值（空串）不是任何策略，系统绝不静默选择覆盖；
// 没有显式选择或记忆时，规划结果只产出 Ask 动作，由 UI 弹确认。
type Strategy string

const (
	// StrategyAsk 每次遇到同名都弹确认，由用户逐次（或勾选“记住”）决定。
	StrategyAsk Strategy = "ask"
	// StrategyOverwrite 用新文件覆盖目标旧文件；旧文件先移入回收目录，可一键找回。
	StrategyOverwrite Strategy = "overwrite"
	// StrategyRename 自动追加序号改名（"a.jpg" -> "a (1).jpg"），新旧两份都保留。
	StrategyRename Strategy = "rename"
	// StrategySkip 跳过本次同名投放，保留目标已有文件。
	StrategySkip Strategy = "skip"
)

// AllStrategies 是可供设置界面列出的全部显式策略（ask 在前，作为首次默认入口）。
func AllStrategies() []Strategy {
	return []Strategy{StrategyAsk, StrategyRename, StrategyOverwrite, StrategySkip}
}

// Valid 报告策略是否为受支持的显式策略；空串非法（不允许隐式默认覆盖）。
func (s Strategy) Valid() bool {
	switch s {
	case StrategyAsk, StrategyOverwrite, StrategyRename, StrategySkip:
		return true
	default:
		return false
	}
}

// Label 返回面向界面的中文名。
func (s Strategy) Label() string {
	switch s {
	case StrategyAsk:
		return "每次询问"
	case StrategyOverwrite:
		return "覆盖（旧文件进回收）"
	case StrategyRename:
		return "自动改名（保留两份）"
	case StrategySkip:
		return "跳过（保留已有）"
	default:
		return "未选择"
	}
}

// ErrNeedDecision 表示存在尚未获得用户显式决策的同名冲突。
var ErrNeedDecision = errors.New("存在待确认的同名冲突，必须显式选择策略")

// NeedDecisionError 携带完整规划，便于 UI 直接渲染冲突对话框。
type NeedDecisionError struct {
	Plan *Plan
}

func (e *NeedDecisionError) Error() string {
	if e == nil || e.Plan == nil {
		return ErrNeedDecision.Error()
	}
	return fmt.Sprintf("%s：%d 个同名冲突待确认", ErrNeedDecision.Error(), len(e.Plan.Asks))
}

// Unwrap 使 errors.Is(err, ErrNeedDecision) 成立。
func (e *NeedDecisionError) Unwrap() error { return ErrNeedDecision }

// Conflict 描述一次同名冲突。
type Conflict struct {
	// ID 是批次内冲突编号（c1、c2…）。
	ID string
	// TargetDir 是投放目标目录。
	TargetDir string
	// Name 是发生冲突的目标基名（目标侧显示名）。
	Name string
	// Incoming 是本次拖入的源文件路径。
	Incoming string
	// Existing 是目标目录中已存在的文件路径。
	Existing string
	// CaseVariant 为 true 表示两者仅大小写不同（在当前大小写规则下判为同名）。
	CaseVariant bool
	// Sensitive 是本次判定使用的大小写规则。
	Sensitive bool
	// GOOS 是规则来源平台（auto 时为运行平台）。
	GOOS string
	// BatchIndex 是该冲突在批次中的序号（从 0 开始）。
	BatchIndex int
}

// ActionKind 是规划出的单步动作类型。
type ActionKind string

const (
	// ActionPlace 目标无同名，直接投放。
	ActionPlace ActionKind = "place"
	// ActionReplace 覆盖目标旧文件（执行时旧件先入回收）。
	ActionReplace ActionKind = "replace"
	// ActionRename 以追加序号的新名字投放。
	ActionRename ActionKind = "rename"
	// ActionSkip 跳过该文件。
	ActionSkip ActionKind = "skip"
	// ActionAsk 需要 UI 显式决策，执行阶段不得自动落地。
	ActionAsk ActionKind = "ask"
)

// Action 是一个文件的规划动作。
type Action struct {
	Kind     ActionKind
	Source   string // 源文件绝对路径
	Dest     string // 目标绝对路径（place/replace/rename）
	Old      string // 被覆盖的旧文件路径（replace）
	NewName  string // rename 后实际使用的基名
	Conflict *Conflict
	Reason   string
}

// Counts 是一次规划/执行的动作计数。
type Counts struct {
	Total     int
	Place     int
	Replace   int
	Rename    int
	Skip      int
	Ask       int
	Conflicts int
}

// Plan 是整批投放的规划结果。
type Plan struct {
	TargetDir string
	Sensitive bool
	GOOS      string
	Mode      Strategy
	Actions   []Action
	Asks      []Conflict
	Counts    Counts
}

// PlanRequest 是规划入参。
type PlanRequest struct {
	// TargetDir 投放目标目录。
	TargetDir string
	// Sources 本次拖入的源文件路径（按处理顺序）。
	Sources []string
	// Existing 目标目录中已有文件的基名快照；为空时由 Service 读目录。
	Existing []string
	// Mode 本批采用的策略；StrategyAsk 表示逐冲突询问。
	Mode Strategy
	// CaseMode 大小写规则模式，零值按 auto。
	CaseMode CaseMode
}

// Planner 是纯规划器：只依赖名字快照，不触碰文件系统。
// 它同时感知批次内部的同名（三个同名文件依次投放时，
// 后一个会与本批已规划的前一个冲突）。
type Planner struct {
	sensitive bool
	goos      string
	// taken 以比较键记录已被占用的名字，值为该键的显示名。
	taken map[string]string
	seq   int
	batch int // 逐文件调用时的批次内序号
}

// NewPlanner 用目标已有名字快照建规划器。
func NewPlanner(existing []string, mode CaseMode) *Planner {
	cm := mode
	if !cm.Valid() {
		cm = CaseAuto
	}
	sensitive := cm.CaseSensitive()
	goos := "runtime"
	if cm == CaseAuto {
		goos = runtime.GOOS
	} else if sensitive {
		goos = "custom-sensitive"
	} else {
		goos = "custom-insensitive"
	}
	p := &Planner{sensitive: sensitive, goos: goos, taken: map[string]string{}}
	for _, n := range existing {
		base := filepath.Base(n)
		if base == "" || base == "." || base == "/" {
			continue
		}
		key := NameKey(base, sensitive)
		if _, ok := p.taken[key]; !ok {
			p.taken[key] = base
		}
	}
	return p
}

// Sensitive 报告本次使用的大小写规则。
func (p *Planner) Sensitive() bool { return p.sensitive }

// GOOS 报告规则来源标识。
func (p *Planner) GOOS() string { return p.goos }

// Plan 规划整批投放。Mode 非法时按 Ask 处理——绝不默认覆盖。
func (p *Planner) Plan(req PlanRequest) *Plan {
	mode := req.Mode
	if !mode.Valid() {
		mode = StrategyAsk
	}
	plan := &Plan{
		TargetDir: req.TargetDir,
		Sensitive: p.sensitive,
		GOOS:      p.goos,
		Mode:      mode,
	}
	for i, src := range req.Sources {
		plan.Counts.Total++
		action := p.PlanOneAt(src, mode, i, req.TargetDir)
		if action.Conflict != nil {
			plan.Counts.Conflicts++
		}
		plan.Actions = append(plan.Actions, action)
		switch action.Kind {
		case ActionPlace:
			plan.Counts.Place++
		case ActionReplace:
			plan.Counts.Replace++
		case ActionRename:
			plan.Counts.Rename++
		case ActionSkip:
			plan.Counts.Skip++
		case ActionAsk:
			plan.Counts.Ask++
			plan.Asks = append(plan.Asks, *action.Conflict)
		}
	}
	return plan
}

// PlanOne 规划批次中的下一个源文件（序号由规划器自增维护）。
func (p *Planner) PlanOne(src string, mode Strategy, targetDir string) Action {
	idx := p.batch
	p.batch++
	return p.PlanOneAt(src, mode, idx, targetDir)
}

// PlanOneAt 是单个源文件的规划核心：命中已占用名字时生成冲突动作，
// 并按动作类型更新占用表（Ask 不占用，决策后可用新策略重新规划同一源）。
func (p *Planner) PlanOneAt(src string, mode Strategy, index int, targetDir string) Action {
	base := filepath.Base(src)
	key := NameKey(base, p.sensitive)
	existingDisplay, collided := p.taken[key]
	if !collided {
		dest := filepath.Join(targetDir, base)
		p.taken[key] = base
		return Action{Kind: ActionPlace, Source: src, Dest: dest}
	}

	p.seq++
	c := &Conflict{
		ID:          fmt.Sprintf("c%d", p.seq),
		TargetDir:   targetDir,
		Name:        existingDisplay,
		Incoming:    src,
		Existing:    filepath.Join(targetDir, existingDisplay),
		CaseVariant: CaseVariant(existingDisplay, base, p.sensitive),
		Sensitive:   p.sensitive,
		GOOS:        p.goos,
		BatchIndex:  index,
	}
	action := p.planConflict(c, base, mode)
	action.Conflict = c
	if action.Kind == ActionRename {
		p.taken[NameKey(action.NewName, p.sensitive)] = action.NewName
	}
	return action
}

// planConflict 按策略生成冲突动作；Ask 只产出待决策动作，不替用户决定。
func (p *Planner) planConflict(c *Conflict, incomingBase string, mode Strategy) Action {
	switch mode {
	case StrategyOverwrite:
		return Action{
			Kind:   ActionReplace,
			Source: c.Incoming,
			Dest:   c.Existing,
			Old:    c.Existing,
			Reason: "用户选择覆盖：旧文件将先移入回收目录",
		}
	case StrategySkip:
		return Action{
			Kind:   ActionSkip,
			Source: c.Incoming,
			Dest:   c.Existing,
			Reason: "用户选择跳过：保留目标已有文件",
		}
	case StrategyRename:
		newName := UniqueName(incomingBase, func(k string) bool { _, ok := p.taken[k]; return ok }, p.sensitive)
		return Action{
			Kind:    ActionRename,
			Source:  c.Incoming,
			Dest:    filepath.Join(c.TargetDir, newName),
			NewName: newName,
			Reason:  "用户选择自动改名：新旧两份都保留",
		}
	case StrategyAsk:
		return Action{
			Kind:   ActionAsk,
			Source: c.Incoming,
			Dest:   c.Existing,
			Reason: "等待用户显式选择同名策略",
		}
	default:
		// 理论不可达：非法策略已在 Plan 入口回落为 Ask。
		return Action{Kind: ActionAsk, Source: c.Incoming, Dest: c.Existing}
	}
}
