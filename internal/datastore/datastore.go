// Package datastore 是带版本号的本地数据存储：所有落盘数据都挂在一个数据版本下，
// 旧程序读到更高版本时必须拒绝，而不是按旧结构硬解析后崩溃。
package datastore

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"godesktop/internal/model"
)

// 数据版本相关错误。安装器与回滚编排据此决定“停下等人工”，而不是带病启动。
var (
	// ErrVersionMismatch 磁盘版本与期望版本对不上（最常见的回滚事故来源）。
	ErrVersionMismatch = errors.New("数据版本不匹配")
	// ErrVersionTooNew 磁盘数据比程序新：旧程序读不懂新结构，禁止启动。
	ErrVersionTooNew = errors.New("数据版本高于程序可识别版本")
	// ErrVersionTooOld 磁盘数据比程序旧：必须先走迁移，不允许直接当现版本读。
	ErrVersionTooOld = errors.New("数据版本低于程序版本，需要迁移")
	// ErrChecksum 校验和对不上，文件可能损坏或被外部改动。
	ErrChecksum = errors.New("数据校验和不一致")
	// ErrNoBackup 找不到指定版本的备份。
	ErrNoBackup = errors.New("不存在该版本的数据备份")
)

// Record 是一条业务数据。Kind 区分集合，Data 是该结构体内的 JSON 原文，
// 存储层不关心具体结构，迁移层负责在不同版本间改写 Data。
type Record struct {
	ID   string          `json:"id"`
	Kind string          `json:"kind"`
	Data json.RawMessage `json:"data"`
}

// Data 是一个数据版本下的完整内容。Version 是数据结构版本号（单调递增整数），
// 与程序的发布版本号解耦：一次结构变更才 +1。
type Data struct {
	Version int      `json:"version"`
	Records []Record `json:"records"`
}

// envelope 是落盘外壳，带校验和，避免读到半写或损坏文件还当成功。
type envelope struct {
	Version  int      `json:"version"`
	Checksum string   `json:"checksum"`
	Records  []Record `json:"records"`
}

// Store 管一个数据目录：当前数据 + 各历史版本备份。
type Store struct {
	dir string
}

// New 建存储，目录不存在时惰性创建。
func New(dir string) *Store { return &Store{dir: dir} }

// Dir 返回数据目录。
func (s *Store) Dir() string { return s.dir }

func (s *Store) currentPath() string { return filepath.Join(s.dir, "current.json") }

// backupPath 返回某个版本备份的固定路径。
func (s *Store) backupPath(version int) string {
	return filepath.Join(s.dir, fmt.Sprintf("backup-v%d.json", version))
}

// checksum 对记录内容做稳定哈希（JSON 已由 Marshal 保证键序稳定）。
func checksum(version int, records []Record) string {
	h := sha256.New()
	fmt.Fprintf(h, "v%d|", version)
	b, _ := json.Marshal(records)
	h.Write(b)
	return hex.EncodeToString(h.Sum(nil))
}

