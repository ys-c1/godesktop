package wake

import "time"

// TimerClass 是定时器类别。题目要求核对“各类定时器”在监听缺失时的漂移，
// 这里覆盖桌面窗口里最常见的五类：周期轮询、一次性超时、防抖、节流、墙钟计划。
type TimerClass string

const (
	// ClassInterval 固定周期重复定时器（setInterval / 心跳 / 轮询）。
	ClassInterval TimerClass = "interval"
	// ClassTimeout 一次性定时器（setTimeout / IPC 同步超时 / Toast）。
	ClassTimeout TimerClass = "timeout"
	// ClassDebounce  trailing 防抖（窗口 resize、搜索输入）。
	ClassDebounce TimerClass = "debounce"
	// ClassThrottle 节流（指针/滚动/拖放事件）。
	ClassThrottle TimerClass = "throttle"
	// ClassSchedule 墙钟网格计划（灰度放量检查、托盘规则刷新等按真实钟点运行的任务）。
	ClassSchedule TimerClass = "schedule"
)

// Policy 是唤醒跳变后的两种（及对照的两种细化）处置做法。
type Policy string

const (
	// PolicyLegacy 不补齐：模块没有登记 Jump（或登记了但不处理），
	// 定时器继续跑在冻结过的单调坐标上，唤醒后整个墙钟调度被平移缺口 S。
	PolicyLegacy Policy = "legacy-no-listener"
	// PolicyCatchAll 朴素补齐：把休眠区间内漏掉的槽位在唤醒瞬间全部补发，
	// 所有任务在同一刻爆发（惊群），随后从唤醒时刻自我重锚。
	PolicyCatchAll Policy = "catch-all-burst"
	// PolicyCoalesce 合并补齐：每个任务至多补一次（漏掉的多轮合并为一个触发），
	// 之后回到原相位的真实墙钟网格。
	PolicyCoalesce Policy = "coalesce-realign"
	// PolicyStaggered 错峰补齐（推荐）：合并后的补发按登记序在有界窗口内均匀拉平，
	// 既消除漂移又不制造唤醒雪崩。
	PolicyStaggered Policy = "staggered-catchup"
	// PolicyWallGrid 只重对齐：不补发历史槽位，下一次触发直接回到原墙钟相位网格，
	// 漂移为 0（周期任务的标准做法）。
	PolicyWallGrid Policy = "wall-grid-realign"
)

// Spec 是一个定时器的确定性描述，时间坐标全部为相对 t=0 的纳秒整数。
// 周期类用 Period+Phase 定义网格 g_k = Phase + k*Period；
// 一次性/防抖类用 Deadline 表示唯一截止时刻，Scale 是漂移归一化尺度
// （周期，或超时时长/防抖窗）。
type Spec struct {
	ID       string
	Module   string
	Class    TimerClass
	Period   int64
	Phase    int64
	Deadline int64
	Scale    int64
	// ScaleLabel 是漂移归一化尺度的人类可读说明（仅仿真/报告用）。
	ScaleLabel string
}

// floorDiv 返回 floor(a/b)，b 必须为正。Go 的整数除法对负数向零取整，
// 而网格相位计算需要向下取整（例如 t-phi 为负时）。
func floorDiv(a, b int64) int64 {
	q := a / b
	if a%b != 0 && a < 0 {
		q--
	}
	return q
}

// FirstGridAfter 返回网格 Phase+k*Period 中严格大于 t 的最小点。
func FirstGridAfter(phase, period, t int64) int64 {
	if period <= 0 {
		return t
	}
	k := floorDiv(t-phase, period) + 1
	return phase + k*period
}

// GridPointsIn 返回网格中满足 lo < g <= hi 的所有点（升序）。
func GridPointsIn(phase, period, lo, hi int64) []int64 {
	if period <= 0 || hi <= lo {
		return nil
	}
	k := floorDiv(lo-phase, period) + 1 // 第一个 > lo 的 k
	var out []int64
	for {
		g := phase + k*period
		if g > hi {
			break
		}
		out = append(out, g)
		k++
	}
	return out
}

// MissedSlots 返回休眠区间 (close, wake] 内被休眠吞掉的名义触发时刻。
// 周期类按网格；一次性/防抖类看 Deadline 是否落在区间内。
func MissedSlots(s Spec, close, wake int64) []int64 {
	switch s.Class {
	case ClassTimeout, ClassDebounce:
		if s.Deadline > close && s.Deadline <= wake {
			return []int64{s.Deadline}
		}
		return nil
	default:
		return GridPointsIn(s.Phase, s.Period, close, wake)
	}
}

