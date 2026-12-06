package autostart

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
)

// FileStore 把用户的自启意图以 JSON 原子写入文件，模拟跨重启保留。
// 重启后新 Manager 用同一路径 LoadWanted，即可在对账时识别“用户开过但系统项丢失”。
type FileStore struct {
	path string
	mu   sync.Mutex
}

// NewFileStore 建文件意图存储；path 通常在配置目录下，如 autostart-intent.json。
func NewFileStore(path string) *FileStore { return &FileStore{path: path} }

type intentRecord struct {
	Wanted bool `json:"wanted"`
}

// LoadWanted 实现 IntentStore；文件不存在时返回 exists=false。
func (s *FileStore) LoadWanted() (bool, bool, error) {
	data, err := os.ReadFile(s.path)
	if os.IsNotExist(err) {
		return false, false, nil
	}
	if err != nil {
		return false, false, err
	}
	var rec intentRecord
	if err := json.Unmarshal(data, &rec); err != nil {
		return false, false, err
	}
	return rec.Wanted, true, nil
}

// SaveWanted 实现 IntentStore：写临时文件再 rename，避免半写状态被重启读到。
func (s *FileStore) SaveWanted(wanted bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(intentRecord{Wanted: wanted}, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, append(data, '\n'), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}
