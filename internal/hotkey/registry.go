package hotkey

import (
	"fmt"
	"sync"
)

// 绑定状态。
const (
	// StatusActive 已注册成功并生效。
	StatusActive = "active"
	// StatusPending 回执失败，降级挂起，等待重试；必须伴随一条提示条。
	StatusPending = "pending"
)

// AckFunc 是向系统层注册键位的回执函数：成功返回 nil。
// 真实实现应包装 OS 的 RegisterHotKey / Carbon / X11 调用，
// 严禁“发完即返回 nil”——没有系统回执就等于没有注册。
type AckFunc func(Chord) error

// Binding 是一条应用内快捷键绑定。
type Binding struct {
	ID     string
	Window string // 所属窗口，弹窗要告诉用户是哪个窗口的键位被占
	Chord  Chord
	Status string
}

// AlertLevel 是提示级别。
type AlertLevel string

const (
	// AlertModal 阻断式弹窗：注册阶段的确定性冲突。
	AlertModal AlertLevel = "modal"
	// AlertBanner 非阻断提示条：回执不确定/失败的降级提示，禁止静默。
	AlertBanner AlertLevel = "banner"
)

// Alert 是一次用户提示。
type Alert struct {
	Level   AlertLevel
	Window  string
	Binding string
	Chord   string
	Owner   string // 冲突占用方；回执失败时为空
	Message string
}

// Notifier 是 UI 出口。弹窗与提示条都走这里，便于测试断言“没有静默路径”。
type Notifier interface {
	// Modal 弹一次阻断提示，返回用户是否选择“立即换绑”。
	Modal(a Alert) bool
	// Banner 升起一条非阻断提示条，返回提示条 ID。
	Banner(a Alert) string
	// DismissBanner 收起提示条。
	DismissBanner(id string)
}

// Stats 是换绑与失败统计。口径见 docs/hotkey-conflict-spec.md。
type Stats struct {
	RegisterTotal   int // 注册尝试总次数（含被拦截的冲突）
	ConflictBlocked int // 检测阶段拦截：保留位或应用内互斥
	AckFailed       int // 回执失败（系统层拒绝或超时）
	RebindTotal     int // 因冲突发起的换绑尝试
	RebindOK        int // 换绑后注册成功
	RebindBlocked   int // 换绑候选仍冲突，被拦截
	RecheckTotal    int // 挂起绑定的重试次数
	RecheckOK       int // 重试后恢复
}

// RebindSuccessRate 换绑成功率 = 成功换绑 / 换绑尝试。
// 注意：回执失败进入挂起的样本不计入分母（那是系统可用性问题，
// 不是换绑候选选择问题），由 AckFailed 单独统计。无样本返回 -1。
func (s Stats) RebindSuccessRate() float64 {
	if s.RebindTotal == 0 {
		return -1
	}
	return float64(s.RebindOK) / float64(s.RebindTotal)
}

// Registry 管应用全部全局快捷键绑定。
type Registry struct {
	mu       sync.Mutex
	detector *Detector
	ack      AckFunc
	notify   Notifier
	active   map[string]*Binding // 生效中
	pending  map[string]*Binding // 回执失败挂起
	banners  map[string]string   // bindingID -> bannerID，保证一条挂起只挂一条
	stats    Stats
}

// NewRegistry 建注册表。detector 为 nil 时用当前平台空名建一个；
// ack 为 nil 时默认成功（仅限测试，生产必须注入真实回执）；
// notify 为 nil 时用静默记录器，但生产装配必须换成真实 UI 出口。
func NewRegistry(detector *Detector, ack AckFunc, notify Notifier) *Registry {
	if detector == nil {
		detector = NewDetector("")
	}
	if ack == nil {
		ack = func(Chord) error { return nil }
	}
	if notify == nil {
		notify = NewMemNotifier()
	}
	return &Registry{
		detector: detector,
		ack:      ack,
		notify:   notify,
		active:   map[string]*Binding{},
		pending:  map[string]*Binding{},
		banners:  map[string]string{},
	}
}

