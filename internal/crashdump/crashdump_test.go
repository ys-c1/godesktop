package crashdump

import (
	"fmt"
	"testing"
	"time"
)

var base = time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC)

// 造 n 个转储，从 start 起每隔 step 一个，每个 size 字节。
func makeDumps(n int, start time.Time, step time.Duration, size int64) []Dump {
	ds := make([]Dump, 0, n)
	for i := 0; i < n; i++ {
		ds = append(ds, Dump{
			Path:    fmt.Sprintf("crash-%d.dmp", 1000+i),
			PID:     1000 + i,
			Size:    size,
			ModTime: start.Add(time.Duration(i) * step),
		})
	}
	return ds
}

func totalSize(ds []Dump) int64 {
	var s int64
	for _, d := range ds {
		s += d.Size
	}
	return s
}

// 窗口两端核对：恰好压在窗口边界的保留，早一秒的回收。
func TestSweepWindowEdges(t *testing.T) {
	p := Policy{MaxAge: 24 * time.Hour}
	now := base.Add(48 * time.Hour)
	dumps := []Dump{
		{Path: "crash-1.dmp", PID: 1, Size: 10, ModTime: now.Add(-24*time.Hour + time.Second)}, // 窗口内一秒
		{Path: "crash-2.dmp", PID: 2, Size: 10, ModTime: now.Add(-24 * time.Hour)},            // 恰在边界
		{Path: "crash-3.dmp", PID: 3, Size: 10, ModTime: now.Add(-24*time.Hour - time.Second)}, // 窗口外一秒
	}
	keep, drop := Sweep(p, dumps, now)
	if len(keep) != 2 || len(drop) != 1 {
		t.Fatalf("窗口两端分拣不对：keep=%d drop=%d", len(keep), len(drop))
	}
	if drop[0].Path != "crash-3.dmp" {
		t.Fatalf("应回收窗口外一秒的转储，实际回收 %s", drop[0].Path)
	}
}

// 数量与字节上限：超出时先删最旧。
func TestSweepCapsEvictOldest(t *testing.T) {
	dumps := makeDumps(5, base, time.Hour, 100)
	keep, drop := Sweep(Policy{MaxAge: 24 * time.Hour, MaxCount: 2}, dumps, base.Add(5*time.Hour))
	if len(keep) != 2 || keep[0].PID != 1003 {
		t.Fatalf("数量上限应保留最新两个：%+v", keep)
	}
	if len(drop) != 3 {
		t.Fatalf("应回收三个：%+v", drop)
	}
	keep, _ = Sweep(Policy{MaxAge: 24 * time.Hour, MaxBytes: 250}, dumps, base.Add(5*time.Hour))
	if totalSize(keep) > 250 {
		t.Fatalf("字节上限被突破：%d", totalSize(keep))
	}
	if keep[0].PID != 1003 {
		t.Fatalf("字节上限应先删最旧：%+v", keep)
	}
}

// 有上限与没上限摆开：每天 2 次崩溃、每个 100MB、窗口 24 小时，
// 第 15 天无上限是有上限的 15 倍。
func TestBoundedVsUnbounded15x(t *testing.T) {
	const rate, size, window = 2.0, 100<<20, 1.0
	unbounded := UnboundedUsage(rate, size, 15)
	bounded := BoundedUsage(rate, size, window, 15)
	if unbounded != 15*bounded {
		t.Fatalf("第 15 天应差 15 倍：无上限 %d，有上限 %d", unbounded, bounded)
	}
	// 有上限在第 1 天后收敛，第 15 天与第 2 天相同。
	if BoundedUsage(rate, size, window, 15) != BoundedUsage(rate, size, window, 2) {
		t.Fatal("有上限应在窗口后收敛为常数")
	}
}

// 无上限增长是线性的：时间翻倍，占用严格翻倍，没有收敛点。
func TestUnboundedGrowthIsLinear(t *testing.T) {
	const rate, size = 2.0, 100 << 20
	for _, days := range []float64{1, 7, 30, 365} {
		if UnboundedUsage(rate, size, 2*days) != 2*UnboundedUsage(rate, size, days) {
			t.Fatalf("第 %v 天：翻倍性质不成立，增长不是线性", days)
		}
	}
	// 一周 2.8GB 的实测速率外推：一年约 146GB，告警只是时间问题。
	weekly := UnboundedUsage(rate, size, 7)
	if weekly != 14*100<<20 {
		t.Fatalf("一周应攒 1.4GB×2=2.8GB 量级，实际 %d", weekly)
	}
}

// 窗口两端的代价：窗口从 7 天缩到 1 天，磁盘省 7 倍，
// 但可追溯的最早崩溃从 7 天前变成 1 天前，更早的现场永久丢失。
func TestWindowTradeoff(t *testing.T) {
	const rate, size = 2.0, 100 << 20
	now := base.Add(30 * 24 * time.Hour)
	dumps := makeDumps(60, base, 12*time.Hour, size) // 30 天，每天 2 起

	keep7, _ := Sweep(Policy{MaxAge: 7 * 24 * time.Hour}, dumps, now)
	keep1, _ := Sweep(Policy{MaxAge: 24 * time.Hour}, dumps, now)

	if totalSize(keep7) != 7*totalSize(keep1) {
		t.Fatalf("7 天窗口磁盘应为 1 天窗口的 7 倍：%d vs %d", totalSize(keep7), totalSize(keep1))
	}
	oldest7, n7 := Traceable(keep7, now)
	oldest1, n1 := Traceable(keep1, now)
	if oldest7 < 6*24*time.Hour || oldest1 > 24*time.Hour {
		t.Fatalf("可追溯跨度不对：7 天窗口 %v，1 天窗口 %v", oldest7, oldest1)
	}
	if n7 != 14 || n1 != 2 {
		t.Fatalf("可追溯起数不对：7 天窗口 %d 起，1 天窗口 %d 起", n7, n1)
	}
	_ = rate
}
