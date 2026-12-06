package wake

import (
	"sort"
	"sync"
	"time"
)

// Episode 是一次唤醒片段：同一轮休眠/恢复在汇聚窗口内产生的全部原始信号。
type Episode struct {
	StartWall int64
	EndWall   int64
	Sources   []EventKind // 去重、按 EventSet 顺序排列的规范事件集合
	Signals   int
}

// CoalesceWindow 是把多个平台事件归并为同一次唤醒的时间窗（纳秒）。
// 实测一次合盖唤醒后，resume/unlock/visible/focus 通常在数秒内先后到达，
// 默认 3s 足以汇聚，又不会把两次独立唤醒（间隔通常远大于此）错误合并。
const CoalesceWindow int64 = int64(3 * time.Second)

// CoalesceSignals 把原始唤醒信号按墙钟排序后切成唤醒片段：
// 与片段首信号的墙钟距离 ≤ window 的信号归入同一片段。
//
// 这是“唤醒事件只广播一次”的汇聚层证据：一次合盖可能让核心事件集合里的
// 多个来源各报一次，但它们在这里收敛成一个 Episode，上层只为它构造一个 Jump。
func CoalesceSignals(signals []Signal, window int64) []Episode {
	if len(signals) == 0 {
		return nil
	}
	ss := make([]Signal, len(signals))
	copy(ss, signals)
	sort.SliceStable(ss, func(i, j int) bool { return ss[i].AtWall < ss[j].AtWall })

	var eps []Episode
	start := 0
	sourceSet := map[EventKind]struct{}{}
	for i, s := range ss {
		if i == 0 || s.AtWall-ss[start].AtWall <= window {
			sourceSet[s.Kind] = struct{}{}
			continue
		}
		// 新片段开始：先收尾上一片段 [start, i)。
		eps = append(eps, Episode{
			StartWall: ss[start].AtWall,
			EndWall:   ss[i-1].AtWall,
			Sources:   orderedSources(sourceSet),
			Signals:   i - start,
		})
		start = i
		sourceSet = map[EventKind]struct{}{s.Kind: {}}
	}
	eps = append(eps, Episode{
		StartWall: ss[start].AtWall,
		EndWall:   ss[len(ss)-1].AtWall,
		Sources:   orderedSources(sourceSet),
		Signals:   len(ss) - start,
	})
	return eps
}

// orderedSources 按 EventSet 声明顺序输出事件集合，未知 kind 排末尾。
func orderedSources(set map[EventKind]struct{}) []EventKind {
	out := make([]EventKind, 0, len(set))
	known := map[EventKind]int{}
	for i, e := range EventSet {
		known[e.Kind] = i
	}
	for k := range set {
		out = append(out, k)
	}
	sort.Slice(out, func(i, j int) bool {
		ki, oki := known[out[i]]
		kj, okj := known[out[j]]
		if !oki && !okj {
			return out[i] < out[j]
		}
		if !oki {
			return false
		}
		if !okj {
			return true
		}
		return ki < kj
	})
	return out
}

// Detector 是时钟缺口探测器：周期性（或被任意唤醒信号触发）观测双时钟，
// 一旦发现 gap ≥ minGap，就通过 Bus 广播恰好一个 Jump，并立即以当前坐标
// 重新基线化——此后同一轮唤醒的其他来源再观测到的 gap≈0，不会重复广播。
//
// 它是“即使平台事件全部缺失，也必须能广播一次时间跳变”的可证明兜底。
type Detector struct {
	bus    *Bus
	clock  Clock
	minGap int64

	mu           sync.Mutex
	haveBaseline bool
	lastWall     int64
	lastMono     int64
	seq          uint64
	emitted      int64 // 已发射 Jump 数
}

// NewDetector 建探测器。minGap ≤ 0 时用 MinJump。
func NewDetector(bus *Bus, clock Clock, minGap time.Duration) *Detector {
	g := int64(minGap)
	if g <= 0 {
		g = MinJump
	}
	return &Detector{bus: bus, clock: clock, minGap: g}
}

// Observe 用当前时钟读数做一次缺口检测；检测到跳变则广播 Jump 并返回它。
// sources 是触发本次观测的事件来源（如看门狗传 EventClockJump）。
func (d *Detector) Observe(sources ...EventKind) (Jump, bool) {
	w, m := d.clock.WallNanos(), d.clock.MonoNanos()
	return d.ObserveAt(w, m, sources...)
}

// ObserveAt 用显式坐标检测（确定性仿真/测试用）。
// 返回的第二个值为 true 表示本次观测触发了一次广播。
func (d *Detector) ObserveAt(wall, mono int64, sources ...EventKind) (Jump, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()

	if !d.haveBaseline {
		// 首次观测只建立基线（进程刚启动，尚无“上一次”可比）。
		d.haveBaseline = true
		d.lastWall, d.lastMono = wall, mono
		return Jump{}, false
	}
	gap := Gap(d.lastWall, d.lastMono, wall, mono)
	// 无论是否触发，都把基线推进到本次观测：这是恰好一次的关键。
	d.lastWall, d.lastMono = wall, mono
	if gap < d.minGap {
		return Jump{}, false
	}
	d.seq++
	j := Jump{
		Seq:     d.seq,
		AtWall:  wall,
		Gap:     gap,
		Sources: dedupKinds(sources),
		ID:      jumpID(d.seq),
	}
	d.emitted++
	// Bus 自身还有按 ID 去重的第二道防线。
	d.bus.Broadcast(j)
	return j, true
}

// Emitted 返回探测器已发射的 Jump 数。
func (d *Detector) Emitted() int64 {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.emitted
}

func dedupKinds(in []EventKind) []EventKind {
	seen := map[EventKind]struct{}{}
	out := make([]EventKind, 0, len(in))
	for _, k := range in {
		if k == "" {
			continue
		}
		if _, ok := seen[k]; ok {
			continue
		}
		seen[k] = struct{}{}
		out = append(out, k)
	}
	return orderedSources(seen)
}

func jumpID(seq uint64) string {
	return "jump-" + itoa(seq)
}

// itoa 是不引入 strconv 的小工具（包内多处使用）。
func itoa(n uint64) string {
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}
