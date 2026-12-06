//go:build windows

package update

import "os"

// syncDir 在 Windows 上对目录句柄 Sync 意义有限，best-effort 即可；
// rename 的原子性由 NTFS 保证，关键路径上的文件数据已在 atomicWriteFile
// 里 Sync 过。
func syncDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	_ = d.Sync()
	return nil
}

// sameDevice 的 Windows 完整判定需要 GetVolumeInformation；这里保守返回
// true，真正跨卷时 os.Rename 会失败并走切换失败回滚路径。
func sameDevice(a, b string) (bool, error) {
	if _, err := os.Stat(a); err != nil {
		return false, err
	}
	if _, err := os.Stat(b); err != nil {
		return false, err
	}
	return true, nil
}
