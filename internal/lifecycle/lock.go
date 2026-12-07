// Package lifecycle 的单实例锁由两部分组成：
//
//   - 锁文件：内容是持有者记录（Owner），用于标识"哪一代进程"持有锁；
//   - 心跳：持有者每个 Heartbeat 刷新锁文件 mtime，读者用 mtime 判断记录是否新鲜。
//
// 存活判定有两级：
//
//  1. 有存活检测的平台（Linux）：/proc 里的 pid + 进程启动 tick + boot id 三元组。
//     能区分"进程还活着"、"进程已死"与"pid 被复用后新起的同号进程"。
//     持有者存活时 TTL 不参与抢占判定，因此不必担心"心跳停了但进程其实还在"。
//  2. 没有存活检测时退回 TTL：心跳年龄超过 TTL 视为过期，允许抢占（见 HeartbeatLock）。
//
// 推荐 TTL 范围见 TTLMinRecommended / TTLMaxRecommended：下限约 3 个心跳间隔，
// 上限取"无人值守时可接受的最长启动等待"。两端实测见
// artifacts/ 下的实验报告生成工具（cmd/lockexp）。
package lifecycle

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"
)

// 推荐参数。
const (
	// DefaultHeartbeat 是默认心跳间隔。
	DefaultHeartbeat = 2 * time.Second
	// DefaultTTL 是默认过期时间。
	DefaultTTL = 10 * time.Second
	// DefaultWait 是默认抢锁等待上限；存活持有者不会被等待。
	DefaultWait = 5 * time.Second
	// DefaultRetry 是抢锁失败后的重试间隔。
	DefaultRetry = 100 * time.Millisecond

	// TTLMinRecommended 是推荐 TTL 下限：3 个心跳间隔，覆盖调度抖动与短卡顿。
	TTLMinRecommended = 6 * time.Second
	// TTLMaxRecommended 是推荐 TTL 上限：无人值守恢复的最长可接受启动等待。
	TTLMaxRecommended = 30 * time.Second
)

// 锁相关错误。
var (
	// ErrLockHeld 表示锁由仍存活的进程持有，不应抢占。
	ErrLockHeld = errors.New("锁由存活进程持有")
	// ErrLockStale 表示记录已过期但内核仍拒绝加锁，通常需要手工清理。
	ErrLockStale = errors.New("锁已过期但无法自动抢占，请手工清理")
	// ErrLockUnreadable 表示锁文件存在但持有者记录不可读（可能正处于写入窗口）。
	ErrLockUnreadable = errors.New("锁文件持有者记录不可读")
	// ErrLockLost 表示持有期间锁文件被替换，本进程已失去锁。
	ErrLockLost = errors.New("锁文件被替换，锁已丢失")
	// ErrLockUnsupported 表示当前平台未实现文件锁。
	ErrLockUnsupported = errors.New("当前平台不支持文件锁")
	// ErrBadLockOptions 表示锁参数非法。
	ErrBadLockOptions = errors.New("锁参数非法")
)

// Owner 是锁文件里的持有者记录。心跳不写内容，只刷新文件 mtime，
// 因此记录内容在持有期间保持稳定，可被并发读者安全解析。
type Owner struct {
	Schema      int    `json:"schema"`
	Token       string `json:"token"` // 128 位随机数，区分同进程内不同代
	PID         int    `json:"pid"`
	StartTick   uint64 `json:"start_tick"` // /proc/<pid>/stat 第 22 字段，开机以来的 tick
	BootID      string `json:"boot_id"`    // 跨重启区分
	Host        string `json:"host,omitempty"`
	AcquiredNS  int64  `json:"acquired_unix_ns"`
	HeartbeatNS int64  `json:"heartbeat_unix_ns"` // mtime 的冗余副本，便于只读文件内容时排障
}

// Holder 是一次持有者探测结果。
type Holder struct {
	Owner      Owner
	BeatAge    time.Duration // 距上次心跳的时间；读不到 mtime 时为 0
	Alive      bool          // 仅在 AliveKnown 为 true 时有意义
	AliveKnown bool          // 平台是否支持存活检测
	PIDReused  bool          // 同号进程但启动 tick 不同：是"前一代"
	CheckedAt  time.Time
}

