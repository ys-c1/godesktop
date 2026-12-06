package config

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"godesktop/internal/model"
)

func readRand(b []byte) (int, error) { return rand.Read(b) }

// 配置项键名。集中定义，避免散落字符串拼写不一致。
const (
	KeyWindowLayout   = "window_layout"   // 窗口布局/位置恢复
	KeyTrayState      = "tray_state"      // 托盘勾选与启用状态
	KeyIPCPairing     = "ipc_pairing"     // IPC 配对信息
	KeyUpdatePlan     = "update_plan"     // 灰度更新计划
	KeySingleInstance = "single_instance" // 单实例登记
	KeyTheme          = "theme"           // 主题等纯本地偏好
	KeyRecentDocs     = "recent_docs"     // 最近打开记录
)

// exclusiveKeys 是必须在独占锁内写入的配置项集合。
//
// 判定标准：会被两个及以上进程/实例并发写、且写时基于先读再改（读-改-写）
// 的项。这类项若不加锁，后写整段覆盖先写，正是两成丢失的来源。
//
// 纯本地、单进程写的偏好（如 theme）不在集合内，但本实现对整份文件统一取锁，
// 因此它同样在锁保护内——集合的作用是声明并发归属与评审边界，而非放宽保护。
var exclusiveKeys = map[string]bool{
	KeyWindowLayout:   true, // 多窗口/多实例都会回写布局
	KeyTrayState:      true, // 托盘状态随实例状态变化
	KeyIPCPairing:     true, // 配对请求可由对端并发触发
	KeyUpdatePlan:     true, // 更新决策与回滚并发落盘
	KeySingleInstance: true, // 实例抢登天然并发
	KeyRecentDocs:     true, // 多个实例各自追加最近记录
}

// ExclusiveKeys 返回需要独占的配置项集合（副本，防止外部改内部 map）。
func ExclusiveKeys() []string {
	keys := make([]string, 0, len(exclusiveKeys))
	for k := range exclusiveKeys {
		keys = append(keys, k)
	}
	return keys
}

// NeedsExclusive 报告某个配置项是否必须在独占锁内写入。
func NeedsExclusive(key string) bool { return exclusiveKeys[key] }

// Config 是落盘的整份配置，整体读、整体写，不做字段级合并。
type Config struct {
	Version int               `json:"version"`
	Items   map[string]string `json:"items"`
}

// StatsData 是统计的纯数据快照（不含锁，可安全拷贝）。
type StatsData struct {
	WriteCalls      int // 发起的写配置总次数
	AcquireRetries  int // 取锁阶段实际发生的重试次数（每次退避 +1）
	RetryableFail   int // 因锁占用导致、经重试后仍失败的次数
	HardFail        int // 非占用类硬错误次数（IO、编码等）
	SuccessfulWrite int // 成功完成原子替换的次数
}

// Stats 记录写入与取锁重试情况，用于核对“独占后写入失败的重试次数”。
type Stats struct {
	mu sync.Mutex
	StatsData
}

// Snapshot 返回统计数据副本。
func (s *Stats) Snapshot() StatsData {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.StatsData
}

// Store 在独占锁保护下做读-改-写并原子整体替换配置文件。
type Store struct {
	dir    string
	locker *Locker
	stats  *Stats

	seqMu sync.Mutex
	seq   int // 本进程内临时文件序号，保证临时名唯一
}