// NominalFirstAfterClose 是合盖时刻 close 之后的第一个名义触发时刻
// （地面真值网格上的下一个截止）。
func NominalFirstAfterClose(s Spec, close int64) int64 {
	switch s.Class {
	case ClassTimeout, ClassDebounce:
		return s.Deadline
	default:
		return FirstGridAfter(s.Phase, s.Period, close)
	}
}

// LegacyActualFirst 计算“不补齐/漏登记”时唤醒后第一次实际发射的墙钟时刻。
//
// 模型：定时器截止记在单调坐标；合盖时 wall=mono=close（启动后同步），
// 休眠 S 期间 mono 冻结在 close、wall 走到 wake=close+S；唤醒后运行段
// dWall=dMono，映射偏移变为 wall = mono + S。因此 close 之后的网格点 g
// （其 mono 坐标就是 g）实际在墙钟 g+S 发射，相对名义时刻 g 的漂移恒为 S。
func LegacyActualFirst(s Spec, close, sleep int64) int64 {
	g := NominalFirstAfterClose(s, close)
	return g + sleep
}

// WallRealignFirst 计算 Jump 驱动、回到真实墙钟相位网格后的第一次发射：
// 直接取 wake 之后的第一个原网格点（一次性类取其截止之后的下一周期不适用，
// 一次性定时器在 Jump 时若已过期则由合并补发处理，这里返回 wake 表示立即回收）。
func WallRealignFirst(s Spec, wake int64) int64 {
	switch s.Class {
	case ClassTimeout, ClassDebounce:
		if s.Deadline <= wake {
			return wake // 过期的一次性触发由合并补发在唤醒点执行一次
		}
		return s.Deadline
	default:
		return FirstGridAfter(s.Phase, s.Period, wake)
	}
}

// Duration helpers 让场景常量可读。
func secs(n float64) int64 { return int64(n * float64(time.Second)) }
func ms(n int64) int64     { return n * int64(time.Millisecond) }

// NearestIsolation 统计首射时刻中“与任何其他任务首射距离 ≥ eps”的任务数。
// 这是任务级错峰口径：每个任务唤醒后的第一次发射若不与任何任务撞在
// eps 碰撞窗内，就算一个错峰任务。
func NearestIsolation(firsts []int64, eps int64) (isolated int, share float64) {
	n := len(firsts)
	if n == 0 {
		return 0, 1
	}
	for i, x := range firsts {
		ok := true
		for j, y := range firsts {
			if i == j {
				continue
			}
			d := x - y
			if d < 0 {
				d = -d
			}
			if d < eps {
				ok = false
				break
			}
		}
		if ok {
			isolated++
		}
	}
	return isolated, float64(isolated) / float64(n)
}

// SlotSoloShare 是时间片口径的错峰率：把所有发射时刻按 bin 宽度分桶，
// 统计“仅含一个不同任务”的活动桶占比，以及落在独占桶的发射事件占比。
func SlotSoloShare(firesByTask map[string][]int64, origin, bin int64) (bucketShare, eventShare float64, occupied, soloBuckets, maxConcurrency int) {
	buckets := map[int64]map[string]struct{}{}
	events := 0
	for tid, fs := range firesByTask {
		for _, x := range fs {
			if x < origin {
				continue
			}
			k := (x - origin) / bin
			set, ok := buckets[k]
			if !ok {
				set = map[string]struct{}{}
				buckets[k] = set
			}
			set[tid] = struct{}{}
			events++
		}
	}
	eventSolo := 0
	for k, set := range buckets {
		if len(set) > maxConcurrency {
			maxConcurrency = len(set)
		}
		if len(set) == 1 {
			soloBuckets++
		}
		_ = k
	}
	occupied = len(buckets)
	for tid, fs := range firesByTask {
		for _, x := range fs {
			if x < origin {
				continue
			}
			k := (x - origin) / bin
			if len(buckets[k]) == 1 {
				eventSolo++
			}
			_ = tid
		}
	}
	if occupied > 0 {
		bucketShare = float64(soloBuckets) / float64(occupied)
	} else {
		bucketShare = 1
	}
	if events > 0 {
		eventShare = float64(eventSolo) / float64(events)
	} else {
		eventShare = 1
	}
	return
}
