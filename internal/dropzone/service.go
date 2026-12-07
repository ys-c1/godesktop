package dropzone

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"

	"godesktop/internal/recycle"
)

// Decision 是用户对一次冲突的显式应答。
type Decision struct {
	// Strategy 本次（及勾选记住时后续）采用的具体策略。
	Strategy Strategy
	// Remember 是否把该策略写入持久记忆，后续批次不再询问。
	Remember bool
	// Cancelled 表示用户取消整批投放；已执行的动作保留。
	Cancelled bool
}

// Asker 是冲突对话框的桥接：真实桌面端由 IPC 异步弹窗实现，
// 测试与演示可注入脚本化应答。
type Asker func(c Conflict) (Decision, error)

// DropRequest 是一次投放请求。
type DropRequest struct {
	// TargetDir 投放目标目录；为空用 Service 默认目录。
	TargetDir string
	// Sources 拖入的源文件路径（按顺序处理，含同批同名）。
	Sources []string
	// Strategy 本次显式策略；为空时读取记忆，仍无记忆则询问。
	Strategy Strategy
	// Remember 本次 Strategy 是否写入记忆。
	Remember bool
	// CaseMode 大小写规则覆盖；零值用 Service 配置。
	CaseMode CaseMode
	// Existing 目标已有文件名快照；为空时实时读目标目录。
	Existing []string
	// Ask 无记忆且策略为 ask 时的逐冲突应答；为空则返回 NeedDecisionError。
	Ask Asker
}

// Report 是一次投放的执行报告。
type Report struct {
	// Actions 实际落地的动作（Ask 已被决策替换）。
	Actions []Action
	// Entries 本次覆盖所产生的回收记录。
	Entries []recycle.Entry
	// Counts 实际动作计数。
	Counts Counts
	// Policy 执行后生效的策略记忆。
	Policy Policy
	// Cancelled 是否被用户取消。
	Cancelled bool
	// Elapsed 耗时。
	Elapsed time.Duration
}

// Service 把规划器、策略记忆、回收目录与文件拷贝串成可执行的投放服务。
type Service struct {
	targetDir string
	bin       *recycle.Bin
	prefs     *PolicyStore
	caseMode  CaseMode

	mu sync.Mutex
}

// ServiceConfig 是 Service 的依赖配置。
type ServiceConfig struct {
	TargetDir string
	Bin       *recycle.Bin
	Prefs     *PolicyStore // 为空时使用纯内存记忆
	CaseMode  CaseMode
}

// NewService 建投放服务；回收目录是覆盖安全的必要依赖。
func NewService(cfg ServiceConfig) (*Service, error) {
	if cfg.TargetDir == "" {
		return nil, fmt.Errorf("投放目标目录为空")
	}
	if cfg.Bin == nil {
		return nil, fmt.Errorf("回收目录未配置：覆盖前必须先移入回收目录")
	}
	prefs := cfg.Prefs
	if prefs == nil {
		prefs = NewPolicyStore("")
	}
	mode := cfg.CaseMode
	if !mode.Valid() {
		mode = CaseAuto
	}
	return &Service{
		targetDir: cfg.TargetDir,
		bin:       cfg.Bin,
		prefs:     prefs,
		caseMode:  mode,
	}, nil
}

// TargetDir 返回默认投放目录。
func (s *Service) TargetDir() string { return s.targetDir }

// Bin 返回回收目录。
func (s *Service) Bin() *recycle.Bin { return s.bin }

// Prefs 返回策略记忆仓库。
func (s *Service) Prefs() *PolicyStore { return s.prefs }

// CaseMode 返回默认大小写模式。
func (s *Service) CaseMode() CaseMode { return s.caseMode }

func (s *Service) effectiveMode(req CaseMode) CaseMode {
	if req.Valid() {
		return req
	}
	return s.caseMode
}

// SnapshotExisting 读取目标目录下全部条目基名，作为同名判定快照。
func (s *Service) SnapshotExisting(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			// 目标目录尚不存在视为空目录，执行时会创建。
			return nil, nil
		}
		return nil, err
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names, nil
}

