// Package watch 管理项目目录的文件监控句柄。
//
// 每条系统监控（inotify/kqueue 等）占一个进程句柄，句柄总量有限。
// 本包按“最近访问”收敛监控范围：
//
//   - 只有活跃目录持有监控句柄，数量不超过 MaxHandles；
//   - 超出预算的冷目录退到后台轮询，不占句柄；
//   - 目录关闭立即回收句柄，回收出的句柄优先补给失败的目录，
//     没有失败目录时补给最近访问的冷目录，避免句柄长期闲置；
//   - 失败自动补挂，连续失败达到 MaxRetries 次后放弃并产生告警，
//     被放弃的目录仍保留轮询兜底，不会完全失去监控。
package watch

import (
	"fmt"
	"sort"
)

// DefaultMaxRetries 是连续补挂失败的默认上限。
const DefaultMaxRetries = 3

// DefaultPollEvery 是冷目录的默认轮询间隔（逻辑 tick）。
const DefaultPollEvery = 4

// Options 是监控器参数。
type Options struct {
	// MaxHandles 是可同时持有监控句柄的目录数上限；<=0 表示不限量。
	MaxHandles int
	// DeviceLimit 是进程实际可用的系统句柄上限；<=0 表示不做设备限制。
	// 不限量模式下，超过该值的新监控会失败；限量模式下预算会被压到该值。
	DeviceLimit int
	// PollEvery 是冷目录后台轮询间隔（以逻辑 tick 计）。
	PollEvery int
	// MaxRetries 是连续失败上限，达到后放弃补挂并告警。
	MaxRetries int
}

// DefaultOptions 返回默认参数。
func DefaultOptions() Options {
	return Options{MaxHandles: 24, DeviceLimit: 64, PollEvery: DefaultPollEvery, MaxRetries: DefaultMaxRetries}
}

// State 是一个目录当前的监控状态。
type State int

const (
	// StateClosed 表示目录未打开，或已经关闭并从监控范围移除。
	StateClosed State = iota
	// StateHot 表示目录持有监控句柄，事件实时上报。
	StateHot
	// StateCold 表示目录因活跃度不足退到后台轮询。
	StateCold
	// StateRetrying 表示挂载失败，等待下一次补挂；期间用轮询兜底。
	StateRetrying
	// StateAbandoned 表示连续失败达到上限，已放弃补挂并告警；
	// 目录仍在轮询兜底。
	StateAbandoned
)

func (s State) String() string {
	switch s {
	case StateHot:
		return "hot"
	case StateCold:
		return "cold"
	case StateRetrying:
		return "retrying"
	case StateAbandoned:
		return "abandoned"
	default:
		return "closed"
	}
}

// Alert 是一条放弃补挂的告警。
type Alert struct {
	Dir      string
	Failures int
	Reason   string
	Tick     int64
}

// Stats 是监控器的累计计数。
type Stats struct {
	Opens      int // Open 新目录次数
	Attempts   int // 挂载尝试次数（含补挂）
	WatchOK    int // 挂载成功次数
	Failures   int // 挂载失败次数
	Retries    int // 其中属于补挂的尝试次数
	Demoted    int // 因预算不足被降为冷目录的次数
	Reclaimed  int // 关闭目录回收的句柄数
	Backfilled int // 回收后自动补上的句柄数
	Abandoned  int // 放弃补挂的目录数
	Polls      int // 后台轮询执行的次数
}

// WatchFailureRate 是挂载失败占总尝试的比例。
func (s Stats) WatchFailureRate() float64 {
	if s.Attempts == 0 {
		return 0
	}
	return float64(s.Failures) / float64(s.Attempts)
}

// Scope 是当前全部打开目录的监控分层，各层均按最近访问从新到旧排序。
type Scope struct {
	Watched   []string // 持有句柄的目录
	Cold      []string // 因活跃度不足退到轮询的目录
	Retrying  []string // 挂载失败、等待补挂的目录
	Abandoned []string // 已放弃补挂、仅轮询兜底的目录
}

type entry struct {
	id         string
	state      State
	lastAccess int64 // 逻辑 tick，值越大越新
	attempts   int   // 已尝试挂载次数
	fails      int   // 连续失败次数，成功即清零
}

// Manager 是一个目录监控句柄管理器，非并发安全。
type Manager struct {
	opt      Options
	tick     int64
	entries  map[string]*entry
	used     int // 已成功持有的句柄数
	stats    Stats
	alerts   []Alert
	failNext map[string]int // 注入的瞬时故障次数，供测试与演示使用
}

