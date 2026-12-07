package dropzone

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Policy 是用户对同名冲突的持久化选择。
//
// 第一次遇到同名时没有记忆，系统必须询问；用户在对话框选择策略并勾选
// “记住我的选择”后，后续投放直接按 Policy.Strategy 执行，不再弹窗。
// 设置窗口可以随时修改或清除记忆。
type Policy struct {
	// Strategy 记住的显式策略；空串表示尚未记住。
	Strategy Strategy `json:"strategy"`
	// Remember 是否启用记忆。false 表示每次都询问。
	Remember bool `json:"remember"`
	// CaseMode 可选的大小写规则覆盖，空/auto 表示按平台。
	CaseMode CaseMode `json:"caseMode,omitempty"`
	// UpdatedAt 最近一次更新时间。
	UpdatedAt time.Time `json:"updatedAt"`
}

// Valid 报告记忆内容是否可直接用于自动执行。
func (p Policy) Valid() bool {
	return p.Remember && p.Strategy.Valid() && p.Strategy != StrategyAsk
}

// PolicyStore 把策略记忆以 JSON 原子落盘；path 为空时只保存在内存。
type PolicyStore struct {
	path string
	mu   sync.Mutex
	p    Policy
}

// NewPolicyStore 建记忆仓库。path 为空表示纯内存（测试或一次性演示）。
func NewPolicyStore(path string) *PolicyStore {
	return &PolicyStore{path: path}
}

// Path 返回落盘路径（内存模式返回空串）。
func (s *PolicyStore) Path() string { return s.path }

// Load 读取记忆。文件不存在时返回零值 Policy 且不报错——
// 这正是“首次使用、尚未选择”的状态，调用方应据此走询问流程。
func (s *PolicyStore) Load() (Policy, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.path == "" {
		return s.p, nil
	}
	data, err := os.ReadFile(s.path)
	if err != nil {
		if os.IsNotExist(err) {
			return Policy{}, nil
		}
		return Policy{}, err
	}
	var p Policy
	if err := json.Unmarshal(data, &p); err != nil {
		return Policy{}, err
	}
	s.p = p
	return p, nil
}

// Get 返回当前缓存的记忆（不读盘）。
func (s *PolicyStore) Get() Policy {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.p
}

// Save 保存记忆并原子写盘（先写临时文件再 rename）。
func (s *PolicyStore) Save(p Policy) error {
	if p.Strategy != "" && !p.Strategy.Valid() {
		return ErrBadStrategy
	}
	if p.UpdatedAt.IsZero() {
		p.UpdatedAt = time.Now()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.p = p
	if s.path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(s.path), ".policy-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o644); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, s.path)
}

// Remember 是 Save 的便捷封装：记住某个具体策略。
func (s *PolicyStore) Remember(strategy Strategy, mode CaseMode) error {
	p := Policy{Strategy: strategy, Remember: true, CaseMode: mode, UpdatedAt: time.Now()}
	return s.Save(p)
}

// Clear 清除记忆（下次同名重新询问）。文件存在时删除。
func (s *PolicyStore) Clear() error {
	s.mu.Lock()
	s.p = Policy{}
	path := s.path
	s.mu.Unlock()
	if path == "" {
		return nil
	}
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}
