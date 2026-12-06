//go:build unix

package update

import (
	"os"
	"syscall"
)

// syncDir 刷目录项，保证 rename 后的目录 entry 落盘（断电前可恢复）。
func syncDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}

// sameDevice 比较两个路径所在文件系统的设备号；原子 rename 要求源与目标
// 在同一挂载点（同一设备），否则 rename 会以 EXDEV 失败。
func sameDevice(a, b string) (bool, error) {
	ai, err := os.Stat(a)
	if err != nil {
		return false, err
	}
	bi, err := os.Stat(b)
	if err != nil {
		return false, err
	}
	ad, ok := ai.Sys().(*syscall.Stat_t)
	if !ok {
		return false, nil
	}
	bd, ok := bi.Sys().(*syscall.Stat_t)
	if !ok {
		return false, nil
	}
	return ad.Dev == bd.Dev, nil
}
