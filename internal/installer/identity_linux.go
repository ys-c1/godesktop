//go:build linux

package installer

import "syscall"

// fileIdentity 返回文件所在设备与 inode，作为 /proc 匹配依据。
func fileIdentity(path string) (dev, ino uint64, err error) {
	var st syscall.Stat_t
	if err = syscall.Stat(path, &st); err != nil {
		return 0, 0, err
	}
	return uint64(st.Dev), uint64(st.Ino), nil
}

// sameIdentity 判断路径是否指向同一 inode。
func sameIdentity(path string, dev, ino uint64) bool {
	d, i, err := fileIdentity(path)
	if err != nil {
		return false
	}
	return d == dev && i == ino
}