// Describe 返回可直接展示的一行描述。
func (h Holder) Describe() string {
	if !h.AliveKnown {
		return fmt.Sprintf("pid=%d token=%s 心跳%d前（无存活检测，仅看 TTL）",
			h.Owner.PID, h.Owner.Token, h.BeatAge.Round(time.Millisecond))
	}
	state := "已死"
	switch {
	case h.Alive && h.PIDReused:
		state = "存活但启动 tick 不同（pid 复用）"
	case h.Alive:
		state = "存活"
	}
	return fmt.Sprintf("pid=%d start_tick=%d boot=%s token=%s 心跳%d前 状态=%s",
		h.Owner.PID, h.Owner.StartTick, shortBoot(h.Owner.BootID), h.Owner.Token,
		h.BeatAge.Round(time.Millisecond), state)
}

func shortBoot(s string) string {
	if len(s) > 8 {
		return s[:8]
	}
	if s == "" {
		return "unknown"
	}
	return s
}

// LockOptions 是锁参数。
type LockOptions struct {
	Path      string
	Heartbeat time.Duration
	TTL       time.Duration
	Wait      time.Duration
	Retry     time.Duration
	// NoLivenessProbe 置 true 时关闭 pid/启动 tick 存活检测，只按心跳 TTL 判过期。
	// 仅用于对照实验或没有 /proc 的平台；生产环境保持 false。
	NoLivenessProbe bool
}

func (o LockOptions) withDefaults() LockOptions {
	if o.Heartbeat <= 0 {
		o.Heartbeat = DefaultHeartbeat
	}
	if o.TTL <= 0 {
		o.TTL = DefaultTTL
	}
	if o.Wait <= 0 {
		o.Wait = DefaultWait
	}
	if o.Retry <= 0 {
		o.Retry = DefaultRetry
	}
	return o
}

// Validate 检查参数。TTL 必须至少覆盖两个心跳，否则健康进程也可能被误抢。
func (o LockOptions) Validate() error {
	if o.Path == "" {
		return fmt.Errorf("%w: 路径为空", ErrBadLockOptions)
	}
	if o.TTL < 2*o.Heartbeat {
		return fmt.Errorf("%w: TTL(%v) 小于 2 个心跳(%v)", ErrBadLockOptions, o.TTL, o.Heartbeat)
	}
	return nil
}

// DefaultLockPath 返回默认锁文件位置。
func DefaultLockPath() string {
	dir, err := os.UserConfigDir()
	if err != nil || dir == "" {
		dir = os.TempDir()
	}
	return filepath.Join(dir, "godesktop", "instance.lock")
}

// TakeoverAllowed 判断记录 h 在 TTL 语义下是否允许抢占。
// 有存活检测时以存活为准（活着就绝不抢，哪怕心跳停了）；无检测时只能看心跳年龄。
func TakeoverAllowed(h *Holder, ttl time.Duration) bool {
	if h == nil {
		return false
	}
	if h.AliveKnown {
		return !h.Alive
	}
	return h.BeatAge > ttl
}

func newToken() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func newOwner() Owner {
	now := time.Now()
	boot, _ := currentBootID()
	return Owner{
		Schema:      1,
		Token:       newToken(),
		PID:         os.Getpid(),
		StartTick:   selfStartTick(),
		BootID:      boot,
		Host:        hostName(),
		AcquiredNS:  now.UnixNano(),
		HeartbeatNS: now.UnixNano(),
	}
}

func hostName() string {
	h, err := os.Hostname()
	if err != nil {
		return ""
	}
	return h
}

func writeOwnerFile(f *os.File, rec Owner) error {
	data, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	if err := f.Truncate(0); err != nil {
		return err
	}
	if _, err := f.Seek(0, 0); err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		return err
	}
	return f.Sync()
}

func readOwner(path string) (Owner, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Owner{}, err
	}
	var rec Owner
	if err := json.Unmarshal(data, &rec); err != nil || rec.Token == "" {
		return Owner{}, ErrLockUnreadable
	}
	return rec, nil
}

func ownerBeatAge(path string, now time.Time) time.Duration {
	fi, err := os.Stat(path)
	if err != nil {
		return 0
	}
	age := now.Sub(fi.ModTime())
	if age < 0 {
		age = 0
	}
	return age
}

// Inspect 读取锁文件并做完整存活探测。
func Inspect(path string) (*Holder, error) {
	return inspectWith(path, true)
}

