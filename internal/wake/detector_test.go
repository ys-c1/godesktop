package wake

import (
	"testing"
	"time"
)

func TestDetectorEmitsExactlyOneJumpPerSuspend(t *testing.T) {
	vc := NewVirtualClock()
	bus := NewBus()
	det := NewDetector(bus, vc, 0) // 默认 MinJump=1s

	// 进程运行到 10s：首次观测只建立基线。
	vc.AdvanceRunning(10 * time.Second)
	if _, ok := det.Observe(EventClockJump); ok {
		t.Fatal("首次观测建立基线，不应发射")
	}

	// 合盖休眠 15s：墙钟 +15s，单调冻结。
	vc.Suspend(15 * time.Second)
	j, ok := det.Observe(EventClockJump)
	if !ok {
		t.Fatal("15s 缺口超过 MinJump，应发射 Jump")
	}
	if j.Gap != int64(15*time.Second) {
		t.Fatalf("Jump 缺口应为 15s，实为 %d", j.Gap)
	}
	if j.Seq != 1 || j.ID != "jump-1" {
		t.Fatalf("Jump 序号/ID 异常: %+v", j)
	}
	if det.Emitted() != 1 || bus.Stats().Broadcasts != 1 || bus.Stats().Deliveries != 0 {
		// 没有登记模块时 Deliveries=0，但 Broadcasts=1。
		t.Fatalf("应只发射 1 次: detector=%d bus=%+v", det.Emitted(), bus.Stats())
	}

	// 唤醒后其他平台事件陆续到达，时钟已重新基线，不得再产生 Jump。
	vc.AdvanceRunning(2 * time.Second)
	for _, k := range []EventKind{EventSystemResume, EventUnlock, EventWindowVisible, EventWindowFocus, EventPageShow} {
		if _, ok := det.Observe(k); ok {
			t.Fatalf("同一轮唤醒的后续来源 %s 不应再次发射", k)
		}
	}
	if det.Emitted() != 1 {
		t.Fatalf("一轮休眠必须只广播一次，探测器发射数=%d", det.Emitted())
	}
}

func TestDetectorSmallGapNoJump(t *testing.T) {
	vc := NewVirtualClock()
	bus := NewBus()
	det := NewDetector(bus, vc, 0)
	vc.AdvanceRunning(5 * time.Second)
	det.Observe(EventClockJump)
	// 100ms 的墙钟/单调差异属于 NTP 微调/噪声，低于阈值。
	vc.AdvanceRunning(100 * time.Millisecond)
	if _, ok := det.Observe(EventClockJump); ok {
		t.Fatal("小于 MinJump 的缺口不应广播")
	}
	if det.Emitted() != 0 {
		t.Fatalf("不应发射，实为 %d", det.Emitted())
	}
}

func TestGapDefinition(t *testing.T) {
	// 正常运行：墙钟与单调同步前进，gap=0。
	if g := Gap(0, 0, int64(10*time.Second), int64(10*time.Second)); g != 0 {
		t.Fatalf("正常运行 gap 应为 0，实为 %d", g)
	}
	// 休眠 15s：墙钟多走 15s，单调不动。
	if g := Gap(int64(10*time.Second), int64(10*time.Second),
		int64(25*time.Second), int64(10*time.Second)); g != int64(15*time.Second) {
		t.Fatalf("休眠缺口应为 15s，实为 %d", g)
	}
}

func TestSystemClockGapConsistent(t *testing.T) {
	c := NewSystemClock()
	w0, m0 := c.WallNanos(), c.MonoNanos()
	time.Sleep(2 * time.Millisecond)
	w1, m1 := c.WallNanos(), c.MonoNanos()
	g := Gap(w0, m0, w1, m1)
	// 真实睡眠 2ms：墙钟/单调增量应接近，缺口远小于 1s 阈值。
	if g < -int64(time.Millisecond) || g > int64(50*time.Millisecond) {
		t.Fatalf("真实短睡的时钟缺口异常: %d ns", g)
	}
}
