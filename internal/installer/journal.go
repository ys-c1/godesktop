package installer

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

// PendingOp 是一条延后替换记录。
type PendingOp struct {
	Src string `json:"src"` // 暂存区新文件
	Dst string `json:"dst"` // 安装位目标文件
}

// Pending 是落盘的延后清单。重启后只认这份文件，不依赖任何内存状态。
type Pending struct {
	CreatedAt string      `json:"created_at"`
	Attempts  int         `json:"attempts"` // 重启后续装次数，便于排查顽固占用
	Ops       []PendingOp `json:"ops"`
}

// WriteJournal 原子写清单：先写同目录临时文件再 rename，避免写到一半掉电留下半截 JSON。
func WriteJournal(path string, p Pending) error {
	if path == "" || len(p.Ops) == 0 {
		return ErrEmptyJournal
	}
	data, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".pending-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}

// ReadJournal 读回清单。文件不存在时返回 os.ErrNotExist，调用方按无延后任务处理。
func ReadJournal(path string) (Pending, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Pending{}, err
	}
	var p Pending
	if err := json.Unmarshal(data, &p); err != nil {
		return Pending{}, fmt.Errorf("延后清单损坏 %s: %w", path, err)
	}
	if len(p.Ops) == 0 {
		return Pending{}, ErrEmptyJournal
	}
	return p, nil
}

// ErrEmptyJournal 表示清单缺少待处理项。
var ErrEmptyJournal = fmt.Errorf("延后清单为空")
