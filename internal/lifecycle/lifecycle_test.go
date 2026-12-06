package lifecycle

import (
	"errors"
	"sync"
	"testing"
)

// TestDrainBeforeSaveLosesData 复现事故时间线：关窗 → 先排空 → 保存被拒。
// 旧顺序（BeginDrain 后再 Save）必然丢失，这就是 10:00:02 失败的根因。
func TestDrainBeforeSaveLosesData(t *testing.T) {
	m := New()
	m.BeginDrain()
	if err := m.Save(State{LastMsg: "10:00:01 的确认保存"}); !errors.Is(err, ErrDraining) {
		t.Fatalf("排空中 Save 应返回 ErrDraining，实际 %v", err)
	}
	if _, ok := m.Latest(); ok {
		t.Fatal("旧顺序下最后一次状态未应被落盘，但 store 中出现了数据")
	}
}

// TestShutdownPersistsBeforeDrain 验证已证明的规则：保存排在排空之前，
// 且排空等待最后一次落盘完成后才生效，丢失为零。
func TestShutdownPersistsBeforeDrain(t *testing.T) {
	m := New()
	final := State{LastMsg: "10:00:01 的确认保存"}
	if err := m.Shutdown(final); err != nil {
		t.Fatalf("Shutdown 落盘失败: %v", err)
	}
	got, ok := m.Latest()
	if !ok || got.LastMsg != final.LastMsg {
		t.Fatalf("最后一次状态丢失: got=%+v ok=%v", got, ok)
	}
	// 排空位已在落盘之后生效：后续写入被拒。
	if err := m.Save(State{LastMsg: "迟到的写入"}); !errors.Is(err, ErrDraining) {
		t.Fatalf("Shutdown 后 Save 应返回 ErrDraining，实际 %v", err)
	}
}

// TestShutdownIdempotent 重复退出不得覆盖已落盘的最终状态。
func TestShutdownIdempotent(t *testing.T) {
	m := New()
	first := State{LastMsg: "final"}
	if err := m.Shutdown(first); err != nil {
		t.Fatalf("首次 Shutdown 失败: %v", err)
	}
	if err := m.Shutdown(State{LastMsg: "second"}); !errors.Is(err, ErrDraining) {
		t.Fatalf("重复 Shutdown 应返回 ErrDraining，实际 %v", err)
	}
	got, _ := m.Latest()
	if got.LastMsg != "final" {
		t.Fatalf("最终状态被重复退出覆盖: %q", got.LastMsg)
	}
}

// TestShutdownConcurrentSave 并发压力：Shutdown 与普通 Save 同时进行时，
// 任何一次被接受的 Save 都必须能在 Latest 中观察到，不允许出现"返回成功却丢失"；
// Shutdown 返回后排空位必须已生效。
func TestShutdownConcurrentSave(t *testing.T) {
	for i := 0; i < 200; i++ {
		m := New()
		var wg sync.WaitGroup
		var accepted, rejected int64
		var mu sync.Mutex

		wg.Add(2)
		go func() {
			defer wg.Done()
			err := m.Shutdown(State{LastMsg: "shutdown-final"})
			mu.Lock()
			if err == nil {
				accepted++
			} else {
				rejected++
			}
			mu.Unlock()
		}()
		go func() {
			defer wg.Done()
			err := m.Save(State{LastMsg: "racing-save"})
			mu.Lock()
			if err == nil {
				accepted++
			} else {
				rejected++
			}
			mu.Unlock()
		}()
		wg.Wait()

		if accepted+rejected != 2 || accepted < 1 {
			t.Fatalf("第 %d 轮：accepted=%d rejected=%d，期望至少一次落盘、无静默丢失", i, accepted, rejected)
		}
		got, ok := m.Latest()
		if !ok {
			t.Fatalf("第 %d 轮：被接受的写入无法读取，数据丢失", i)
		}
		switch got.LastMsg {
		case "shutdown-final", "racing-save":
		default:
			t.Fatalf("第 %d 轮：读取到未知状态 %q", i, got.LastMsg)
		}
		// Shutdown 已结束，排空位必须生效。
		if err := m.Save(State{LastMsg: "late"}); !errors.Is(err, ErrDraining) {
			t.Fatalf("第 %d 轮：Shutdown 后未进入排空，err=%v", i, err)
		}
	}
}

// TestAcquireRelease 覆盖单实例锁的基本行为。
func TestAcquireRelease(t *testing.T) {
	m := New()
	if !m.Acquire() {
		t.Fatal("首次抢锁应成功")
	}
	if m.Acquire() {
		t.Fatal("已存在实例时抢锁应失败")
	}
	m.Release()
	if !m.Acquire() {
		t.Fatal("释放后抢锁应成功")
	}
}