// Register 注册一条全局快捷键，完整走“检测—回执—提示”闭环：
//  1. 键位串非法直接报错；
//  2. 命中系统保留位或应用内已占用：不调用系统注册，弹一次阻断弹窗，返回 ErrConflict；
//  3. 检测通过但系统回执失败：不允许当成功，状态置 pending 并升提示条，返回原始错误；
//  4. 回执成功：置 active。
func (r *Registry) Register(id, window, chordText string) error {
	chord, err := ParseChord(chordText)
	if err != nil {
		return err
	}

	r.mu.Lock()
	r.stats.RegisterTotal++
	if _, dup := r.active[id]; dup {
		r.mu.Unlock()
		return fmt.Errorf("%w: 绑定编号重复 %s", ErrConflict, id)
	}
	if _, dup := r.pending[id]; dup {
		r.mu.Unlock()
		return fmt.Errorf("%w: 绑定编号重复 %s", ErrConflict, id)
	}

	if e := r.detector.CheckReserved(chord); e != nil {
		r.stats.ConflictBlocked++
		r.mu.Unlock()
		r.notify.Modal(Alert{
			Level:   AlertModal,
			Window:  window,
			Binding: id,
			Chord:   chord.String(),
			Owner:   e.Owner,
			Message: fmt.Sprintf("窗口「%s」的快捷键 %s 已被%s占用，请换绑", window, chord.String(), e.Owner),
		})
		return fmt.Errorf("%w: %s 命中保留位 %s（%s）", ErrConflict, chord.String(), e.Owner, e.Tier)
	}
	if holder := r.findHolder(chord); holder != "" {
		r.stats.ConflictBlocked++
		r.mu.Unlock()
		r.notify.Modal(Alert{
			Level:   AlertModal,
			Window:  window,
			Binding: id,
			Chord:   chord.String(),
			Owner:   "应用内绑定 " + holder,
			Message: fmt.Sprintf("窗口「%s」的快捷键 %s 与本应用 %s 冲突，请换绑", window, chord.String(), holder),
		})
		return fmt.Errorf("%w: %s 与应用内绑定 %s 冲突", ErrConflict, chord.String(), holder)
	}
	r.mu.Unlock()

	// 系统注册必须看回执；失败走降级，绝不静默吞掉。
	if ackErr := r.ack(chord); ackErr != nil {
		r.mu.Lock()
		r.stats.AckFailed++
		r.pending[id] = &Binding{ID: id, Window: window, Chord: chord, Status: StatusPending}
		bid := r.notify.Banner(Alert{
			Level:   AlertBanner,
			Window:  window,
			Binding: id,
			Chord:   chord.String(),
			Message: fmt.Sprintf("窗口「%s」的快捷键 %s 注册失败（%v），已挂起并将自动重试", window, chord.String(), ackErr),
		})
		r.banners[id] = bid
		r.mu.Unlock()
		return ackErr
	}

	r.mu.Lock()
	r.active[id] = &Binding{ID: id, Window: window, Chord: chord, Status: StatusActive}
	r.mu.Unlock()
	return nil
}

// Rebind 给已存在的绑定换新键位，只用于处理冲突。
// 新键位仍冲突：拦截并弹窗，计入 RebindBlocked，原绑定保持不动；
// 回执失败：绑定转挂起并升提示条，计入 AckFailed；
// 回执成功：计入 RebindOK，返回 nil。
func (r *Registry) Rebind(id, newChordText string) error {
	chord, err := ParseChord(newChordText)
	if err != nil {
		return err
	}

	r.mu.Lock()
	old, isActive := r.active[id]
	pend, isPending := r.pending[id]
	if !isActive && !isPending {
		r.mu.Unlock()
		return fmt.Errorf("%w: %s", ErrNotFound, id)
	}
	window := firstNonEmpty(old, pend)

	// 冲突候选在发起换绑前拦截，只计 Blocked，不进换绑尝试分母：
	// 系统注册尚未发生，谈不上“换绑成功/失败”。
	if e := r.detector.CheckReserved(chord); e != nil {
		r.stats.ConflictBlocked++
		r.stats.RebindBlocked++
		r.mu.Unlock()
		r.notify.Modal(Alert{
			Level:   AlertModal,
			Window:  window,
			Binding: id,
			Chord:   chord.String(),
			Owner:   e.Owner,
			Message: fmt.Sprintf("窗口「%s」的换绑候选 %s 已被%s占用，请再选一个", window, chord.String(), e.Owner),
		})
		return fmt.Errorf("%w: %s 命中保留位 %s", ErrConflict, chord.String(), e.Owner)
	}
	if holder := r.findHolderExcept(chord, id); holder != "" {
		r.stats.ConflictBlocked++
		r.stats.RebindBlocked++
		r.mu.Unlock()
		r.notify.Modal(Alert{
			Level:   AlertModal,
			Window:  window,
			Binding: id,
			Chord:   chord.String(),
			Owner:   "应用内绑定 " + holder,
			Message: fmt.Sprintf("窗口「%s」的换绑候选 %s 与本应用 %s 冲突，请再选一个", window, chord.String(), holder),
		})
		return fmt.Errorf("%w: %s 与应用内绑定 %s 冲突", ErrConflict, chord.String(), holder)
	}
	// 候选通过全部检测，这才算一次真实换绑尝试。
	r.stats.RebindTotal++
	r.mu.Unlock()

	if ackErr := r.ack(chord); ackErr != nil {
		r.mu.Lock()
		r.stats.AckFailed++
		delete(r.active, id)
		r.pending[id] = &Binding{ID: id, Window: window, Chord: chord, Status: StatusPending}
		if _, exists := r.banners[id]; !exists {
			r.banners[id] = r.notify.Banner(Alert{
				Level:   AlertBanner,
				Window:  window,
				Binding: id,
				Chord:   chord.String(),
				Message: fmt.Sprintf("窗口「%s」的快捷键 %s 换绑回执失败（%v），已挂起重试", window, chord.String(), ackErr),
			})
		}
		r.mu.Unlock()
		return ackErr
	}

	r.mu.Lock()
	if isActive {
		r.active[id] = &Binding{ID: id, Window: window, Chord: chord, Status: StatusActive}
	} else {
		delete(r.pending, id)
		r.active[id] = &Binding{ID: id, Window: window, Chord: chord, Status: StatusActive}
	}
	if bid, ok := r.banners[id]; ok {
		r.notify.DismissBanner(bid)
		delete(r.banners, id)
	}
	r.stats.RebindOK++
	r.mu.Unlock()
	return nil
}