// InspectProbe 读取锁文件；probe 为 false 时只看心跳年龄，不做存活探测。
// 供 HeartbeatLock 与对照实验使用。
func InspectProbe(path string, probe bool) (*Holder, error) {
	return inspectWith(path, probe)
}

func inspectWith(path string, probe bool) (*Holder, error) {
	rec, err := readOwner(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		if errors.Is(err, ErrLockUnreadable) {
			// 别人的锁或写到一半的记录：没有 token 就没有"存活与否"可言，
			// 只能看心跳年龄；调用方据 AliveKnown=false 走 TTL。
			now := time.Now()
			return &Holder{BeatAge: ownerBeatAge(path, now), AliveKnown: false, CheckedAt: now}, nil
		}
		return nil, err
	}
	now := time.Now()
	h := &Holder{
		Owner:      rec,
		BeatAge:    ownerBeatAge(path, now),
		AliveKnown: false,
		CheckedAt:  now,
	}
	if probe {
		h.Alive, h.AliveKnown, h.PIDReused = probeOwner(rec)
	}
	return h, nil
}

// Status 返回人类可读的锁状态，锁文件不存在时说明原因。
func Status(path string) (string, error) {
	h, err := Inspect(path)
	if err != nil {
		return "", err
	}
	if h == nil {
		return "空闲（无锁文件）", nil
	}
	return h.Describe(), nil
}

// RemoveLock 手工清理锁文件。force=false 时拒绝删除仍存活持有者的锁；
// 没有持有者记录（上次写到一半）的残留文件可以直接删除。
// force=true 会造成两个实例同时运行的窗口，仅用于卡死场景，调用方应提示用户。
func RemoveLock(path string, force bool) (*Holder, error) {
	h, err := Inspect(path)
	if err != nil {
		return nil, err
	}
	if h == nil {
		return nil, nil
	}
	if !force {
		if h.AliveKnown && h.Alive {
			return h, ErrLockHeld
		}
		if h.Owner.Token != "" && !h.AliveKnown && h.BeatAge <= DefaultTTL {
			return h, ErrLockHeld
		}
	}
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return h, err
	}
	return h, nil
}

// FileLock 是带存活检测的单实例锁：fcntl 排他锁 + 持有者记录 + 心跳 + 存活探测。
// 内核在进程死亡时会自动释放 fcntl 锁，所以崩溃残留的锁文件不会阻塞重启：
// 新进程能立刻拿到锁并重写记录；文件里记录的"前一代"由 pid+启动 tick+boot id 识别。
type FileLock struct {
	opt LockOptions

	mu       sync.Mutex
	f        *os.File
	rec      Owner
	stopBeat chan struct{}
	beatDone chan struct{}
	lost     atomic.Bool
}

// NewFileLock 建文件锁，不做任何 I/O。
func NewFileLock(opt LockOptions) *FileLock {
	return &FileLock{opt: opt.withDefaults()}
}

// Options 返回生效参数。
func (l *FileLock) Options() LockOptions { return l.opt }

// Owner 返回本进程记录，未持有时为零值。
func (l *FileLock) Owner() Owner {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.rec
}

// Lost 报告持有期间是否检测到锁文件被替换。
func (l *FileLock) Lost() bool { return l.lost.Load() }

// FreezeHeartbeat 停掉心跳但保留锁与记录，模拟进程仍存活却停止心跳
// （被调度挂起、长 GC、机器睡眠）。仅供实验与故障注入使用。
func (l *FileLock) FreezeHeartbeat() {
	l.mu.Lock()
	stop, done := l.stopBeat, l.beatDone
	l.stopBeat, l.beatDone = nil, nil
	l.mu.Unlock()
	if stop != nil {
		close(stop)
		<-done
	}
}

