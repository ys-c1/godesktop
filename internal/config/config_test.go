package config

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"
)

// noopSleep 让退避不真实等待，测试跑得快且确定。
func noopSleep(time.Duration) {}

// fakeClock 是可控时钟，用来制造租期过期。
type fakeClock struct{ t time.Time }

func (c *fakeClock) get() time.Time      { return c.t }
func (c *fakeClock) add(d time.Duration) { c.t = c.t.Add(d) }

func TestLeaseIsDoubleMaxWrite(t *testing.T) {
	// 租期必须比最长写耗时多出一倍，否则写一半就被抢走。
	if LeaseMS != 2*MaxWriteMS {
		t.Fatalf("租期 %dms 应为最长写耗时 %dms 的两倍", LeaseMS, MaxWriteMS)
	}
}

func TestExclusiveKeySet(t *testing.T) {
	want := map[string]bool{
		KeyWindowLayout:   true,
		KeyTrayState:      true,
		KeyIPCPairing:     true,
		KeyUpdatePlan:     true,
		KeySingleInstance: true,
		KeyRecentDocs:     true,
	}
	got := map[string]bool{}
	for _, k := range ExclusiveKeys() {
		got[k] = true
		if !NeedsExclusive(k) {
			t.Errorf("集合内的键 %s 应报告需要独占", k)
		}
	}
	if len(got) != len(want) {
		t.Fatalf("独占集合大小不对：got=%v want=%v", got, want)
	}
	for k := range want {
		if !got[k] {
			t.Errorf("缺少必须独占的配置项 %s", k)
		}
	}
	// 纯本地单进程偏好不在独占集合内。
	if NeedsExclusive(KeyTheme) {
		t.Errorf("%s 是纯本地偏好，不应列入并发独占集合", KeyTheme)
	}
}

func newTestLocker(t *testing.T, holder string) (*Locker, *fakeClock) {
	t.Helper()
	clk := &fakeClock{t: time.Unix(1_000_000, 0)}
	l := NewLocker(t.TempDir(), holder)
	l.now = clk.get
	l.sleep = noopSleep
	return l, clk
}

func TestAcquireAndRelease(t *testing.T) {
	l, _ := newTestLocker(t, "A")
	if err := l.Acquire(); err != nil {
		t.Fatalf("首次取锁应成功: %v", err)
	}
	if err := l.Release(); err != nil {
		t.Fatalf("释放失败: %v", err)
	}
	// flock 释放后锁文件保留（它是 flock 的载体），但持有者标识应清空，
	// 且同一把锁能被立刻重新获取。
	if data, err := os.ReadFile(l.path); err != nil {
		t.Fatalf("锁文件应保留: %v", err)
	} else if len(data) != 0 {
		t.Fatalf("释放后应清空持有者标识，got %q", string(data))
	}
	if err := l.Acquire(); err != nil {
		t.Fatalf("释放后应能立即重新取锁: %v", err)
	}
}