// Recheck 重挂起绑定的系统注册。id 为空时重试全部挂起项。
// 成功：转 active 并收起提示条；仍失败：保留挂起，提示条不动。
func (r *Registry) Recheck(id string) (recovered int) {
	r.mu.Lock()
	var ids []string
	if id != "" {
		if _, ok := r.pending[id]; ok {
			ids = []string{id}
		}
	} else {
		for k := range r.pending {
			ids = append(ids, k)
		}
	}
	r.mu.Unlock()

	for _, bid := range ids {
		r.mu.Lock()
		b, ok := r.pending[bid]
		r.mu.Unlock()
		if !ok {
			continue
		}
		r.mu.Lock()
		r.stats.RecheckTotal++
		r.mu.Unlock()
		if err := r.ack(b.Chord); err != nil {
			continue
		}
		r.mu.Lock()
		b.Status = StatusActive
		r.active[bid] = b
		delete(r.pending, bid)
		if bannerID, ok := r.banners[bid]; ok {
			r.notify.DismissBanner(bannerID)
			delete(r.banners, bid)
		}
		r.stats.RecheckOK++
		recovered++
		r.mu.Unlock()
	}
	return recovered
}

// Unregister 移除一条绑定（生效或挂起均可），挂起项同时收起提示条。
func (r *Registry) Unregister(id string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.active[id]; ok {
		delete(r.active, id)
		return true
	}
	if _, ok := r.pending[id]; ok {
		delete(r.pending, id)
		if bid, ok := r.banners[id]; ok {
			r.notify.DismissBanner(bid)
			delete(r.banners, id)
		}
		return true
	}
	return false
}

// Snapshot 返回全部绑定的副本，状态字段区分 active / pending。
func (r *Registry) Snapshot() []Binding {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]Binding, 0, len(r.active)+len(r.pending))
	for _, b := range r.active {
		out = append(out, *b)
	}
	for _, b := range r.pending {
		out = append(out, *b)
	}
	return out
}

// Stats 返回统计快照。
func (r *Registry) StatsSnapshot() Stats {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.stats
}

// findHolder 调用方持锁。查应用内占用同一键位的绑定编号。
func (r *Registry) findHolder(c Chord) string {
	return r.findHolderExcept(c, "")
}

// findHolderExcept 排除自身（换绑时自己占着旧键位是合法的）。
func (r *Registry) findHolderExcept(c Chord, except string) string {
	for id, b := range r.active {
		if id != except && b.Chord.canonical() == c.canonical() {
			return id
		}
	}
	for id, b := range r.pending {
		if id != except && b.Chord.canonical() == c.canonical() {
			return id
		}
	}
	return ""
}

func firstNonEmpty(active, pending *Binding) string {
	if active != nil {
		return active.Window
	}
	if pending != nil {
		return pending.Window
	}
	return ""
}
