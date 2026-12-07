package api

import (
	"encoding/json"
	"fmt"

	"godesktop/internal/dropzone"
	"godesktop/internal/recycle"
)

// DropConfig 是投放/回收能力的装配配置。
type DropConfig struct {
	// DataDir 存放回收目录（DataDir/recycle）与策略记忆（DataDir/drop-policy.json）。
	DataDir string
	// DropDir 是默认投放目标目录；为空时用 DataDir/inbox。
	DropDir string
	// CaseMode 同名大小写规则，空串按平台 auto。
	CaseMode dropzone.CaseMode
}

// NewDropService 装配投放服务、回收目录与策略记忆。
func NewDropService(cfg DropConfig) (*dropzone.Service, *recycle.Bin, error) {
	if cfg.DataDir == "" {
		return nil, nil, fmt.Errorf("DataDir 不能为空")
	}
	bin, err := recycle.New(cfg.DataDir + "/recycle")
	if err != nil {
		return nil, nil, err
	}
	prefs := dropzone.NewPolicyStore(cfg.DataDir + "/drop-policy.json")
	target := cfg.DropDir
	if target == "" {
		target = cfg.DataDir + "/inbox"
	}
	svc, err := dropzone.NewService(dropzone.ServiceConfig{
		TargetDir: target,
		Bin:       bin,
		Prefs:     prefs,
		CaseMode:  cfg.CaseMode,
	})
	if err != nil {
		return nil, nil, err
	}
	return svc, bin, nil
}

// 以下是 IPC 载荷。渲染进程（窗口）通过这些通道驱动投放、
// 回收窗口的“一键找回”和策略记忆的读取/修改。

type policyPayload struct {
	Strategy string `json:"strategy"`
	Remember bool   `json:"remember"`
	CaseMode string `json:"caseMode,omitempty"`
}

type dropRunPayload struct {
	TargetDir string   `json:"targetDir"`
	Sources   []string `json:"sources"`
	Strategy  string   `json:"strategy"`
	Remember  bool     `json:"remember"`
	CaseMode  string   `json:"caseMode"`
}

type recycleIDPayload struct {
	ID string `json:"id"`
}

type restoreResult struct {
	Path string `json:"path"`
}

type recycleListResult struct {
	Entries []recycle.Entry `json:"entries"`
}

type okResult struct {
	OK bool `json:"ok"`
}

func encode(v any) (string, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func decodePayload[T any](p string) (T, error) {
	var v T
	if p == "" {
		return v, nil
	}
	if err := json.Unmarshal([]byte(p), &v); err != nil {
		return v, fmt.Errorf("IPC 载荷不是合法 JSON：%w", err)
	}
	return v, nil
}

// RegisterDropIPC 在应用路由器上注册投放、策略记忆与回收窗口通道。
// 重复注册由 ipc.Router 拒绝；App.Drop 为空时返回错误。
func (a *App) RegisterDropIPC() error {
	if a.Drop == nil || a.Recycle == nil {
		return fmt.Errorf("投放能力未装配：先调用 NewDropService 并赋给 App.Drop/App.Recycle")
	}

	// drop.policy.get：读取记住的同名策略。
	if err := a.IPC.Register("drop.policy.get", func(string) (string, error) {
		p, err := a.Drop.Prefs().Load()
		if err != nil {
			return "", err
		}
		return encode(p)
	}); err != nil {
		return err
	}

	// drop.policy.set：设置并记住策略（设置窗口保存）。
	if err := a.IPC.Register("drop.policy.set", func(p string) (string, error) {
		req, err := decodePayload[policyPayload](p)
		if err != nil {
			return "", err
		}
		st := dropzone.Strategy(req.Strategy)
		if !st.Valid() {
			return "", fmt.Errorf("%w：%q", dropzone.ErrBadStrategy, req.Strategy)
		}
		mode := dropzone.CaseMode(req.CaseMode)
		if req.CaseMode == "" {
			mode = a.Drop.CaseMode()
		}
		pol := dropzone.Policy{Strategy: st, Remember: req.Remember || st != dropzone.StrategyAsk, CaseMode: mode}
		// ask 不是可自动执行的记忆：Remember 对 ask 无意义，存为不记忆。
		if st == dropzone.StrategyAsk {
			pol.Remember = false
		}
		if err := a.Drop.Prefs().Save(pol); err != nil {
			return "", err
		}
		return encode(pol)
	}); err != nil {
		return err
	}

	// drop.plan：只规划不执行，返回动作与待确认冲突，供弹窗渲染。
	if err := a.IPC.Register("drop.plan", func(p string) (string, error) {
		req, err := decodePayload[dropRunPayload](p)
		if err != nil {
			return "", err
		}
		plan, err := a.Drop.Plan(toDropRequest(req, nil))
		if err != nil {
			return "", err
		}
		return encode(plan)
	}); err != nil {
		return err
	}

	// drop.run：执行投放。无记忆且存在同名冲突时返回 ErrNeedDecision，
	// 渲染层据此弹策略对话框，用户选择后带 strategy/remember 再调一次。
	if err := a.IPC.Register("drop.run", func(p string) (string, error) {
		req, err := decodePayload[dropRunPayload](p)
		if err != nil {
			return "", err
		}
		rep, err := a.Drop.Drop(toDropRequest(req, nil))
		if err != nil {
			return "", err
		}
		return encode(rep)
	}); err != nil {
		return err
	}

	// recycle.list：回收窗口列出全部条目。
	if err := a.IPC.Register("recycle.list", func(string) (string, error) {
		return encode(recycleListResult{Entries: a.Recycle.List()})
	}); err != nil {
		return err
	}

	// recycle.restore：一键找回，返回实际落点。
	if err := a.IPC.Register("recycle.restore", func(p string) (string, error) {
		req, err := decodePayload[recycleIDPayload](p)
		if err != nil {
			return "", err
		}
		path, err := a.Recycle.Restore(req.ID)
		if err != nil {
			return "", err
		}
		return encode(restoreResult{Path: path})
	}); err != nil {
		return err
	}

	// recycle.purge：彻底删除一条回收记录。
	if err := a.IPC.Register("recycle.purge", func(p string) (string, error) {
		req, err := decodePayload[recycleIDPayload](p)
		if err != nil {
			return "", err
		}
		if err := a.Recycle.Purge(req.ID); err != nil {
			return "", err
		}
		return encode(okResult{OK: true})
	}); err != nil {
		return err
	}

	return nil
}

// toDropRequest 把 IPC 载荷转成领域请求；asker 仅进程内直连场景使用，
// IPC 通道下弹窗由渲染层经 drop.plan/drop.run 两阶段完成。
func toDropRequest(p dropRunPayload, ask dropzone.Asker) dropzone.DropRequest {
	return dropzone.DropRequest{
		TargetDir: p.TargetDir,
		Sources:   p.Sources,
		Strategy:  dropzone.Strategy(p.Strategy),
		Remember:  p.Remember,
		CaseMode:  dropzone.CaseMode(p.CaseMode),
		Ask:       ask,
	}
}
