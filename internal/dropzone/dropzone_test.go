package dropzone

import (
	"testing"
	"time"
)

func TestParseCaseInsensitive(t *testing.T) {
	v := Parse([]string{"/a/IMG.PNG", "/a/x.exe"}, []string{".png", ".jpg"})
	if len(v.Accepted) != 1 || len(v.Rejected) != 1 {
		t.Fatalf("判定不对：%+v", v)
	}
}

func TestHeadAllowed(t *testing.T) {
	if !HeadAllowed([]byte{0x89, 'P', 'N', 'G'}, []byte{0x89, 'P', 'N', 'G'}) {
		t.Fatal("文件头应匹配")
	}
	if HeadAllowed([]byte{0x89}, []byte{0x89, 'P'}) {
		t.Fatal("长度不足应拒绝")
	}
}

func TestDepth(t *testing.T) {
	if !DepthOK("a/b", 2) || DepthOK("a/b/c", 2) {
		t.Fatal("深度判定不对")
	}
}

func TestHoverThrottle(t *testing.T) {
	// 窗口取抖动半周期与延迟预算之间：50ms 以内合并失败，100ms 以上全部迟到。
	h, err := NewHover(66 * time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	t0 := time.Unix(0, 0)
	at := t0
	changed := 0
	// 20Hz 的边界抖动：每 50ms 翻转一次，持续 1s。
	for i := 1; i <= 20; i++ {
		at = at.Add(TremorHalf)
		if h.Event(at, i%2 == 1) {
			changed++
		}
	}
	if changed != 0 {
		t.Fatalf("抖动应被合并，实际翻转 %d 次", changed)
	}
	if h.Inside() {
		t.Fatal("抖动期间显示状态应保持未悬停")
	}
	// 抖动结束后的真实进入：窗口到期前不提交，到期后提交。
	if h.Event(at, true) {
		t.Fatal("窗口未到不应提交")
	}
	if !h.Advance(at.Add(66*time.Millisecond)) || !h.Inside() {
		t.Fatal("稳定后应提交为悬停")
	}
}

func TestHoverWindowIsTimeBased(t *testing.T) {
	// 同一时间窗下，事件频率翻倍不应改变提交结果，计数节流会在这里失效。
	for _, gap := range []time.Duration{25 * time.Millisecond, 5 * time.Millisecond} {
		h, _ := NewHover(66 * time.Millisecond)
		at := time.Unix(0, 0)
		h.Event(at, true)
		if h.Inside() {
			t.Fatal("窗口未到不应进入")
		}
		for i := 0; i < 4; i++ {
			at = at.Add(gap)
			if i%2 == 0 {
				h.Event(at, false)
			} else {
				h.Event(at, true)
			}
		}
		if h.Inside() {
			t.Fatal("抖动期间不应进入")
		}
		if !h.Advance(at.Add(66*time.Millisecond)) || !h.Inside() {
			t.Fatal("稳定后应进入")
		}
	}
}

func TestHoverWindowInterval(t *testing.T) {
	for _, hz := range []int{60, 120, 240} {
		min, max, err := WindowInterval(hz)
		if err != nil {
			t.Fatal(err)
		}
		if min != TremorHalf || max <= min {
			t.Fatalf("%dHz 区间不对：%v~%v", hz, min, max)
		}
		if max+time.Second/time.Duration(hz) > LatencyBudget {
			t.Fatalf("%dHz 上界超出延迟预算", hz)
		}
		// 帧数折算：同一窗口在高刷屏上占更多帧，但时间不变
		frames, err := FramesForWindow(hz, 66*time.Millisecond)
		if err != nil {
			t.Fatal(err)
		}
		back, err := WindowForFrames(hz, frames)
		if err != nil || back < 66*time.Millisecond {
			t.Fatalf("%dHz 折算往返不对：%d 帧 -> %v", hz, frames, back)
		}
	}
	// 高刷屏一帧更短，上界更大；但若按固定帧数取参，时间窗会随刷新率缩小
	d60, _ := WindowForFrames(60, 4)
	d240, _ := WindowForFrames(240, 4)
	if d240 >= d60 {
		t.Fatalf("同样 4 帧在高刷屏上应更短：%v vs %v", d240, d60)
	}
}
