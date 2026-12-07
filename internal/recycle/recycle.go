// Package recycle 实现覆盖前的旧文件回收目录与一键找回。
//
// 每次同名覆盖前，被替换的旧文件先移动到回收根目录下的独立条目目录，
// 并在 manifest.json 中记录原始路径；回收窗口据此列出条目，
// 用户点击“找回”即可把文件移回原位置（原位置已被占用时自动加后缀）。
package recycle

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Entry 是一条回收记录。
type Entry struct {
	// ID 回收条目编号。
	ID string `json:"id"`
	// OriginalPath 被回收文件的原始绝对路径（覆盖目标）。
	OriginalPath string `json:"originalPath"`
	// Name 文件基名。
	Name string `json:"name"`
	// RecyclePath 回收区内的实际文件路径。
	RecyclePath string `json:"recyclePath"`
	// Size 文件字节数。
	Size int64 `json:"size"`
	// RecycledAt 回收时间。
	RecycledAt time.Time `json:"recycledAt"`
	// Restored 是否已找回。
	Restored bool `json:"restored"`
	// RestoredAt 找回时间。
	RestoredAt *time.Time `json:"restoredAt,omitempty"`
	// RestorePath 实际找回落点（原位置冲突时可能带后缀）。
	RestorePath string `json:"restorePath,omitempty"`
}

// manifest 是落盘清单结构。
type manifest struct {
	Version int      `json:"version"`
	Entries []*Entry `json:"entries"`
}

// Bin 是回收目录。
type Bin struct {
	root string

	mu      sync.Mutex
	entries map[string]*Entry
	order   []string
	seq     int
}

// New 打开（必要时创建）回收目录并加载清单。
func New(root string) (*Bin, error) {
	if strings.TrimSpace(root) == "" {
		return nil, fmt.Errorf("回收目录为空")
	}
	if err := os.MkdirAll(filepath.Join(root, "files"), 0o755); err != nil {
		return nil, err
	}
	b := &Bin{root: root, entries: map[string]*Entry{}}
	if err := b.load(); err != nil {
		return nil, err
	}
	return b, nil
}

// Root 返回回收根目录。
func (b *Bin) Root() string { return b.root }

func (b *Bin) manifestPath() string { return filepath.Join(b.root, "manifest.json") }

func (b *Bin) load() error {
	data, err := os.ReadFile(b.manifestPath())
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	var m manifest
	if err := json.Unmarshal(data, &m); err != nil {
		return fmt.Errorf("回收清单损坏：%w", err)
	}
	for _, e := range m.Entries {
		if e == nil || e.ID == "" {
			continue
		}
		b.entries[e.ID] = e
		b.order = append(b.order, e.ID)
	}
	return nil
}

// persist 在持锁状态下把清单原子写盘。
func (b *Bin) persist() error {
	m := manifest{Version: 1, Entries: make([]*Entry, 0, len(b.order))}
	for _, id := range b.order {
		m.Entries = append(m.Entries, b.entries[id])
	}
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(b.root, ".manifest-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, b.manifestPath())
}

// newID 生成进程内单调且带时间戳的条目编号。
func (b *Bin) newID() string {
	b.seq++
	return "rb-" + strconv.FormatInt(time.Now().UnixNano(), 36) + "-" + strconv.Itoa(b.seq)
}

// MoveIn 把 oldPath 指向的旧文件移入回收目录并登记。
// 返回的 Entry 可用于 Restore。oldPath 不存在时返回错误。
func (b *Bin) MoveIn(oldPath string) (*Entry, error) {
	oldPath = filepath.Clean(oldPath)
	st, err := os.Stat(oldPath)
	if err != nil {
		return nil, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()

	id := b.newID()
	name := filepath.Base(oldPath)
	dir := filepath.Join(b.root, "files", id)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	dst := filepath.Join(dir, name)
	if err := moveTo(oldPath, dst, st.IsDir()); err != nil {
		// 移动失败时清理刚建的条目目录。
		_ = os.RemoveAll(dir)
		return nil, err
	}
	e := &Entry{
		ID:           id,
		OriginalPath: oldPath,
		Name:         name,
		RecyclePath:  dst,
		Size:         st.Size(),
		RecycledAt:   time.Now(),
	}
	b.entries[id] = e
	b.order = append(b.order, id)
	if err := b.persist(); err != nil {
		// 清单写失败：尽量把文件挪回原位，避免“文件进了回收但无记录”。
		_ = moveTo(dst, oldPath, st.IsDir())
		delete(b.entries, id)
		b.order = b.order[:len(b.order)-1]
		_ = os.RemoveAll(dir)
		return nil, err
	}
	cp := *e
	return &cp, nil
}

// List 按回收时间倒序返回全部条目（含已找回记录）。
func (b *Bin) List() []Entry {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([]Entry, 0, len(b.order))
	for _, id := range b.order {
		out = append(out, *b.entries[id])
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].RecycledAt.After(out[j].RecycledAt) })
	return out
}

