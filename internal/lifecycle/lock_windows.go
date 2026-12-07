//go:build windows

package lifecycle

import (
	"errors"
	"os"
)

// Windows 暂未实现原生锁与 /proc 风格存活探测：FileLock 会明确返回
// ErrLockUnsupported，由 Manager.TryStart 归类为 StartFailed 并提示手工清理；
// HeartbeatLock 的 TTL 协议本身不依赖平台系统调用，仍可作为兜底对照。
var errWindowsLockUnsupported = errors.New("Windows 文件锁尚未实现")

// probeOwner 在 Windows 上无法用 /proc 判定代际，返回 AliveKnown=false，
// 调用方退回心跳 TTL 语义。
func probeOwner(_ Owner) (alive, known, reused bool) { return false, false, false }

// tryExclusive 报告不支持，避免静默退化为无仲裁的多实例。
func tryExclusive(_ *os.File) error { return ErrLockUnsupported }

func unlockAndClose(f *os.File) { _ = f.Close() }

func sameFile(f *os.File, fi os.FileInfo) bool {
	ffi, err := f.Stat()
	if err != nil || fi == nil {
		return false
	}
	return os.SameFile(ffi, fi)
}

// currentBootID / selfStartTick 在 Windows 上无对应来源，返回零值，
// 存活探测随之退化为未知（由 TTL 兜底）。
func currentBootID() (string, bool) { return "", false }

func selfStartTick() uint64 { return 0 }
