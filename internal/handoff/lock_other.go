//go:build !unix && !windows

package handoff

import "errors"

// Lock 在当前平台暂无实现（目标运行环境为 Linux/Unix 与 Windows）。
type Lock struct{}

// AcquireLock 返回不支持错误，保证包在其它平台仍可编译。
func AcquireLock(path string) (*Lock, error) {
	return nil, errors.New("当前平台不支持单实例 flock 锁")
}

// Release 空实现。
func (l *Lock) Release() error { return nil }