// resolvePlanMode 决定本次规划使用的策略：
// 显式请求 > 已记忆策略 > Ask（绝不回落覆盖）。
func (s *Service) resolvePlanMode(req DropRequest) (Strategy, error) {
	if req.Strategy != "" {
		if !req.Strategy.Valid() {
			return "", ErrBadStrategy
		}
		return req.Strategy, nil
	}
	p, err := s.prefs.Load()
	if err != nil {
		return "", err
	}
	if p.Valid() {
		return p.Strategy, nil
	}
	return StrategyAsk, nil
}

// Plan 只做规划与预览，不触碰文件、不写记忆。
// 当存在 Ask 动作时，调用方应据此弹出同名策略对话框。
func (s *Service) Plan(req DropRequest) (*Plan, error) {
	if len(req.Sources) == 0 {
		return nil, ErrEmptyBatch
	}
	dir := req.TargetDir
	if dir == "" {
		dir = s.targetDir
	}
	mode, err := s.resolvePlanMode(req)
	if err != nil {
		return nil, err
	}
	existing := req.Existing
	if existing == nil {
		existing, err = s.SnapshotExisting(dir)
		if err != nil {
			return nil, err
		}
	}
	planner := NewPlanner(existing, s.effectiveMode(req.CaseMode))
	return planner.Plan(PlanRequest{
		TargetDir: dir,
		Sources:   req.Sources,
		Existing:  existing,
		Mode:      mode,
		CaseMode:  s.effectiveMode(req.CaseMode),
	}), nil
}

// Drop 执行整批投放。
//
// 无显式策略且无记忆时，先纯规划；若有未决策冲突且未提供 Asker，
// 返回 *NeedDecisionError（此时不做任何文件改动）。提供 Asker 时逐冲突
// 应答；应答携带 Remember 会持久化策略并在本批后续冲突中直接沿用。
func (s *Service) Drop(req DropRequest) (*Report, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	start := time.Now()

	if len(req.Sources) == 0 {
		return nil, ErrEmptyBatch
	}
	dir := req.TargetDir
	if dir == "" {
		dir = s.targetDir
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}

	mode, err := s.resolvePlanMode(req)
	if err != nil {
		return nil, err
	}
	// 显式选择并要求记住：立即落盘，之后所有批次自动沿用。
	// ask 不是可自动执行的记忆（Policy.Valid 也会排除它），无需落盘。
	if req.Strategy != StrategyAsk && req.Strategy.Valid() && req.Remember {
		if err := s.prefs.Save(Policy{
			Strategy:  req.Strategy,
			Remember:  true,
			CaseMode:  s.effectiveMode(req.CaseMode),
			UpdatedAt: time.Now(),
		}); err != nil {
			return nil, err
		}
	}

	existing := req.Existing
	if existing == nil {
		existing, err = s.SnapshotExisting(dir)
		if err != nil {
			return nil, err
		}
	}
	cm := s.effectiveMode(req.CaseMode)

	// 先做一次纯规划：存在待决策冲突且没有应答器时，整体拒绝执行。
	preview := NewPlanner(existing, cm).Plan(PlanRequest{
		TargetDir: dir, Sources: req.Sources, Existing: existing, Mode: mode, CaseMode: cm,
	})
	if preview.Counts.Ask > 0 && req.Ask == nil {
		return nil, &NeedDecisionError{Plan: preview}
	}

	rep := &Report{Policy: s.prefs.Get()}
	planner := NewPlanner(existing, cm)
	for _, src := range req.Sources {
		act := planner.PlanOne(src, mode, dir)

		if act.Kind == ActionAsk {
			if req.Ask == nil || act.Conflict == nil {
				return nil, &NeedDecisionError{Plan: preview}
			}
			d, derr := req.Ask(*act.Conflict)
			if derr != nil {
				return rep, derr
			}
			if d.Cancelled {
				rep.Cancelled = true
				break
			}
			if !d.Strategy.Valid() || d.Strategy == StrategyAsk {
				return rep, fmt.Errorf("冲突 %s 的决策策略非法：%q", act.Conflict.ID, d.Strategy)
			}
			if d.Remember {
				if err := s.prefs.Save(Policy{
					Strategy: d.Strategy, Remember: true, CaseMode: cm, UpdatedAt: time.Now(),
				}); err != nil {
					return rep, err
				}
				rep.Policy = s.prefs.Get()
				mode = d.Strategy // 本批后续同名不再询问
			}
			// Ask 动作未占用名字，用决策策略重新规划同一源文件。
			act = planner.PlanOne(src, d.Strategy, dir)
		}

		entry, eerr := s.execute(act)
		if eerr != nil {
			return rep, eerr
		}
		rep.Actions = append(rep.Actions, act)
		rep.Counts.Total++
		switch act.Kind {
		case ActionPlace:
			rep.Counts.Place++
		case ActionReplace:
			rep.Counts.Replace++
			if entry != nil {
				rep.Entries = append(rep.Entries, *entry)
			}
		case ActionRename:
			rep.Counts.Rename++
		case ActionSkip:
			rep.Counts.Skip++
		}
	}
	rep.Elapsed = time.Since(start)
	return rep, nil
}

