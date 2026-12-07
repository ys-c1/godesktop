package lifecycle

import (
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"
)

// HeartbeatLock 是"只靠心跳 TTL、不做持有者存活检测"的单实例锁，对照实现。
//
// 它不查 pid、不用 flock，唯一的判据是锁文件 mtime 距今是否超过 TTL：
// 记录新鲜 = 有实例在运行；记录超过 TTL = 许可抢占。
//
// 两个后果无法同时避免：
//
//   - 持有者崩溃后，记录仍新鲜，新进程必须干等 TTL 才能启动；
//   - TTL 调短，运行中被挂起（调度停顿、长 GC、整机睡眠）超过 TTL 的实例
//     会被后来者误抢，出现两个实例同时运行。
//
// 同时启动的仲裁用 O_EXCL 创建文件，陈旧记录的接管用 rename 原子抢占。
// 生产路径不要用这个实现，见 FileLock。
type HeartbeatLock struct {
	opt LockOptions

	mu       sync.Mutex
	held     bool
	rec      Owner
	stopBeat chan struct{}
	beatDone chan struct{}
	lost     atomic.Bool
}

// NewHeartbeatLock 建无存活检测的锁。
func NewHeartbeatLock(opt LockOptions) *HeartbeatLock {
	opt.NoLivenessProbe = true
	return &HeartbeatLock{opt: opt.withDefaults()}
}

// Options 返回生效参数。
func (l *HeartbeatLock) Options() LockOptions { return l.opt }

// Owner 返回本进程记录。
func (l *HeartbeatLock) Owner() Owner {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.rec
}

// Lost 报告持有期间是否检测到锁文件被替换。
func (l *HeartbeatLock) Lost() bool { return l.lost.Load() }

// Acquire 单次尝试；记录超过 TTL 则原子接管。
func (l *HeartbeatLock) Acquire() (bool, *Holder, error) {
	if err := l.opt.Validate(); err != nil {
		return false, nil, err
	}
	if err := os.MkdirAll(filepath.Dir(l.opt.Path), 0700); err != nil {
		return false, nil, err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.held {
		return false, nil, ErrLockHeld
	}

	h, err := inspectWith(l.opt.Path, false)
	if err != nil {
		return false, nil, err
	}
	if h != nil && h.BeatAge <= l.opt.TTL {
		return false, h, nil
	}

	rec := newOwner()
	if h == nil {
		// 没有记录：用 O_EXCL 仲裁并发启动。
		f, err := os.OpenFile(l.opt.Path, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			if os.IsExist(err) {
				return false, nil, nil // 对手刚创建，调用方稍后重试
			}
			return false, nil, err
		}
		if err := writeOwnerFile(f, rec); err != nil {
			f.Close()
			return false, nil, err
		}
		if err := f.Close(); err != nil {
			return false, nil, err
		}
		l.startHoldLocked(rec)
		return true, nil, nil
	}

	// 记录已过期：用 rename 把旧文件移到私有名字，只有这一个进程能移成功。
	claim := l.opt.Path + ".claim." + rec.Token
	if err := os.Rename(l.opt.Path, claim); err != nil {
		if os.IsNotExist(err) {
			return false, nil, nil // 别人先接管了
		}
		return false, h, nil
	}
	claimed, err := readOwner(claim)
	if err == nil && claimed.Token != h.Owner.Token {
		// 期间被换过，原样放回。
		_ = os.Rename(claim, l.opt.Path)
		return false, h, nil
	}
	f, err := os.OpenFile(l.opt.Path, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		_ = os.Remove(claim)
		if os.IsExist(err) {
			return false, h, nil
		}
		return false, nil, err
	}
	if err := writeOwnerFile(f, rec); err != nil {
		f.Close()
		_ = os.Remove(l.opt.Path)
		_ = os.Remove(claim)
		return false, nil, err
	}
	if err := f.Close(); err != nil {
		return false, nil, err
	}
	_ = os.Remove(claim)
	l.startHoldLocked(rec)
	return true, nil, nil
}

// AcquireWait 循环到超时。等待时长由 TTL 剩余决定：
// 崩溃空出的锁会一直占到 TTL 结束，新进程因此一直停在启动阶段。
func (l *HeartbeatLock) AcquireWait() (bool, *Holder, error) {
	deadline := time.Now().Add(l.opt.Wait)
	var last *Holder
	for {
		ok, h, err := l.Acquire()
		if ok {
			return true, nil, nil
		}
		if err != nil {
			return false, h, err
		}
		if h != nil {
			last = h
		}
		if time.Now().After(deadline) {
			if last != nil {
				return false, last, ErrLockStale
			}
			return false, nil, ErrLockUnreadable
		}
		time.Sleep(l.opt.Retry)
	}
}

func (l *HeartbeatLock) startHoldLocked(rec Owner) {
	l.rec = rec
	l.held = true
	l.lost.Store(false)
	l.stopBeat = make(chan struct{})
	l.beatDone = make(chan struct{})
	stop, done := l.stopBeat, l.beatDone
	go func() {
		defer close(done)
		t := time.NewTicker(l.opt.Heartbeat)
		defer t.Stop()
		for {
			select {
			case <-stop:
				return
			case <-t.C:
				if err := l.beat(); err != nil {
					l.lost.Store(true)
				}
			}
		}
	}()
}

func (l *HeartbeatLock) beat() error {
	l.mu.Lock()
	held, rec := l.held, l.rec
	l.mu.Unlock()
	if !held {
		return nil
	}
	got, err := readOwner(l.opt.Path)
	if err != nil || got.Token != rec.Token {
		return ErrLockLost
	}
	now := time.Now()
	return os.Chtimes(l.opt.Path, now, now)
}

// Release 先删文件再停心跳，避免留下"新鲜但无主"的记录（无探测时那会阻塞下一次启动）。
func (l *HeartbeatLock) Release() error {
	l.mu.Lock()
	held, rec := l.held, l.rec
	stop, done := l.stopBeat, l.beatDone
	l.held, l.rec = false, Owner{}
	l.mu.Unlock()
	if !held {
		return nil
	}
	if stop != nil {
		close(stop)
		<-done
	}
	if got, err := readOwner(l.opt.Path); err == nil && got.Token == rec.Token {
		if err := os.Remove(l.opt.Path); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}
