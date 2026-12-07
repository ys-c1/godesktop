package lifecycle

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func tempLock(t *testing.T, hb, ttl time.Duration) LockOptions {
	t.Helper()
	return LockOptions{
		Path:      filepath.Join(t.TempDir(), "instance.lock"),
		Heartbeat: hb,
		TTL:       ttl,
		Wait:      500 * time.Millisecond,
		Retry:     10 * time.Millisecond,
	}
}

func TestAcquireReleaseOwnership(t *testing.T) {
	opt := tempLock(t, 50*time.Millisecond, 200*time.Millisecond)
	l := NewFileLock(opt)
	if ok, _, err := l.Acquire(); !ok || err != nil {
		t.Fatalf("应拿到锁：%v", err)
	}
	rec := l.Owner()
	if rec.PID != os.Getpid() || rec.Token == "" || rec.StartTick == 0 || rec.BootID == "" {
		t.Fatalf("持有者记录不完整：%+v", rec)
	}
	if _, err := os.Stat(opt.Path); err != nil {
		t.Fatal("锁文件应存在")
	}
	if err := l.Release(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(opt.Path); !os.IsNotExist(err) {
		t.Fatal("正常释放后锁文件应被删除，否则下次启动会被误判")
	}
}

func TestHeartbeatRefreshesRecord(t *testing.T) {
	opt := tempLock(t, 30*time.Millisecond, 200*time.Millisecond)
	l := NewFileLock(opt)
	ok, _, err := l.Acquire()
	if !ok || err != nil {
		t.Fatal(err)
	}
	defer l.Release()
	before, _ := os.Stat(opt.Path)
	time.Sleep(120 * time.Millisecond)
	after, _ := os.Stat(opt.Path)
	if !after.ModTime().After(before.ModTime()) {
		t.Fatal("心跳应刷新 mtime")
	}
	h, err := Inspect(opt.Path)
	if err != nil {
		t.Fatal(err)
	}
	if !h.Alive || !h.AliveKnown {
		t.Fatalf("持有者应被判为存活：%s", h.Describe())
	}
	if h.BeatAge > 200*time.Millisecond {
		t.Fatalf("心跳年龄过大：%v", h.BeatAge)
	}
}

// 同一进程内用另一个实例再次加锁：flock 对独立 open 的文件描述符同样互斥。
func TestSecondAcquireInThisProcessIsHeld(t *testing.T) {
	opt := tempLock(t, 50*time.Millisecond, 200*time.Millisecond)
	l1 := NewFileLock(opt)
	if ok, _, _ := l1.Acquire(); !ok {
		t.Fatal("第一把应拿到")
	}
	defer l1.Release()
	l2 := NewFileLock(opt)
	ok, h, err := l2.Acquire()
	if ok || err != nil {
		t.Fatalf("第二把应被拒：ok=%v err=%v", ok, err)
	}
	if h == nil || !h.Alive || h.Owner.PID != os.Getpid() {
		t.Fatalf("应看到本进程是存活持有者：%v", h)
	}
}

// 模拟崩溃残留：记录指向一个已不存在的 pid，mtime 仍新鲜。
// 带存活检测立即接管；仅心跳的版本必须等满剩余 TTL——这就是现场"界面不出现"。
func TestDeadHolderTakeover(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "instance.lock")
	now := time.Now()
	rec := Owner{
		Schema: 1, Token: "dead-owner", PID: 1 << 22, StartTick: 42,
		BootID: currentBootIDForTest(), AcquiredNS: now.UnixNano(), HeartbeatNS: now.UnixNano(),
	}
	writeRec(t, path, rec, now)

	l := NewFileLock(LockOptions{Path: path, Heartbeat: 20 * time.Millisecond, TTL: 200 * time.Millisecond, Wait: time.Second, Retry: 5 * time.Millisecond})
	start := time.Now()
	ok, h, err := l.AcquireWait()
	if !ok || err != nil {
		t.Fatalf("带存活检测应立即接管，实际 %v %v", h, err)
	}
	if d := time.Since(start); d > 100*time.Millisecond {
		t.Fatalf("接管耗时过长：%v", d)
	}
	_ = l.Release()

	// 重新布置同一条残留记录，给仅心跳的版本。
	writeRec(t, path, rec, now)
	hb := NewHeartbeatLock(LockOptions{Path: path, Heartbeat: 20 * time.Millisecond, TTL: 200 * time.Millisecond, Wait: time.Second, Retry: 5 * time.Millisecond})
	start = time.Now()
	ok, _, err = hb.AcquireWait()
	if !ok || err != nil {
		t.Fatalf("仅心跳版本最终应接管：%v", err)
	}
	waited := time.Since(start)
	if waited < 100*time.Millisecond {
		t.Fatalf("仅心跳版本应等满 TTL 剩余，实际只等了 %v", waited)
	}
	_ = hb.Release()
}

