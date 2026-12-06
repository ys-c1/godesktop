package wake

import (
	"fmt"
	"sync"
	"sync/atomic"
	"time"
)

// MinJump 是判定一次时间跳变的最小缺口（默认 1s）。
// 小于该值的墙钟/单调差异视为 NTP 微调或调度噪声，不广播 Jump。
const MinJump int64 = int64(time.Second)

// Jump 是“一次唤醒导致的真实时间跳变”事件。
// 一次休眠/恢复周期内，无论平台上报了多少个候选事件，
// 探测器都只构造并广播一个 Jump（Seq 单调递增）。
type Jump struct {
	// Seq 跳变序号，从 1 开始，每次真实跳变 +1。
	Seq uint64
	// AtWall 唤醒后观测到的墙钟坐标（纳秒；仿真为相对时间）。
	AtWall int64
	// Gap 墙钟增量与单调增量之差，即休眠/跳变缺口（纳秒）。
	Gap int64
	// Sources 汇聚成本次 Jump 的规范事件集合（去重、有序）。
	Sources []EventKind
	// ID 是幂等标识（"jump-<seq>"）；Bus 对重复 ID 的广播去重，
	// 作为“只广播一次”的第二道防线。
	ID string
}

// GapDuration 以 time.Duration 返回缺口。
func (j Jump) GapDuration() time.Duration { return time.Duration(j.Gap) }

// Handler 是模块登记的唤醒回调。每个模块各自登记一个；
// 回调内应当用 Jump.Gap 把自己的定时器重新对齐到真实时间。
type Handler func(Jump)

// Subscription 是一次登记的句柄。模块卸载时必须调用 Unregister，
// 否则登记表只增不减，卸载模块的旧回调仍会被后续唤醒触发（误触发）。
type Subscription struct {
	id   uint64
	name string
	bus  *Bus
	once sync.Once
	// active 标记登记是否仍有效；Unregister 后为 false。
	active atomic.Bool
}

// Unregister 注销本登记，幂等：重复调用安全，且之后不会再收到广播。
// 必须在模块卸载/关闭路径上调用（例如 Module.Close 或 lifecycle drain）。
func (s *Subscription) Unregister() {
	if s == nil {
		return
	}
	s.once.Do(func() {
		s.active.Store(false)
		s.bus.remove(s.id)
	})
}

// Name 返回登记时的模块名（诊断用）。
func (s *Subscription) Name() string { return s.name }

// Active 报告登记是否仍有效。
func (s *Subscription) Active() bool { return s.active.Load() }

// entry 是登记表中的一条记录。
type entry struct {
	id      uint64
	name    string
	handler Handler
}

// Bus 是唤醒时间跳变事件的登记表与广播器。
//
// 语义保证：
//   - 多个模块各自 Register，一次 Broadcast 会 fan-out 给当前所有有效登记；
//   - 每个 Jump（按 ID 去重）对每个登记恰好投递一次；
//   - Unregister 后该登记立即从表中删除，后续广播不再调用；
//   - 广播时先快照登记再在锁外调用回调，回调里注销/登记不会死锁；
//   - 单个模块回调 panic 被隔离计数，不影响其他模块。
type Bus struct {
	mu       sync.RWMutex
	nextID   uint64
	subs     map[uint64]*entry
	order    []uint64 // 登记顺序，保证广播顺序确定
	seenJump map[string]struct{}

	broadcasts    atomic.Int64 // 实际发起的广播次数（去重后）
	deliveries    atomic.Int64 // 成功投递次数
	duplicateJump atomic.Int64 // 被 ID 去重压制的重复广播
	panics        atomic.Int64 // 回调 panic 次数
}

// NewBus 建一个空登记表。
func NewBus() *Bus {
	return &Bus{
		subs:     make(map[uint64]*entry),
		seenJump: make(map[string]struct{}),
	}
}

