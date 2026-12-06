//go:build unix

package handoff

import (
	"errors"
	"os"
	"syscall"
)

// Lock 是持有 flock 的单实例锁文件句柄。
type Lock struct {
	f *os.File
}

// AcquireLock 在 path 上以非阻塞排他方式加 flock。
// 锁由内核与进程生命周期绑定：进程崩溃/被 kill 后锁自动释放，
// 因此不会留下"僵尸锁"；锁文件本身可长期保留。
func AcquireLock(path string) (*Lock, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, ErrLocked
		}
		return nil, err
	}
	return &Lock{f: f}, nil
}

// Release 解锁并关闭锁文件。
func (l *Lock) Release() error {
	if l == nil || l.f == nil {
		return nil
	}
	_ = syscall.Flock(int(l.f.Fd()), syscall.LOCK_UN)
	return l.f.Close()
}