// NewStore 在 dir 下管理 config.json 与 config.lock。
func NewStore(dir, holder string) (*Store, error) {
	if dir == "" {
		return nil, fmt.Errorf("%w: 配置目录为空", model.ErrBadOption)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	l := NewLocker(dir, holder)
	return &Store{
		dir:    dir,
		locker: l,
		stats:  &Stats{},
	}, nil
}

// Stats 暴露统计，供核对重试次数。
func (s *Store) Stats() *Stats { return s.stats }

// Holder 返回当前持有者标识。
func (s *Store) Holder() string { return s.locker.Holder() }

func (s *Store) configPath() string { return filepath.Join(s.dir, "config.json") }

// tempPath 生成进程内唯一的临时文件名，避免并发写者共用一个 .tmp 互相删掉
// 对方正在写的文件。持有者标识保证跨进程不撞，序号保证同进程不撞。
func (s *Store) tempPath() string {
	s.seqMu.Lock()
	s.seq++
	n := s.seq
	s.seqMu.Unlock()
	return filepath.Join(s.dir, fmt.Sprintf(".config.%s.%d.%s.tmp", sanitize(s.locker.Holder()), n, randomNonce()))
}

// sanitize 把持有者标识里不能进文件名的字符替换掉。
func sanitize(v string) string {
	b := []byte(v)
	for i, c := range b {
		if c == '/' || c == os.PathSeparator || c == ' ' {
			b[i] = '_'
		}
	}
	return string(b)
}

// load 读取整份配置；文件不存在时返回空配置。调用方必须已持锁。
func (s *Store) load() (Config, error) {
	cfg := Config{Version: 1, Items: map[string]string{}}
	data, err := os.ReadFile(s.configPath())
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return cfg, nil
		}
		return cfg, err
	}
	if len(data) == 0 {
		return cfg, nil
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		return cfg, fmt.Errorf("%w: 配置文件损坏: %v", model.ErrBadOption, err)
	}
	if cfg.Items == nil {
		cfg.Items = map[string]string{}
	}
	return cfg, nil
}

// atomicSave 把整份配置写到临时文件，fsync 后 rename 原子替换。
// 替换要么完整生效、要么不生效，杜绝半截文件与整段覆盖交错。
// 调用方必须已持锁。
func (s *Store) atomicSave(cfg Config) error {
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return fmt.Errorf("%w: 编码配置: %v", model.ErrBadOption, err)
	}
	tmp := s.tempPath()
	w, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if _, err := w.Write(data); err != nil {
		w.Close()
		return err
	}
	if err := w.Sync(); err != nil { // 落盘后再改名，崩溃也不丢
		w.Close()
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, s.configPath())
}

// Update 在独占锁内对单个配置项做读-改-写并整体替换。
//
// 流程：取独占锁（带标识+租期，占用则重试）→ 读整份 → 改一项 → 原子替换 →
// 放锁。key 属于独占集合时强制走此路径；集合外的本地项也复用同一把锁，
// 保证整份文件任何时刻只有一个写者。
func (s *Store) Update(key, value string) error {
	if key == "" {
		return fmt.Errorf("%w: 配置键为空", model.ErrBadOption)
	}
	s.stats.mu.Lock()
	s.stats.WriteCalls++
	s.stats.mu.Unlock()

	if err := s.acquireWithStats(); err != nil {
		if errors.Is(err, ErrLocked) {
			s.stats.mu.Lock()
			s.stats.RetryableFail++
			s.stats.mu.Unlock()
		} else {
			s.stats.mu.Lock()
			s.stats.HardFail++
			s.stats.mu.Unlock()
		}
		return err
	}
	defer s.locker.Release()

	cfg, err := s.load()
	if err != nil {
		s.bumpHard()
		return err
	}
	cfg.Items[key] = value
	if err := s.atomicSave(cfg); err != nil {
		s.bumpHard()
		return err
	}

	s.stats.mu.Lock()
	s.stats.SuccessfulWrite++
	s.stats.mu.Unlock()
	return nil
}

// acquireWithStats 取锁并把每次实际退避计入 AcquireRetries。
func (s *Store) acquireWithStats() error {
	// 复用 Locker 的退避循环，但通过包装 sleep 计数。
	origSleep := s.locker.sleep
	s.locker.sleep = func(d time.Duration) {
		s.stats.mu.Lock()
		s.stats.AcquireRetries++
		s.stats.mu.Unlock()
		origSleep(d)
	}
	defer func() { s.locker.sleep = origSleep }()
	return s.locker.Acquire()
}

func (s *Store) bumpHard() {
	s.stats.mu.Lock()
	s.stats.HardFail++
	s.stats.mu.Unlock()
}

// Read 取共享读（同样拿独占锁，保证不读到写一半的状态）后返回某项。
func (s *Store) Read(key string) (string, bool, error) {
	if err := s.acquireWithStats(); err != nil {
		return "", false, err
	}
	defer s.locker.Release()
	cfg, err := s.load()
	if err != nil {
		return "", false, err
	}
	v, ok := cfg.Items[key]
	return v, ok, nil
}