// Active 返回尚未找回的条目。
func (b *Bin) Active() []Entry {
	all := b.List()
	out := make([]Entry, 0, len(all))
	for _, e := range all {
		if !e.Restored {
			out = append(out, e)
		}
	}
	return out
}

// Get 取一条记录的副本。
func (b *Bin) Get(id string) (Entry, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	e, ok := b.entries[id]
	if !ok {
		return Entry{}, fmt.Errorf("回收条目不存在：%s", id)
	}
	return *e, nil
}

// Restore 把回收条目移回原始路径，返回实际落点。
// 原路径已被新文件占用时，自动改名为 "<名> (恢复 N)<ext>"，绝不覆盖当前文件。
func (b *Bin) Restore(id string) (string, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	e, ok := b.entries[id]
	if !ok {
		return "", fmt.Errorf("回收条目不存在：%s", id)
	}
	if e.Restored {
		return e.RestorePath, nil
	}
	if _, err := os.Stat(e.RecyclePath); err != nil {
		return "", fmt.Errorf("回收文件已不在回收区：%w", err)
	}
	target := e.OriginalPath
	if _, err := os.Stat(target); err == nil {
		target = uniqueRestorePath(target)
	} else if !os.IsNotExist(err) {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return "", err
	}
	if err := moveTo(e.RecyclePath, target, false); err != nil {
		return "", err
	}
	now := time.Now()
	e.Restored = true
	e.RestoredAt = &now
	e.RestorePath = target
	if err := b.persist(); err != nil {
		return "", err
	}
	return target, nil
}

// Purge 物理删除一条回收记录及其文件。
func (b *Bin) Purge(id string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	e, ok := b.entries[id]
	if !ok {
		return fmt.Errorf("回收条目不存在：%s", id)
	}
	if err := os.RemoveAll(filepath.Dir(e.RecyclePath)); err != nil {
		return err
	}
	delete(b.entries, id)
	for i, v := range b.order {
		if v == id {
			b.order = append(b.order[:i], b.order[i+1:]...)
			break
		}
	}
	return b.persist()
}

// Empty 清空回收目录，返回删除的条目数。
func (b *Bin) Empty() (int, error) {
	b.mu.Lock()
	ids := append([]string(nil), b.order...)
	b.mu.Unlock()
	n := 0
	for _, id := range ids {
		if err := b.Purge(id); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

// uniqueRestorePath 在目标已存在时生成不冲突的恢复落点。
func uniqueRestorePath(original string) string {
	dir := filepath.Dir(original)
	base := filepath.Base(original)
	ext := filepath.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	for i := 1; ; i++ {
		cand := filepath.Join(dir, fmt.Sprintf("%s (恢复 %d)%s", stem, i, ext))
		if _, err := os.Stat(cand); os.IsNotExist(err) {
			return cand
		}
	}
}

// moveTo 移动文件或目录；跨设备 rename 失败时对文件退化为复制+删除。
func moveTo(src, dst string, isDir bool) error {
	if err := os.Rename(src, dst); err == nil {
		return nil
	} else if isDir {
		return err
	}
	if err := copyFile(src, dst); err != nil {
		return err
	}
	return os.Remove(src)
}

// copyFile 复制文件内容并保留权限位。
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