// Acquire 单次尝试。
func (l *FileLock) Acquire() (bool, *Holder, error) {
	if err := l.opt.Validate(); err != nil {
		return false, nil, err
	}
	if err := os.MkdirAll(filepath.Dir(l.opt.Path), 0700); err != nil {
		return false, nil, err
	}

	l.mu.Lock()
	defer l.mu.Unlock()
	if l.f != nil {
		return false, nil, ErrLockHeld
	}
	orphanRetries := 0
	for attempt := 0; attempt < 3; attempt++ {
		f, err := os.OpenFile(l.opt.Path, os.O_RDWR|os.O_CREATE, 0600)
		if err != nil {
			return false, nil, err
		}
		if err := tryExclusive(f); err != nil {
			f.Close()
			if errors.Is(err, ErrLockHeld) {
				h, ierr := l.inspectPath()
				if ierr != nil {
					return false, nil, ierr
				}
				return false, h, nil
			}
			return false, nil, err
		}
		// 拿到 flock 后再核对路径仍指向同一 inode：
		// 上一代 Release 在持锁状态下 unlink 时，阻塞在旧 inode 上的加锁者会拿到一把
		// 已没有名字的锁，必须重试。
		pfi, err := os.Stat(l.opt.Path)
		if err != nil {
			f.Close()
			if os.IsNotExist(err) {
				if orphanRetries++; orphanRetries > 1 {
					return false, nil, ErrLockUnreadable
				}
				continue
			}
			return false, nil, err
		}
		if !sameFile(f, pfi) {
			f.Close()
			continue
		}

		rec := newOwner()
		if err := writeOwnerFile(f, rec); err != nil {
			unlockAndClose(f)
			return false, nil, err
		}
		l.f = f
		l.rec = rec
		l.lost.Store(false)
		l.startBeatLocked()
		return true, nil, nil
	}
	return false, nil, ErrLockStale
}

// inspectPath 是 Acquire 用到的一次探测，尊重 NoLivenessProbe。
func (l *FileLock) inspectPath() (*Holder, error) {
	return inspectWith(l.opt.Path, !l.opt.NoLivenessProbe)
}

// AcquireWait 在 Wait 上限内等锁。
//   - 存活持有者：立即返回 ErrLockHeld，调用方应激活既有窗口后退出，而不是干等；
//   - 已死持有者：flock 锁已由内核释放，通常下一次重试就能成功；
//   - 记录过期但内核仍拒绝：到达 Wait 上限后返回 ErrLockStale；
//   - 存在锁 inode 但路径被删（孤儿 inode）：锁不可命名，返回 ErrLockUnreadable。
func (l *FileLock) AcquireWait() (bool, *Holder, error) {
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
			// 有存活检测结论时立刻定论：活着不抢、死了继续重试。
			if h.AliveKnown && h.Alive {
				return false, h, ErrLockHeld
			}
			if !h.AliveKnown && !TakeoverAllowed(h, l.opt.TTL) {
				return false, h, ErrLockHeld
			}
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

func (l *FileLock) startBeatLocked() {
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

func (l *FileLock) beat() error {
	l.mu.Lock()
	f, rec := l.f, l.rec
	l.mu.Unlock()
	if f == nil {
		return nil
	}
	return l.verifyLocked(f, rec)
}

// verifyLocked 核对锁文件仍指向自己的 inode 且记录 token 未变，然后刷新 mtime。
func (l *FileLock) verifyLocked(f *os.File, rec Owner) error {
	ffi, err := f.Stat()
	if err != nil {
		return err
	}
	pfi, err := os.Stat(l.opt.Path)
	if err != nil {
		return ErrLockLost
	}
	if !os.SameFile(ffi, pfi) {
		return ErrLockLost
	}
	got, err := readOwner(l.opt.Path)
	if err != nil || got.Token != rec.Token {
		return ErrLockLost
	}
	now := time.Now()
	return os.Chtimes(l.opt.Path, now, now)
}

// Release 停止心跳、删除锁文件并释放 flock。
// 顺序是先 unlink 再 Close：flock 若先释放、锁文件却还在，会留下"无主但看起来仍新鲜"
// 的记录，下一次启动会被误判为双开而退让。反向顺序下最坏只剩一个无名字的 inode，
// 由 Acquire 的 inode 核对重试掉。
func (l *FileLock) Release() error {
	l.mu.Lock()
	f, rec := l.f, l.rec
	stop, done := l.stopBeat, l.beatDone
	l.f, l.rec = nil, Owner{}
	l.mu.Unlock()
	if f == nil {
		return nil
	}
	if stop != nil {
		close(stop)
		<-done
	}
	// 只删除仍属于自己的锁文件。
	ffi, serr := f.Stat()
	if serr == nil {
		if pfi, err := os.Stat(l.opt.Path); err == nil && os.SameFile(ffi, pfi) {
			if got, err := readOwner(l.opt.Path); err == nil && got.Token == rec.Token {
				_ = os.Remove(l.opt.Path)
			}
		}
	}
	return f.Close()
}