// Register 以模块名登记回调，返回注销句柄。
// name 仅用于日志/指标与调试；允许重名（不同模块同名也各自独立登记）。
// handler 为 nil 时返回 nil 并计入调用方错误（这里直接 panic 属于编程错误，
// 与既有包对非法选项返回 error 的风格不同：登记是装配期动作，应立即暴露）。
func (b *Bus) Register(name string, h Handler) *Subscription {
	if h == nil {
		panic("wake: Register handler 不能为 nil")
	}
	b.mu.Lock()
	b.nextID++
	id := b.nextID
	b.subs[id] = &entry{id: id, name: name, handler: h}
	b.order = append(b.order, id)
	b.mu.Unlock()

	s := &Subscription{id: id, name: name, bus: b}
	s.active.Store(true)
	return s
}

// remove 由 Subscription.Unregister 调用。
func (b *Bus) remove(id uint64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if _, ok := b.subs[id]; !ok {
		return
	}
	delete(b.subs, id)
	for i, x := range b.order {
		if x == id {
			b.order = append(b.order[:i], b.order[i+1:]...)
			break
		}
	}
}

// Unregister 按登记 ID 注销（一般用 Subscription.Unregister）。
func (b *Bus) Unregister(id uint64) bool {
	b.mu.Lock()
	_, ok := b.subs[id]
	if ok {
		delete(b.subs, id)
		for i, x := range b.order {
			if x == id {
				b.order = append(b.order[:i], b.order[i+1:]...)
				break
			}
		}
	}
	b.mu.Unlock()
	return ok
}

// Len 返回当前有效登记数（登记表不得只增不减：卸载后应回落）。
func (b *Bus) Len() int {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return len(b.subs)
}

// Names 返回当前登记的模块名（按登记顺序，拷贝）。
func (b *Bus) Names() []string {
	b.mu.RLock()
	defer b.mu.RUnlock()
	out := make([]string, 0, len(b.order))
	for _, id := range b.order {
		out = append(out, b.subs[id].name)
	}
	return out
}

// Broadcast 把一个 Jump 投递给所有有效登记。
// 同一 Jump.ID 的重复广播只生效一次（返回 false 表示被去重压制）。
// 返回本次实际投递的回调数。
func (b *Bus) Broadcast(j Jump) (delivered int) {
	if j.ID == "" {
		j.ID = fmt.Sprintf("jump-%d", j.Seq)
	}
	b.mu.Lock()
	if _, dup := b.seenJump[j.ID]; dup {
		b.mu.Unlock()
		b.duplicateJump.Add(1)
		return 0
	}
	b.seenJump[j.ID] = struct{}{}
	snap := make([]*entry, 0, len(b.order))
	for _, id := range b.order {
		if e, ok := b.subs[id]; ok {
			snap = append(snap, e)
		}
	}
	b.mu.Unlock()

	b.broadcasts.Add(1)
	for _, e := range snap {
		// 快照之后该登记可能已被卸载；Unregister 会从 map/order 删除，
		// 但本次广播开始时它仍有效，按“广播时刻在册”投递一次是可接受的；
		// 关键是卸载后的“下一次”广播绝不会再调用它（有测试锁定）。
		b.safeCall(e, j)
		delivered++
		b.deliveries.Add(1)
	}
	return delivered
}

func (b *Bus) safeCall(e *entry, j Jump) {
	defer func() {
		if r := recover(); r != nil {
			b.panics.Add(1)
		}
	}()
	e.handler(j)
}

// Stats 是登记表的可观测计数。
type Stats struct {
	Registrations  int64
	Broadcasts     int64
	Deliveries     int64
	DuplicateJumps int64
	Panics         int64
	Active         int
}

// Stats 快照计数。Registrations 用 nextID 近似（含已注销）。
func (b *Bus) Stats() Stats {
	b.mu.RLock()
	reg := b.nextID
	active := len(b.subs)
	b.mu.RUnlock()
	return Stats{
		Registrations:  int64(reg),
		Broadcasts:     b.broadcasts.Load(),
		Deliveries:     b.deliveries.Load(),
		DuplicateJumps: b.duplicateJump.Load(),
		Panics:         b.panics.Load(),
		Active:         active,
	}
}
