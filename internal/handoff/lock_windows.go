//go:build windows

package handoff

import (
	"errors"
	"os"
	"syscall"
	"unsafe"
)

const (
	lockfileExclusiveLock   = 0x00000002
	lockfileFailImmediately = 0x00000001
	errorLockViolation      = syscall.Errno(33) // ERROR_LOCK_VIOLATION
)

var (
	kernel32         = syscall.NewLazyDLL("kernel32.dll")
	procLockFileEx   = kernel32.NewProc("LockFileEx")
	procUnlockFileEx = kernel32.NewProc("UnlockFileEx")
)

// Lock 是 Windows 上基于 LockFileEx 的单实例锁。
type Lock struct {
	f *os.File
}

// AcquireLock 以非阻塞排他方式锁定锁文件的第 0 字节区间。
func AcquireLock(path string) (*Lock, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	var ol syscall.Overlapped
	r1, _, e1 := procLockFileEx.Call(
		uintptr(syscall.Handle(f.Fd())),
		lockfileExclusiveLock|lockfileFailImmediately,
		0, 1, 0, uintptr(unsafe.Pointer(&ol)),
	)
	if r1 == 0 {
		_ = f.Close()
		if errors.Is(e1, errorLockViolation) {
			return nil, ErrLocked
		}
		return nil, e1
	}
	return &Lock{f: f}, nil
}

// Release 解锁并关闭文件。
func (l *Lock) Release() error {
	if l == nil || l.f == nil {
		return nil
	}
	var ol syscall.Overlapped
	_, _, _ = procUnlockFileEx.Call(
		uintptr(syscall.Handle(l.f.Fd())), 0, 1, 0, uintptr(unsafe.Pointer(&ol)),
	)
	return l.f.Close()
}
