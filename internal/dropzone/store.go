package dropzone

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// 撤销仓库的磁盘布局（StoreDir 根目录）：
//
//	journal.jsonl                 只追加的投放/撤销审计日志
//	batches/<batch-id>/meta.json  批次元数据（条目、哈希、TTL、状态）
//	batches/<batch-id>/payload/<seq>.bin  投放载荷暂存副本（重新投放的唯一字节来源）
//	batches/<batch-id>/prev/<seq>.bin     被覆盖目标的操作前备份（仅覆盖条目）
//
// 载荷与前态备份都只保留到批次 ExpiresAt；PurgeExpired 后整目录删除，
// journal.jsonl 作为审计日志保留（只含路径与哈希，不含文件字节）。

// batchDir 返回某个批次在仓库内的目录。
func batchDir(storeRoot, batchID string) string {
	return filepath.Join(storeRoot, "batches", batchID)
}

// metaPath 返回批次元数据文件路径。
func metaPath(storeRoot, batchID string) string {
	return filepath.Join(batchDir(storeRoot, batchID), "meta.json")
}

// artifactPath 拼出批次内某类工件的绝对路径，rel 形如 "payload/000.bin"。
func artifactPath(storeRoot, batchID, rel string) string {
	return filepath.Join(batchDir(storeRoot, batchID), filepath.FromSlash(rel))
}

// ensureDir 创建目录（含父目录）。
func ensureDir(dir string) error {
	return os.MkdirAll(dir, 0o755)
}

// sha256File 计算文件的 SHA-256 十六进制摘要。
func sha256File(path string) (string, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

// copyFile 把 src 的内容复制到 dst，保留 src 的权限位；返回字节数与摘要。
// 目标通过同目录临时文件 + 原子改名落盘，避免半写文件被读到。
func copyFile(src, dst string, mode os.FileMode, modTimeUnixNano int64) (int64, string, error) {
	in, err := os.Open(src)
	if err != nil {
		return 0, "", err
	}
	defer in.Close()

	if err := ensureDir(filepath.Dir(dst)); err != nil {
		return 0, "", err
	}
	tmp, err := os.CreateTemp(filepath.Dir(dst), ".tmp-*")
	if err != nil {
		return 0, "", err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName) // 改名成功后 Remove 只是 no-op

	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(tmp, h), in)
	if err != nil {
		tmp.Close()
		return 0, "", err
	}
	if err := tmp.Close(); err != nil {
		return 0, "", err
	}
	if mode == 0 {
		mode = 0o644
	}
	if err := os.Chmod(tmpName, mode&0o777); err != nil {
		return 0, "", err
	}
	if modTimeUnixNano > 0 {
		mt := timeFromUnixNano(modTimeUnixNano)
		_ = os.Chtimes(tmpName, mt, mt)
	}
	if err := os.Rename(tmpName, dst); err != nil {
		return 0, "", err
	}
	return n, hex.EncodeToString(h.Sum(nil)), nil
}

// writeFileAtomic 原子写入字节内容（用于元数据之外的小文件场景）。
func writeFileAtomic(path string, data []byte, mode os.FileMode) error {
	if err := ensureDir(filepath.Dir(path)); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if mode == 0 {
		mode = 0o644
	}
	if err := os.Chmod(tmpName, mode&0o777); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}

// dirSize 统计目录下所有普通文件的字节总数。
func dirSize(root string) (int64, error) {
	var total int64
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			if os.IsNotExist(err) {
				return nil
			}
			return err
		}
		if d.IsDir() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		total += info.Size()
		return nil
	})
	return total, err
}

// TreeDigest 对目录做可证明的状态摘要：相对路径 -> "sha256:size:mode"。
// 撤销前后用同一函数比对，即可证明文件树回到操作前状态。目录不存在时返回空摘要。
func TreeDigest(root string) (map[string]string, error) {
	out := map[string]string{}
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			if os.IsNotExist(err) {
				return nil
			}
			return err
		}
		if d.IsDir() || d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		sum, size, err := sha256File(path)
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		out[filepath.ToSlash(rel)] = fmt.Sprintf("%s:%d:%o", sum, size, info.Mode().Perm())
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// DigestEqual 比较两份树摘要是否完全一致。
func DigestEqual(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

// digestKeys 返回排序后的摘要键，便于报告展示差异。
func digestKeys(d map[string]string) []string {
	keys := make([]string, 0, len(d))
	for k := range d {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// uniqueName 在目录中为 base 寻找不冲突的名字：stem (1).ext、stem (2).ext……
func uniqueName(dir, base string) string {
	ext := filepath.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	candidate := base
	for i := 1; ; i++ {
		if _, err := os.Stat(filepath.Join(dir, candidate)); os.IsNotExist(err) {
			return candidate
		}
		candidate = fmt.Sprintf("%s (%d)%s", stem, i, ext)
	}
}