func TestLockCarriesHolderIdentity(t *testing.T) {
	l, _ := newTestLocker(t, "worker-7")
	if err := l.Acquire(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(l.path)
	if err != nil {
		t.Fatal(err)
	}
	var rec lockRecord
	if err := json.Unmarshal(data, &rec); err != nil {
		t.Fatal(err)
	}
	if rec.Holder != "worker-7" {
		t.Fatalf("锁缺少持有者标识: %+v", rec)
	}
	if rec.ExpiresAt-rec.AcquiredAt != LeaseMS {
		t.Fatalf("锁记录租期不对: %+v", rec)
	}
}

func TestContentionBlocksSecondHolder(t *testing.T) {
	dir := t.TempDir()
	clk := &fakeClock{t: time.Unix(1_000_000, 0)}
	a := NewLocker(dir, "A")
	a.now = clk.get
	a.sleep = noopSleep
	b := NewLocker(dir, "B")
	b.now = clk.get
	b.sleep = noopSleep

	if err := a.Acquire(); err != nil {
		t.Fatal(err)
	}
	err := b.Acquire()
	if !errors.Is(err, ErrLocked) {
		t.Fatalf("锁被存活持有者占用时应返回 ErrLocked，got %v", err)
	}
}

func TestStaleLockTakenOverAfterLease(t *testing.T) {
	dir := t.TempDir()
	clk := &fakeClock{t: time.Unix(1_000_000, 0)}
	lockPath := filepath.Join(dir, "config.lock")

	// 模拟 A 持锁时被杀（SIGKILL）：flock 由内核释放，但锁文件里留下一份
	// 已过期、带 A 标识的记录。
	stale := lockRecord{
		Holder:     "A",
		AcquiredAt: clk.get().UnixMilli(),
		ExpiresAt:  clk.get().Add(LeaseMS * time.Millisecond).UnixMilli(),
	}
	data, _ := json.Marshal(stale)
	if err := os.WriteFile(lockPath, data, 0o600); err != nil {
		t.Fatal(err)
	}
	clk.add(LeaseMS*time.Millisecond + time.Millisecond)

	b := NewLocker(dir, "B")
	b.now = clk.get
	b.sleep = noopSleep
	if err := b.Acquire(); err != nil {
		t.Fatalf("过期锁应可被接管: %v", err)
	}
	defer b.Release()

	got, err := os.ReadFile(lockPath)
	if err != nil {
		t.Fatal(err)
	}
	var rec lockRecord
	if err := json.Unmarshal(got, &rec); err != nil {
		t.Fatal(err)
	}
	if rec.Holder != "B" {
		t.Fatalf("接管后持有者应为 B，got %s", rec.Holder)
	}
	if !rec.expired(clk.get()) && rec.ExpiresAt <= stale.ExpiresAt {
		t.Fatal("接管后应写入新的、更晚的租期")
	}
}

func TestLiveLockNotTakenOverBeforeLease(t *testing.T) {
	dir := t.TempDir()
	clk := &fakeClock{t: time.Unix(1_000_000, 0)}
	a := NewLocker(dir, "A")
	a.now = clk.get
	a.sleep = noopSleep
	if err := a.Acquire(); err != nil {
		t.Fatal(err)
	}
	defer a.Release()

	// 锁仍在租期内且 flock 被 A 持有，B 无论时钟如何都拿不到。
	b := NewLocker(dir, "B")
	b.now = clk.get
	b.sleep = noopSleep
	if err := b.Acquire(); !errors.Is(err, ErrLocked) {
		t.Fatalf("存活持锁期间应拒绝接管，got %v", err)
	}
}

func TestRetryCountOnAcquireFailure(t *testing.T) {
	dir := t.TempDir()
	clk := &fakeClock{t: time.Unix(1_000_000, 0)}
	a := NewLocker(dir, "A")
	a.now = clk.get
	a.sleep = noopSleep
	if err := a.Acquire(); err != nil {
		t.Fatal(err)
	}

	retries := 0
	b := NewLocker(dir, "B")
	b.now = clk.get
	b.sleep = func(time.Duration) { retries++ }
	err := b.Acquire()
	if !errors.Is(err, ErrLocked) {
		t.Fatalf("应占用失败，got %v", err)
	}
	// 最大重试次数：首次 + MaxAcquireRetries 次重试。
	if retries != MaxAcquireRetries {
		t.Fatalf("实际重试 %d 次，应为 %d", retries, MaxAcquireRetries)
	}
}

func TestRetrySucceedsWhenLockReleased(t *testing.T) {
	dir := t.TempDir()
	clk := &fakeClock{t: time.Unix(1_000_000, 0)}
	a := NewLocker(dir, "A")
	a.now = clk.get
	a.sleep = noopSleep
	if err := a.Acquire(); err != nil {
		t.Fatal(err)
	}

	retries := 0
	b := NewLocker(dir, "B")
	b.now = clk.get
	// 第一次退避时 A 释放锁，B 下一轮即可拿到。
	b.sleep = func(time.Duration) {
		retries++
		if retries == 1 {
			if err := a.Release(); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := b.Acquire(); err != nil {
		t.Fatalf("锁释放后重试应成功: %v", err)
	}
	if retries < 1 {
		t.Fatal("应至少发生一次重试")
	}
}

func newTestStore(t *testing.T, holder string) *Store {
	t.Helper()
	s, err := NewStore(t.TempDir(), holder)
	if err != nil {
		t.Fatal(err)
	}
	s.locker.sleep = noopSleep
	return s
}

func TestUpdateReadModifyWriteNoLoss(t *testing.T) {
	dir := t.TempDir()
	a := newTestStoreAt(t, dir, "A")
	b := newTestStoreAt(t, dir, "B")

	// 两个进程先后写不同项，后写不得整段覆盖先写。
	if err := a.Update(KeyWindowLayout, "layout-v1"); err != nil {
		t.Fatal(err)
	}
	if err := b.Update(KeyTrayState, "tray-v1"); err != nil {
		t.Fatal(err)
	}
	if v, ok, _ := a.Read(KeyWindowLayout); !ok || v != "layout-v1" {
		t.Fatalf("先写的布局丢失: %q %v", v, ok)
	}
	if v, ok, _ := b.Read(KeyTrayState); !ok || v != "tray-v1" {
		t.Fatalf("后写的托盘状态丢失: %q %v", v, ok)
	}
	// 不应残留任何临时文件，且正式文件是完整 JSON。
	left, _ := filepath.Glob(filepath.Join(dir, "*.tmp"))
	if len(left) != 0 {
		t.Fatalf("原子替换后不应留下临时文件: %v", left)
	}
}

func newTestStoreAt(t *testing.T, dir, holder string) *Store {
	t.Helper()
	s, err := NewStore(dir, holder)
	if err != nil {
		t.Fatal(err)
	}
	s.locker.sleep = noopSleep
	return s
}

func TestStoreStatsRetryAndFailure(t *testing.T) {
	dir := t.TempDir()
	holder := newTestStoreAt(t, dir, "holder")
	// 常驻一把活锁，逼其他写者重试用尽。
	blocker := NewLocker(dir, "blocker")
	blocker.sleep = noopSleep
	if err := blocker.Acquire(); err != nil {
		t.Fatal(err)
	}

	err := holder.Update(KeyIPCPairing, "x")
	if !errors.Is(err, ErrLocked) {
		t.Fatalf("应占用失败，got %v", err)
	}
	st := holder.Stats().Snapshot()
	if st.WriteCalls != 1 {
		t.Errorf("WriteCalls=%d 应为 1", st.WriteCalls)
	}
	if st.AcquireRetries != MaxAcquireRetries {
		t.Errorf("取锁重试 %d 应为 %d", st.AcquireRetries, MaxAcquireRetries)
	}
	if st.RetryableFail != 1 {
		t.Errorf("RetryableFail=%d 应为 1", st.RetryableFail)
	}
	if st.SuccessfulWrite != 0 {
		t.Errorf("SuccessfulWrite=%d 应为 0", st.SuccessfulWrite)
	}
}

// TestConcurrentWritersNoLostUpdate 用两个并发写者压测，校验零配置丢失。
// 锁基于文件 O_EXCL，同一进程内的 goroutine 同样真实竞争内核级互斥。
func TestConcurrentWritersNoLostUpdate(t *testing.T) {
	dir := t.TempDir()
	const writers = 2
	const perWriter = 50

	var wg sync.WaitGroup
	for w := 0; w < writers; w++ {
		s := newTestStoreAt(t, dir, "writer-"+strconv.Itoa(w))
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < perWriter; i++ {
				// 键含写者 id，保证全局唯一，专门检验“整段覆盖”而非同键覆盖。
				key := "w" + strconv.Itoa(id) + "-" + strconv.Itoa(i)
				// 占用属可重试失败，外层换到锁为止；成功后数据必须都在。
				for {
					err := s.Update(key, "v")
					if err == nil {
						break
					}
					if !errors.Is(err, ErrLocked) {
						t.Errorf("非预期硬错误: %v", err)
						return
					}
				}
			}
		}(w)
	}
	wg.Wait()

	s := newTestStoreAt(t, dir, "reader")
	cfg, err := s.load()
	if err != nil {
		t.Fatal(err)
	}
	if got := len(cfg.Items); got != writers*perWriter {
		t.Fatalf("配置丢失：期望 %d 项，实际 %d 项", writers*perWriter, got)
	}
}
