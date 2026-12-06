//go:build linux

package config

import (
	"errors"
	"os"
	"syscall"
)

// tryLock 对打开的锁文件做非阻塞排他 flock。拿不到锁返回 ErrLocked。
// flock 与打开的文件描述符绑定：同进程不同 goroutine、不同进程之间都互斥；
// 进程退出（含被杀）时内核自动释放，不会泄漏。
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