// execute 落地单个动作。Replace 严格遵循“先把旧文件挪进回收目录，再放入新文件”。
func (s *Service) execute(a Action) (*recycle.Entry, error) {
	switch a.Kind {
	case ActionSkip:
		return nil, nil
	case ActionPlace, ActionRename:
		if err := copyFile(a.Source, a.Dest); err != nil {
			return nil, fmt.Errorf("投放 %s -> %s：%w", a.Source, a.Dest, err)
		}
		return nil, nil
	case ActionReplace:
		return s.replaceWithRecycle(a)
	case ActionAsk:
		return nil, fmt.Errorf("未决策的冲突不能执行：%s", a.Source)
	default:
		return nil, fmt.Errorf("未知动作类型 %q", a.Kind)
	}
}

// replaceWithRecycle 实现安全覆盖：
//  1. 新文件先拷到目标同目录临时文件（保证后续 rename 同卷原子）；
//  2. 旧文件移入回收目录并写清单；
//  3. 临时文件原子改名到位；
//  4. 任一步失败都尽量把旧件从回收目录找回，绝不静默丢数据。
func (s *Service) replaceWithRecycle(a Action) (*recycle.Entry, error) {
	if err := os.MkdirAll(filepath.Dir(a.Dest), 0o755); err != nil {
		return nil, err
	}
	tmp := a.Dest + fmt.Sprintf(".godesktop-tmp-%d", time.Now().UnixNano())
	if err := copyFile(a.Source, tmp); err != nil {
		_ = os.Remove(tmp)
		return nil, fmt.Errorf("暂存新文件失败：%w", err)
	}

	entry, err := s.bin.MoveIn(a.Old)
	if err != nil {
		_ = os.Remove(tmp)
		return nil, fmt.Errorf("旧文件移入回收目录失败：%w", err)
	}

	if err := os.Rename(tmp, a.Dest); err != nil {
		// 到位失败：把旧件从回收目录恢复回原位，清理临时新文件。
		if _, rerr := s.bin.Restore(entry.ID); rerr != nil {
			return entry, fmt.Errorf("覆盖失败且旧件恢复失败（回收条目 %s）：rename=%v restore=%v", entry.ID, err, rerr)
		}
		_ = os.Remove(tmp)
		return entry, fmt.Errorf("新文件到位失败，旧件已从回收目录恢复：%w", err)
	}
	return entry, nil
}

// copyFile 复制文件内容并保留权限与修改时间。源文件保持不动（投放为导入语义）。
func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	st, err := in.Stat()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, st.Mode().Perm())
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	return os.Chtimes(dst, st.ModTime(), st.ModTime())
}
