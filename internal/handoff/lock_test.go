package handoff

import (
	"errors"
	"path/filepath"
	"testing"
)

func TestFlockMutualExclusionAndRelease(t *testing.T) {
	path := filepath.Join(t.TempDir(), LockName)

	l1, err := AcquireLock(path)
	if err != nil {
		t.Fatalf("首次加锁失败: %v", err)
	}
	l2, err := AcquireLock(path)
	if !errors.Is(err, ErrLocked) {
		t.Fatalf("第二个持锁者应得到 ErrLocked，实为 l2=%v err=%v", l2, err)
	}
	if l2 != nil {
		_ = l2.Release()
	}
	if err := l1.Release(); err != nil {
		t.Fatalf("释放锁失败: %v", err)
	}
	l3, err := AcquireLock(path)
	if err != nil {
		t.Fatalf("释放后应能重新加锁: %v", err)
	}
	_ = l3.Release()
}

func TestAcquirePrimaryLockAndStaleSocket(t *testing.T) {
	home := t.TempDir()
	h := func(Request) Receipt { return Receipt{OK: true} }

	srv1, err := AcquirePrimary(home, h)
	if err != nil {
		t.Fatalf("主实例启动失败: %v", err)
	}
	srv2, err := AcquirePrimary(home, h)
	if !errors.Is(err, ErrLocked) {
		t.Fatalf("重复主实例应 ErrLocked，实为 srv2=%v err=%v", srv2, err)
	}
	if srv2 != nil {
		_ = srv2.Close()
	}
	if err := srv1.Close(); err != nil {
		t.Fatalf("关闭主实例失败: %v", err)
	}

	// 模拟崩溃残留：socket 文件还在、锁已由内核释放。
	if _, err := AcquirePrimary(home, h); err != nil {
		t.Fatalf("残留 socket 应被清理并重新监听: %v", err)
	}
}