// writeAtomic 先写临时文件再改名，避免崩溃留下半截 current.json。
func writeAtomic(path string, env envelope) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(env, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// Save 按当前版本写数据，自动重算校验和。
func (s *Store) Save(d Data) error {
	if d.Version < 1 {
		return fmt.Errorf("%w: 版本号必须 >=1", model.ErrBadOption)
	}
	env := envelope{
		Version:  d.Version,
		Checksum: checksum(d.Version, d.Records),
		Records:  d.Records,
	}
	return writeAtomic(s.currentPath(), env)
}

// LoadRaw 读当前数据并验证校验和，但不做版本判定，供版本检查使用。
func (s *Store) LoadRaw() (Data, error) {
	b, err := os.ReadFile(s.currentPath())
	if err != nil {
		return Data{}, err
	}
	var env envelope
	if err := json.Unmarshal(b, &env); err != nil {
		// 旧版按旧结构解析新文件会在这里炸——把它归一成可读错误，不让进程崩。
		return Data{}, fmt.Errorf("解析数据失败（可能是版本不兼容）: %w", err)
	}
	if checksum(env.Version, env.Records) != env.Checksum {
		return Data{}, ErrChecksum
	}
	return Data{Version: env.Version, Records: env.Records}, nil
}

// Exists 报告当前数据文件是否存在。
func (s *Store) Exists() bool {
	_, err := os.Stat(s.currentPath())
	return err == nil
}

// CheckVersion 是“启动前的版本号校验”。want 是该程序能够识别的数据版本。
//   - 磁盘 == want：通过
//   - 磁盘 > want：ErrVersionTooNew（回滚后旧程序撞上新版数据的典型情形）
//   - 磁盘 < want：ErrVersionTooOld（需要迁移）
//
// 只做校验、不改数据，保证可在回滚前后各调用一次。
func (s *Store) CheckVersion(want int) error {
	d, err := s.LoadRaw()
	if err != nil {
		return err
	}
	switch {
	case d.Version == want:
		return nil
	case d.Version > want:
		return fmt.Errorf("%w: 磁盘 v%d，程序最高识别 v%d", ErrVersionTooNew, d.Version, want)
	default:
		return fmt.Errorf("%w: 磁盘 v%d，程序需要 v%d", ErrVersionTooOld, d.Version, want)
	}
}

// Load 读数据并要求版本精确等于 want，对不上直接返回 ErrVersionMismatch，
// 供“版本对不上就不许启动”的硬闸门使用。
func (s *Store) Load(want int) (Data, error) {
	d, err := s.LoadRaw()
	if err != nil {
		return Data{}, err
	}
	if d.Version != want {
		return Data{}, fmt.Errorf("%w: 磁盘 v%d，期望 v%d", ErrVersionMismatch, d.Version, want)
	}
	return d, nil
}

// BackupSet 在升级前把当前数据整体另存为对应版本的备份，返回该集合，供回滚核对。
func (s *Store) BackupSet() (Data, error) {
	d, err := s.LoadRaw()
	if err != nil {
		return Data{}, err
	}
	env := envelope{
		Version:  d.Version,
		Checksum: checksum(d.Version, d.Records),
		Records:  d.Records,
	}
	if err := writeAtomic(s.backupPath(d.Version), env); err != nil {
		return Data{}, err
	}
	return d, nil
}

// SaveBackup 显式写入一份指定版本的备份（用于回滚演练/测试构造）。
func (s *Store) SaveBackup(d Data) error {
	if d.Version < 1 {
		return fmt.Errorf("%w: 版本号必须 >=1", model.ErrBadOption)
	}
	env := envelope{
		Version:  d.Version,
		Checksum: checksum(d.Version, d.Records),
		Records:  d.Records,
	}
	return writeAtomic(s.backupPath(d.Version), env)
}

// RestoreBackup 取出指定版本的备份并覆盖为当前数据，不做版本假设。
func (s *Store) RestoreBackup(version int) (Data, error) {
	b, err := os.ReadFile(s.backupPath(version))
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return Data{}, fmt.Errorf("%w: v%d", ErrNoBackup, version)
		}
		return Data{}, err
	}
	var env envelope
	if err := json.Unmarshal(b, &env); err != nil {
		return Data{}, err
	}
	if checksum(env.Version, env.Records) != env.Checksum {
		return Data{}, ErrChecksum
	}
	d := Data{Version: env.Version, Records: env.Records}
	if err := s.Save(d); err != nil {
		return Data{}, err
	}
	return d, nil
}

// Count 返回记录条数，用于回滚前后“丢失条数”核对。
func (d Data) Count() int { return len(d.Records) }

// CountKind 返回某个集合的记录条数。
func (d Data) CountKind(kind string) int {
	n := 0
	for _, r := range d.Records {
		if r.Kind == kind {
			n++
		}
	}
	return n
}
