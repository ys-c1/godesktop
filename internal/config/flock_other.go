//go:build !linux

package config

import (
	"errors"
	"os"
	"syscall"
)

// tryLock 在非 Linux 的类 Unix 上同样用 flock（macOS/BSD 均支持）。
func tryLock(f *os.File) error {
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return ErrLocked
		}
		return err
	}
	return nil
}

// unlock 释放 flock。
func unlock(f *os.File) error {
	return syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
}