// New 建监控器。
func New(opt Options) *Manager {
	if opt.PollEvery <= 0 {
		opt.PollEvery = DefaultPollEvery
	}
	if opt.MaxRetries <= 0 {
		opt.MaxRetries = DefaultMaxRetries
	}
	return &Manager{opt: opt, entries: map[string]*entry{}, failNext: map[string]int{}}
}

// cap 返回限量模式下的句柄预算；返回 -1 表示不限量。
// 若设备上限更低，限量预算会被压到设备上限，避免可预见的失败。
func (m *Manager) cap() int {
	if m.opt.MaxHandles <= 0 {
		return -1
	}
	c := m.opt.MaxHandles
	if m.opt.DeviceLimit > 0 && m.opt.DeviceLimit < c {
		c = m.opt.DeviceLimit
	}
	return c
}

// Open 登记并挂载一个目录。新目录总是视为最近访问。
// 已打开的目录等价于一次 Touch。
func (m *Manager) Open(id string) State {
	if id == "" {
		return StateClosed
	}
	m.tick++
	if e, ok := m.entries[id]; ok {
		return m.touch(e)
	}
	e := &entry{id: id, state: StateCold, lastAccess: m.tick}
	m.entries[id] = e
	m.stats.Opens++
	m.promote(e)
	return e.state
}

// Touch 记录一次目录访问，并按需把目录提升为热目录。
// 目录不存在时返回 StateClosed。
func (m *Manager) Touch(id string) State {
	if e, ok := m.entries[id]; ok {
		return m.touch(e)
	}
	return StateClosed
}

func (m *Manager) touch(e *entry) State {
	m.tick++
	e.lastAccess = m.tick
	switch e.state {
	case StateCold, StateRetrying:
		m.promote(e)
	}
	return e.state
}

// promote 尝试给目录挂上句柄。预算已满时先选最久未访问的热目录作为
// 降级候选；只有挂载成功才真正释放候选，失败时候选保持热目录不变。
func (m *Manager) promote(e *entry) {
	if e.state == StateHot || e.state == StateAbandoned {
		return
	}
	var victim *entry
	if c := m.cap(); c >= 0 && m.used >= c {
		victim = m.lruHot()
		if victim == nil {
			// 没有可降级的热目录，只能轮询。
			e.state = StateCold
			return
		}
	}
	probe := m.used
	if victim != nil {
		probe-- // 预留即将释放的句柄
	}
	if !m.tryAttach(e, probe) {
		return // e 已由 failAttempt 置为 retrying/abandoned
	}
	if victim != nil {
		victim.state = StateCold
		m.used--
		m.stats.Demoted++
	}
	m.used++
}

// tryAttach 执行一次挂载尝试；失败时完成计数与状态迁移。
func (m *Manager) tryAttach(e *entry, used int) bool {
	m.stats.Attempts++
	e.attempts++
	if e.attempts > 1 {
		m.stats.Retries++
	}
	if n := m.failNext[e.id]; n > 0 {
		m.failNext[e.id] = n - 1
		m.failAttempt(e, "模拟挂载故障")
		return false
	}
	if m.opt.DeviceLimit > 0 && used >= m.opt.DeviceLimit {
		m.failAttempt(e, "监控句柄耗尽")
		return false
	}
	e.state = StateHot
	e.fails = 0
	m.stats.WatchOK++
	return true
}

func (m *Manager) failAttempt(e *entry, reason string) {
	m.stats.Failures++
	e.fails++
	if e.fails >= m.opt.MaxRetries {
		e.state = StateAbandoned
		m.stats.Abandoned++
		m.alerts = append(m.alerts, Alert{Dir: e.id, Failures: e.fails, Reason: reason, Tick: m.tick})
		return
	}
	e.state = StateRetrying
}

// Close 关闭目录并立即回收句柄，随后自动补位。
// 目录不存在时返回 false。
func (m *Manager) Close(id string) bool {
	e, ok := m.entries[id]
	if !ok {
		return false
	}
	delete(m.entries, id)
	if e.state == StateHot {
		m.used--
		m.stats.Reclaimed++
	}
	m.backfill()
	return true
}

