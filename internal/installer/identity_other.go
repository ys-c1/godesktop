//go:build !linux

package installer

// fileIdentity 在非 Linux 平台不可用，NewProcProbe 会先因 /proc 缺失报错。
func fileIdentity(path string) (dev, ino uint64, err error) {
	return 0, 0, errProbeUnavailable
}

func sameIdentity(path string, dev, ino uint64) bool { return false }
