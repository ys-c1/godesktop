package glass

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
)

// FileCache 把探测结果以 JSON 落盘，写采用临时文件 + rename 原子替换，
// 避免首屏读到写了一半的缓存。
type FileCache struct {
	path string
	mu   sync.Mutex
}

// NewFileCache 指定缓存文件路径。
func NewFileCache(path string) *FileCache { return &FileCache{path: path} }

// Load 读缓存；文件缺失或内容损坏都视为未命中，不报错。
func (f *FileCache) Load() (*Cached, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	data, err := os.ReadFile(f.path)
	if err != nil {
		return nil, false
	}
	var c Cached
	if err := json.Unmarshal(data, &c); err != nil {
		return nil, false
	}
	return &c, true
}

// Save 原子写缓存。
func (f *FileCache) Save(c *Cached) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := os.MkdirAll(filepath.Dir(f.path), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	tmp := f.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, f.path)
}

// MemCache 是进程内缓存，测试与无盘环境用。
type MemCache struct {
	mu sync.Mutex
	c  *Cached
}

// NewMemCache 建空的内存缓存。
func NewMemCache() *MemCache { return &MemCache{} }

// Load 读内存缓存。
func (m *MemCache) Load() (*Cached, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.c == nil {
		return nil, false
	}
	cp := *m.c
	return &cp, true
}

// Save 写内存缓存。
func (m *MemCache) Save(c *Cached) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := *c
	m.c = &cp
	return nil
}

// prefsFile 是手动开关的落盘格式。
type prefsFile struct {
	GlassOverride string `json:"glass_override"`
}

// FilePrefs 把手动开关持久化到独立 JSON 文件，
// 与能力缓存分开：开关是用户意图，不能被缓存失效清掉。
type FilePrefs struct {
	path string
	mu   sync.Mutex
}

// NewFilePrefs 指定开关文件路径。
func NewFilePrefs(path string) *FilePrefs { return &FilePrefs{path: path} }

// Load 读开关；文件缺失或损坏回落到 auto。
func (p *FilePrefs) Load() Override {
	p.mu.Lock()
	defer p.mu.Unlock()
	data, err := os.ReadFile(p.path)
	if err != nil {
		return OverrideAuto
	}
	var f prefsFile
	if err := json.Unmarshal(data, &f); err != nil {
		return OverrideAuto
	}
	switch Override(f.GlassOverride) {
	case OverrideOn, OverrideOff:
		return Override(f.GlassOverride)
	default:
		return OverrideAuto
	}
}

// Save 原子写开关。
func (p *FilePrefs) Save(o Override) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if err := os.MkdirAll(filepath.Dir(p.path), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(prefsFile{GlassOverride: string(o)}, "", "  ")
	if err != nil {
		return err
	}
	tmp := p.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, p.path)
}

// MemPrefs 是进程内开关存储，测试用。
type MemPrefs struct {
	mu sync.Mutex
	o  Override
}

// NewMemPrefs 建默认 auto 的内存开关。
func NewMemPrefs() *MemPrefs { return &MemPrefs{o: OverrideAuto} }

// Load 读内存开关。
func (m *MemPrefs) Load() Override {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.o == "" {
		return OverrideAuto
	}
	return m.o
}

// Save 写内存开关。
func (m *MemPrefs) Save(o Override) error {
	m.mu.Lock()
	m.o = o
	m.mu.Unlock()
	return nil
}

// 编译期保证实现满足接口。
var (
	_ CacheStore    = (*FileCache)(nil)
	_ CacheStore    = (*MemCache)(nil)
	_ OverrideStore = (*FilePrefs)(nil)
	_ OverrideStore = (*MemPrefs)(nil)
)