// backfill 把空闲句柄补给失败的目录（优先），再补给最近访问的冷目录。
// 每轮补位每个候选最多尝试一次，避免在同一次回收里连续重试同一个目录。
//
// 限量模式下预算已满就不尝试，避免把“预算不够”误记成监控失败；
// 不限量模式没有预算兜底，设备句柄耗尽时会真实失败，重试到上限后放弃。
func (m *Manager) backfill() {
	attempted := map[string]bool{}
	for {
		if c := m.cap(); c >= 0 && m.used >= c {
			return
		}
		e := m.nextCandidate(attempted)
		if e == nil {
			return
		}
		atDeviceLimit := m.opt.DeviceLimit > 0 && m.used >= m.opt.DeviceLimit
		if atDeviceLimit && e.state != StateRetrying {
			return // 冷目录没有句柄可给；等待中的目录仍要重试到放弃上限
		}
		attempted[e.id] = true
		if !m.tryAttach(e, m.used) {
			continue
		}
		m.used++
		m.stats.Backfilled++
	}
}

// nextCandidate 选下一个补位目录：失败的目录优先，同类中最近访问优先。
func (m *Manager) nextCandidate(skip map[string]bool) *entry {
	var best *entry
	for _, e := range m.entries {
		if skip[e.id] {
			continue
		}
		if e.state != StateRetrying && e.state != StateCold {
			continue
		}
		if best == nil || betterCandidate(e, best) {
			best = e
		}
	}
	return best
}

func betterCandidate(a, b *entry) bool {
	if a.state != b.state {
		return a.state == StateRetrying
	}
	return a.lastAccess > b.lastAccess
}

func (m *Manager) lruHot() *entry {
	var best *entry
	for _, e := range m.entries {
		if e.state != StateHot {
			continue
		}
		if best == nil || e.lastAccess < best.lastAccess {
			best = e
		}
	}
	return best
}

// Poll 执行一次后台轮询：先尝试补挂等待中的目录，再返回本轮要扫描的
// 冷目录（含补挂失败与已放弃的目录，均为轮询兜底），按最近访问排序。
func (m *Manager) Poll() []string {
	m.stats.Polls++
	m.backfill()
	return m.Polled()
}

// OnDemand 返回当前按需持有监控句柄的目录集合，按最近访问从新到旧排序。
// 集合大小受 MaxHandles 与 DeviceLimit 约束。
func (m *Manager) OnDemand() []string { return m.ids(StateHot) }

// Watched 是 OnDemand 的同义入口。
func (m *Manager) Watched() []string { return m.OnDemand() }

// Polled 返回退到后台轮询的目录（冷目录、补挂中与已放弃的目录）。
func (m *Manager) Polled() []string {
	return m.ids(StateCold, StateRetrying, StateAbandoned)
}

// Scope 返回完整的三层监控范围。
func (m *Manager) Scope() Scope {
	return Scope{
		Watched:   m.ids(StateHot),
		Cold:      m.ids(StateCold),
		Retrying:  m.ids(StateRetrying),
		Abandoned: m.ids(StateAbandoned),
	}
}

// StateOf 返回目录状态，未知目录返回 StateClosed。
func (m *Manager) StateOf(id string) State {
	if e, ok := m.entries[id]; ok {
		return e.state
	}
	return StateClosed
}

// UsedHandles 返回当前已占用的句柄数。
func (m *Manager) UsedHandles() int { return m.used }

// FreeHandles 返回还能挂载的句柄数；不限量且无设备限制时返回 -1。
func (m *Manager) FreeHandles() int {
	if c := m.cap(); c >= 0 {
		return c - m.used
	}
	if m.opt.DeviceLimit > 0 {
		return m.opt.DeviceLimit - m.used
	}
	return -1
}

// Stats 返回累计计数。
func (m *Manager) Stats() Stats { return m.stats }

// Alerts 返回放弃补挂的告警副本。
func (m *Manager) Alerts() []Alert {
	return append([]Alert(nil), m.alerts...)
}

// InjectFailure 让指定目录接下来的 n 次挂载失败，用于演示与测试。
func (m *Manager) InjectFailure(id string, n int) {
	if n > 0 {
		m.failNext[id] = n
	}
}

func (m *Manager) ids(states ...State) []string {
	out := make([]string, 0, len(m.entries))
	for _, e := range m.entries {
		for _, st := range states {
			if e.state == st {
				out = append(out, e.id)
				break
			}
		}
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := m.entries[out[i]], m.entries[out[j]]
		if a.lastAccess != b.lastAccess {
			return a.lastAccess > b.lastAccess
		}
		return a.id < b.id
	})
	return out
}

// String 便于日志排查。
func (m *Manager) String() string {
	return fmt.Sprintf("handles=%d/%d hot=%d polled=%d failures=%d/%d",
		m.used, m.cap(), len(m.OnDemand()), len(m.Polled()),
		m.stats.Failures, m.stats.Attempts)
}
