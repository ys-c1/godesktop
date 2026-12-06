package wake

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestBusFanOutOncePerModule(t *testing.T) {
	bus := NewBus()
	var mu sync.Mutex
	got := map[string]int{}
	subs := make([]*Subscription, 3)
	for i, name := range []string{"ui", "ipc", "tray"} {
		name := name
		subs[i] = bus.Register(name, func(Jump) {
			mu.Lock()
			got[name]++
			mu.Unlock()
		})
	}
	if bus.Len() != 3 {
		t.Fatalf("登记后表长应为 3，实为 %d", bus.Len())
	}
	j := Jump{Seq: 1, ID: "jump-1", Gap: int64(15 * time.Second)}
	if n := bus.Broadcast(j); n != 3 {
		t.Fatalf("应投递 3 个登记，实为 %d", n)
	}
	// 同一 Jump ID 重复广播必须被去重：唤醒事件只广播一次。
	if n := bus.Broadcast(j); n != 0 {
		t.Fatalf("重复 Jump 应被压制，投递数应为 0，实为 %d", n)
	}
	st := bus.Stats()
	if st.Broadcasts != 1 || st.Deliveries != 3 || st.DuplicateJumps != 1 {
		t.Fatalf("计数不符: %+v", st)
	}
	mu.Lock()
	defer mu.Unlock()
	for _, name := range []string{"ui", "ipc", "tray"} {
		if got[name] != 1 {
			t.Fatalf("模块 %s 应恰好收到 1 次，实为 %d", name, got[name])
		}
	}
	for _, s := range subs {
		if !s.Active() {
			t.Fatal("新登记应处于 active")
		}
	}
}

func TestBusUnregisterStopsFutureCalls(t *testing.T) {
	bus := NewBus()
	var a, b int32
	sa := bus.Register("a", func(Jump) { atomic.AddInt32(&a, 1) })
	sb := bus.Register("b", func(Jump) { atomic.AddInt32(&b, 1) })

	bus.Broadcast(Jump{Seq: 1, ID: "j1"}) // a=1 b=1

	// 模拟模块 b 卸载：必须在卸载路径注销。
	sb.Unregister()
	sb.Unregister() // 幂等：重复注销不得 panic
	if sb.Active() {
		t.Fatal("注销后句柄应 inactive")
	}
	if bus.Len() != 1 || len(bus.Names()) != 1 || bus.Names()[0] != "a" {
		t.Fatalf("注销后登记表应只剩 a，len=%d names=%v", bus.Len(), bus.Names())
	}

	bus.Broadcast(Jump{Seq: 2, ID: "j2"}) // 只应 a 收到
	if atomic.LoadInt32(&a) != 2 {
		t.Fatalf("在册模块 a 应收到 2 次，实为 %d", a)
	}
	if atomic.LoadInt32(&b) != 1 {
		t.Fatalf("已卸载模块 b 不应再被触发（登记表只增不减会误触发），实为 %d", b)
	}
	if sa.Name() != "a" || !sa.Active() {
		t.Fatal("模块 a 句柄状态异常")
	}
}

func TestBusUnregisterByID(t *testing.T) {
	bus := NewBus()
	var n int32
	s := bus.Register("x", func(Jump) { atomic.AddInt32(&n, 1) })
	if !bus.Unregister(s.id) {
		t.Fatal("按 ID 注销应返回 true")
	}
	if bus.Unregister(s.id) {
		t.Fatal("重复注销应返回 false")
	}
	bus.Broadcast(Jump{Seq: 1, ID: "j1"})
	if atomic.LoadInt32(&n) != 0 {
		t.Fatalf("注销后回调不应执行，实为 %d", n)
	}
}

func TestBusHandlerPanicIsolated(t *testing.T) {
	bus := NewBus()
	var after int32
	bus.Register("bad", func(Jump) { panic("模块爆炸") })
	bus.Register("good", func(Jump) { atomic.AddInt32(&after, 1) })
	// 坏模块 panic 不得阻断好模块接收广播。
	n := bus.Broadcast(Jump{Seq: 1, ID: "j1"})
	if n != 2 {
		t.Fatalf("两个登记都应被调用（panic 被隔离），投递数=%d", n)
	}
	if atomic.LoadInt32(&after) != 1 {
		t.Fatal("panic 隔离后好模块仍应收到一次")
	}
	if bus.Stats().Panics != 1 {
		t.Fatalf("应记录 1 次 panic，实为 %d", bus.Stats().Panics)
	}
}

func TestBusConcurrentRegisterBroadcastUnregisterRace(t *testing.T) {
	bus := NewBus()
	var wg sync.WaitGroup
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			name := "m" + itoa(uint64(i))
			s := bus.Register(name, func(Jump) {})
			bus.Broadcast(Jump{Seq: uint64(i + 1), ID: "c" + itoa(uint64(i))})
			if i%2 == 0 {
				s.Unregister()
			}
		}(i)
	}
	wg.Wait()
	// 仅剩奇数 i 的登记（16 个）。
	if got := bus.Len(); got != 16 {
		t.Fatalf("并发结束后应剩 16 个登记，实为 %d", got)
	}
}

func TestBusNilHandlerPanics(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("nil handler 登记应 panic（装配期错误立即暴露）")
		}
	}()
	NewBus().Register("nil", nil)
}