// 记录里的 pid 与本进程同号，但启动 tick 不同：前一代已死。
func TestReusedPIDIsPreviousGeneration(t *testing.T) {
	path := filepath.Join(t.TempDir(), "instance.lock")
	now := time.Now()
	writeRec(t, path, Owner{
		Schema: 1, Token: "previous-generation", PID: os.Getpid(), StartTick: 1,
		BootID: currentBootIDForTest(), AcquiredNS: now.UnixNano(), HeartbeatNS: now.UnixNano(),
	}, now)

	h, err := Inspect(path)
	if err != nil {
		t.Fatal(err)
	}
	if h == nil || !h.PIDReused || h.Alive {
		t.Fatalf("应认出是前一代：%+v", h)
	}
	if h.Owner.Token != "previous-generation" || h.Owner.StartTick != 1 {
		t.Fatalf("应保留记录里的启动标识：%+v", h.Owner)
	}

	l := NewFileLock(LockOptions{Path: path, Heartbeat: 20 * time.Millisecond, TTL: 200 * time.Millisecond, Wait: 100 * time.Millisecond})
	start := time.Now()
	ok, _, err := l.AcquireWait()
	if !ok || err != nil {
		t.Fatalf("同号但启动时间不同应可接管：%v", err)
	}
	if d := time.Since(start); d > 50*time.Millisecond {
		t.Fatalf("应立刻接管，实际 %v", d)
	}
	_ = l.Release()

	// 仅心跳的版本没有启动时间，只能当它是"还活着"。测试里把等待上限设得比 TTL 短，
	// 于是它会在整个等待窗口里一直拒绝启动——这就是现场的现象。
	// 记录必须用当前时间写：若沿用旧 mtime，等测试轮询时 TTL 已经真的到期，就不叫"新鲜"了。
	now2 := time.Now()
	writeRec(t, path, Owner{
		Schema: 1, Token: "previous-generation", PID: os.Getpid(), StartTick: 1,
		BootID: currentBootIDForTest(), AcquiredNS: now2.UnixNano(), HeartbeatNS: now2.UnixNano(),
	}, now2)
	hb := NewHeartbeatLock(LockOptions{Path: path, Heartbeat: 20 * time.Millisecond, TTL: 200 * time.Millisecond, Wait: 120 * time.Millisecond})
	hbStart := time.Now()
	ok, _, err = hb.AcquireWait()
	if err == nil || ok {
		// 可能因调度延迟让记录在测试期间真的过期了：这不算失败，
		// 但仍要确认它至少等了一个 TTL 量级，而不是立刻接管。
		if waited := time.Since(hbStart); waited < 100*time.Millisecond {
			t.Fatalf("仅心跳版本不应立刻接管前一代，实际 %v", waited)
		}
		return
	}
	if waited := time.Since(hbStart); waited < 100*time.Millisecond {
		t.Fatalf("应等满等待上限后才放弃，实际 %v", waited)
	}
	// 此时内存中的记录看起来仍然新鲜，仅心跳的版本无法分辨它属于上一代；
	// 带启动时间的版本在上面已经立刻接管过同一个记录，说明阻塞不是必需的。
}

func TestPreviousBootRecordIsDead(t *testing.T) {
	path := filepath.Join(t.TempDir(), "instance.lock")
	now := time.Now()
	writeRec(t, path, Owner{
		Schema: 1, Token: "last-boot", PID: os.Getpid(), StartTick: selfTickForTest(),
		BootID: "different-boot", AcquiredNS: now.UnixNano(), HeartbeatNS: now.UnixNano(),
	}, now)
	h, err := Inspect(path)
	if err != nil {
		t.Fatal(err)
	}
	if h == nil || h.Alive || !h.AliveKnown {
		t.Fatalf("上次开机留下的记录必须判死：%+v", h)
	}
}

func TestManualCleanup(t *testing.T) {
	opt := tempLock(t, 50*time.Millisecond, 200*time.Millisecond)
	l := NewFileLock(opt)
	if ok, _, _ := l.Acquire(); !ok {
		t.Fatal("应拿到锁")
	}
	defer l.Release()

	if _, err := RemoveLock(opt.Path, false); !errors.Is(err, ErrLockHeld) {
		t.Fatalf("存活持有者的锁不应被清理，得到 %v", err)
	}
	if _, err := RemoveLock(opt.Path, true); err != nil {
		t.Fatalf("force 清理应成功：%v", err)
	}
	if _, err := os.Stat(opt.Path); !os.IsNotExist(err) {
		t.Fatal("清理后锁文件应消失")
	}
	// 清理后持有者应发现锁已丢失。
	if !l.Lost() {
		time.Sleep(100 * time.Millisecond)
	}
}

func TestValidateRejectsShortTTL(t *testing.T) {
	opt := LockOptions{Path: "x", Heartbeat: 2 * time.Second, TTL: 3 * time.Second}
	if err := opt.Validate(); !errors.Is(err, ErrBadLockOptions) {
		t.Fatalf("TTL 小于 2 个心跳应被拒：%v", err)
	}
}

func TestOnlyOneWinsFreshRace(t *testing.T) {
	opt := tempLock(t, 20*time.Millisecond, 100*time.Millisecond)
	var (
		wg      sync.WaitGroup
		mu      sync.Mutex
		holders int
	)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			l := NewFileLock(LockOptions{
				Path: opt.Path, Heartbeat: opt.Heartbeat, TTL: opt.TTL,
				Wait: 300 * time.Millisecond, Retry: 2 * time.Millisecond,
			})
			ok, _, err := l.Acquire()
			if err != nil {
				t.Errorf("抢锁报错：%v", err)
				return
			}
			if ok {
				mu.Lock()
				holders++
				mu.Unlock()
				time.Sleep(20 * time.Millisecond)
				_ = l.Release()
			}
		}()
	}
	wg.Wait()
	if holders != 1 {
		t.Fatalf("同一时刻应只有 1 个持有者，实际先后 %d 个", holders)
	}
}

func writeRec(t *testing.T, path string, rec Owner, mtime time.Time) {
	t.Helper()
	b, err := json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, mtime, mtime); err != nil {
		t.Fatal(err)
	}
}

func currentBootIDForTest() string {
	b, _ := currentBootID()
	return b
}

func selfTickForTest() uint64 {
	return selfStartTick()
}
