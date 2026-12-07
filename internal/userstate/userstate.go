// Package userstate 管用户态数据的落盘位置与按系统账号隔离。
//
// 必须按用户隔离的状态（圈定）：
//   - Config 应用配置：主题、快捷键等个人选择
//   - Layout 窗口布局：快照与恢复，不隔离就会"窗口布局串了"
//   - Token 会话令牌：凭据，切用户时必须一起清除
//
// 可以共享的状态：程序本体、更新包暂存等不含个人选择的只读数据。
//
// 两条硬规则：
//   - 用户目录按系统账号（OS uid）区分，不能用应用自建标识（实例号、
//     灰度哈希用的 "user-1" 之类），否则同一系统账号会被拆开、
//     不同系统账号又可能撞上。
//   - 光隔离目录不够。目录可能被备份还原或误挂，所以令牌文件自带
//     属主账号，属主不符即作废并删除。
package userstate

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"strings"
	"time"

	"godesktop/internal/model"
)

// State 是一次落盘的用户态。
type State struct {
	OwnerUID string            `json:"ownerUid"`
	Config   map[string]string `json:"config"`
	Layout   []model.Window    `json:"layout"`
}

const (
	stateFile = "state.json"
	tokenFile = "session.json"
)

// UIDFunc 返回当前系统账号标识。落盘目录只能按它区分。
type UIDFunc func() string

// CurrentUID 取操作系统账号作为用户标识。
func CurrentUID() string {
	if u, err := user.Current(); err == nil && u.Uid != "" {
		return u.Uid
	}
	return fmt.Sprint(os.Getuid())
}

// Store 是一处用户态落盘位置。
type Store struct {
	dir    string
	uid    string // 当前系统账号；shared 时为空，不做属主校验
	shared bool
}

// NewShared 建不隔离版：所有系统账号共用 base 一个目录。
// 这是出串号的版本，只用于对照。
func NewShared(base string) *Store {
	return &Store{dir: base, shared: true}
}

// NewPerUser 建隔离版：目录为 base/users/<系统账号>。
func NewPerUser(base string, uid UIDFunc) (*Store, error) {
	id := uid()
	if !validUID(id) {
		return nil, fmt.Errorf("%w: 非法系统账号 %q", model.ErrBadOption, id)
	}
	return &Store{dir: filepath.Join(base, "users", id), uid: id}, nil
}

func validUID(id string) bool {
	return id != "" && !strings.ContainsAny(id, "/\\") && !strings.Contains(id, "..")
}

// Dir 返回落盘目录。
func (s *Store) Dir() string { return s.dir }

// Save 把状态写入所属目录。隔离版把属主记为当前系统账号。
func (s *Store) Save(st State) error {
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return err
	}
	if !s.shared {
		st.OwnerUID = s.uid
	}
	b, err := json.Marshal(st)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(s.dir, stateFile), b, 0o600)
}

// Load 读出状态。隔离版校验属主，属主不符视为无状态；
// 不隔离版原样返回，谁后启动谁就看到前一个用户的状态——即串号。
func (s *Store) Load() (State, bool, error) {
	b, err := os.ReadFile(filepath.Join(s.dir, stateFile))
	if errors.Is(err, os.ErrNotExist) {
		return State{}, false, nil
	}
	if err != nil {
		return State{}, false, err
	}
	var st State
	if err := json.Unmarshal(b, &st); err != nil {
		return State{}, false, err
	}
	if !s.shared && st.OwnerUID != s.uid {
		return State{}, false, nil
	}
	return st, true, nil
}

// tokenRecord 是会话令牌的落盘格式，自带属主账号。
type tokenRecord struct {
	OwnerUID string `json:"ownerUid"`
	Token    string `json:"token"`
}

// SaveToken 写会话令牌，属主记为当前系统账号。
func (s *Store) SaveToken(tok string) error {
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return err
	}
	b, err := json.Marshal(tokenRecord{OwnerUID: s.uid, Token: tok})
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(s.dir, tokenFile), b, 0o600)
}

// LoadToken 读会话令牌。属主与当前系统账号不符时删除令牌并返回空：
// 切用户要把会话令牌一起清掉，光隔离目录不够。
func (s *Store) LoadToken() (string, error) {
	b, err := os.ReadFile(filepath.Join(s.dir, tokenFile))
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	var rec tokenRecord
	if err := json.Unmarshal(b, &rec); err != nil {
		return "", err
	}
	if !s.shared && rec.OwnerUID != s.uid {
		_ = s.DropToken()
		return "", nil
	}
	return rec.Token, nil
}

// DropToken 清除会话令牌，检测到系统账号切换时调用。
func (s *Store) DropToken() error {
	err := os.Remove(filepath.Join(s.dir, tokenFile))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

// FirstLaunch 冷启动一次：读状态（应为空）再写入默认状态，返回耗时。
func FirstLaunch(s *Store, def State) (time.Duration, error) {
	start := time.Now()
	if _, _, err := s.Load(); err != nil {
		return 0, err
	}
	if err := s.Save(def); err != nil {
		return 0, err
	}
	return time.Since(start), nil
}
