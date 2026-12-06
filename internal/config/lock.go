// Package config 管多进程共享的配置文件：独占锁 + 读改写 + 原子整体替换。
//
// 背景：两个进程同时写同一份配置，后写的整段覆盖先写的，写入既不合并也不
// 加锁。压测中配置丢失占比约两成，因此写配置必须先取独占锁，再整体替换。
//
// 锁分两层，各司其职：
//   - flock（内核级建议锁）负责互斥：同进程多 goroutine 与跨进程都被串行化，
//     进程正常退出时内核自动释放，不会泄漏。
//   - 锁文件内容记录持有者标识与租期：持锁进程被 SIGKILL/断电、来不及清理时，
//     靠租期过期兜底，下一个启动者可识别并接管，不会被死锁永久卡死。
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"godesktop/internal/model"
)

// 锁与重试的固定策略。
const (
	// MaxWriteMS 是单份配置写盘（含 fsync 与 rename）允许的最长耗时。
	MaxWriteMS = 200
	// LeaseMS 是锁租期，取最长写耗时的两倍，避免写一半被别人抢走。
	LeaseMS = 2 * MaxWriteMS
	// MaxAcquireRetries 是取锁失败后的最大重试次数（不含首次尝试）。
	MaxAcquireRetries = 3
	// RetryBackoffMS 是重试基础退避，实际按 2^n 指数增长并叠加抖动。
	RetryBackoffMS = 20
)

// ErrLocked 表示锁被其他存活持有者占用，重试用尽后仍取不到。
var ErrLocked = errors.New("配置锁被占用")

// lockRecord 是锁文件内容。锁要带持有者标识，否则进程崩溃后锁留在原地，
// 下次启动无法判断归属，会直接卡死；有了标识和过期时间才能安全接管。
type lockRecord struct {
	Holder     string `json:"holder"`      // 持有者标识：pid + 启动随机 nonce
	AcquiredAt int64  `json:"acquired_at"` // 取锁时刻（UnixMilli）
	ExpiresAt  int64  `json:"expires_at"`  // 租期到期时刻（UnixMilli）
}

// expired 判断锁是否已过租期。过期锁视为持有者已死，可被接管。
func (r lockRecord) expired(now time.Time) bool {
	return now.UnixMilli() >= r.ExpiresAt
}

// Locker 是 flock 互斥 + 持有者/租期文件的跨进程独占锁。
type Locker struct {
	path   string   // 锁文件路径
	holder string   // 本进程持有者标识
	f      *os.File // 持有的 flock 句柄，nil 表示未持锁
	now    func() time.Time
	sleep  func(time.Duration)
}

// NewLocker 建锁。holder 为空时自动生成 pid+nonce 标识。
func NewLocker(dir, holder string) *Locker {
	if holder == "" {
		holder = fmt.Sprintf("pid-%d-%s", os.Getpid(), randomNonce())
	}
	return &Locker{
		path:   filepath.Join(dir, "config.lock"),
		holder: holder,
		now:    time.Now,
		sleep:  time.Sleep,
	}
}

// Holder 返回本锁的持有者标识。
func (l *Locker) Holder() string { return l.holder }

// tryAcquire 尝试一次取锁：非阻塞 flock，成功后写入标识与租期。
//
// 先拿 flock 再写记录，保证读-改锁文件期间没有别人；tryLock 非阻塞，拿不到
// 立即返回 ErrLocked 交给上层退避重试，而不是卡在系统调用里。
func (l *Locker) tryAcquire() error {
	f, err := os.OpenFile(l.path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	if err := tryLock(f); err != nil {
		f.Close()
		if errors.Is(err, ErrLocked) {
			return ErrLocked
		}
		return err
	}

	// 拿到 flock：检查上一任持有者是否留下过期锁。flock 已保证此刻无别人，
	// 读到的记录就是死者的遗言。
	if data, rerr := os.ReadFile(l.path); rerr == nil && len(data) > 0 {
		var old lockRecord
		if jerr := json.Unmarshal(data, &old); jerr == nil && !old.expired(l.now()) {
			// 理论上 flock 仍被存活者持有时我们拿不到锁；走到这里说明记录
			// 与 flock 状态不一致，保守判定为占用，交给重试/过期兜底。
			unlock(f)
			f.Close()
			return ErrLocked
		}
		// 过期或损坏：正常接管，覆盖写入自己的记录。
	}

	rec := lockRecord{
		Holder:     l.holder,
		AcquiredAt: l.now().UnixMilli(),
		ExpiresAt:  l.now().Add(LeaseMS * time.Millisecond).UnixMilli(),
	}
	data, err := json.Marshal(rec)
	if err != nil {
		unlock(f)
		f.Close()
		return fmt.Errorf("%w: 编码锁记录: %v", model.ErrBadOption, err)
	}
	if err := f.Truncate(0); err != nil {
		unlock(f)
		f.Close()
		return err
	}
	if _, err := f.Seek(0, 0); err != nil {
		unlock(f)
		f.Close()
		return err
	}
	if _, err := f.Write(data); err != nil {
		unlock(f)
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		unlock(f)
		f.Close()
		return err
	}
	l.f = f // 持锁成功，保留句柄到 Release
	return nil
}

// Acquire 取独占锁，失败按指数退避重试，重试用尽返回 ErrLocked。
// 总尝试次数 = MaxAcquireRetries + 1。
func (l *Locker) Acquire() error {
	var lastErr error
	for attempt := 0; attempt <= MaxAcquireRetries; attempt++ {
		err := l.tryAcquire()
		if err == nil {
			return nil
		}
		lastErr = err
		if !errors.Is(err, ErrLocked) {
			return err // 非占用类错误（IO 等）直接上抛，不重试
		}
		if attempt < MaxAcquireRetries {
			l.sleep(backoff(attempt, l.now))
		}
	}
	return fmt.Errorf("%w: 重试 %d 次仍失败: %v", ErrLocked, MaxAcquireRetries, lastErr)
}

// Release 释放 flock 并清空持有者标识。flock 关闭句柄即释放，且只对自己
// 持有的句柄操作，不会误删别人的锁。
func (l *Locker) Release() error {
	if l.f == nil {
		return nil // 未持锁，幂等返回
	}
	// 仅当记录还是自己时才清标识，避免覆盖接管者。
	if data, err := os.ReadFile(l.path); err == nil && len(data) > 0 {
		var rec lockRecord
		if json.Unmarshal(data, &rec) == nil && rec.Holder == l.holder {
			_ = l.f.Truncate(0)
			_ = l.f.Sync()
		}
	}
	err := unlock(l.f)
	if cerr := l.f.Close(); err == nil {
		err = cerr
	}
	l.f = nil
	return err
}

// backoff 计算第 attempt 次重试（从 0 起）的退避时长：指数增长 + 抖动。
func backoff(attempt int, now func() time.Time) time.Duration {
	base := RetryBackoffMS * (1 << attempt) // 20,40,80ms
	jitter := int(now().UnixNano()%10) + 1  // 1..10ms，避免多进程同拍
	return time.Duration(base+jitter) * time.Millisecond
}

// randomNonce 生成短随机串，区分同一 pid 的不同进程实例。
func randomNonce() string {
	var b [4]byte
	if _, err := readRand(b[:]); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return fmt.Sprintf("%x", b[:])
}
