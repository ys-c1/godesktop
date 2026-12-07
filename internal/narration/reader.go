package narration

import (
	"sync"
	"time"

	"godesktop/internal/layout"
)

// UtterKind 区分遍历朗读与布局通知。
type UtterKind string

const (
	UtterTraversal UtterKind = "traversal" // 逐个控件的顺序朗读（带行列）
	UtterNotice    UtterKind = "notice"    // 布局变化通知（携带新行列）
)

// Utterance 是一次“开口”的完整记录；Start/End 为虚拟逻辑时间（毫秒轴）。
type Utterance struct {
	Seq         int
	Kind        UtterKind
	ItemID      string
	Text        string
	Row         int
	Col         int
	Positioned  bool // 文案是否携带行列信息
	Start       time.Duration
	End         time.Duration
	Interrupted bool
}

// Speaker 是朗读出口接缝：生产环境接平台 TTS/朗读队列，测试与核对用 Recorder。
type Speaker interface {
	Say(u Utterance)
}

// Recorder 记录所有开始朗读的语句，供测试与实验统计。
type Recorder struct {
	mu    sync.Mutex
	Heard []Utterance
}

// Say 实现 Speaker。
func (r *Recorder) Say(u Utterance) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.Heard = append(r.Heard, u)
}

// Snapshot 返回已朗读语句的副本。
func (r *Recorder) Snapshot() []Utterance {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]Utterance(nil), r.Heard...)
}

// Interrupt 记录一次被打断的在途语句（它的旧位置文案不应计入“读错完成”）。
type Interrupt struct {
	At     time.Duration
	Seq    int
	ItemID string
	Text   string
	Row    int
	Col    int
}

// Event 是状态机轨迹中的一个事件。
type Event struct {
	At     time.Duration
	Type   string
	Seq    int
	Text   string
	Detail string
}

// Trace 是一次过渡协调的可核对轨迹。
type Trace struct {
	TriggerAt   time.Duration
	PauseAt     time.Duration
	CommitAt    time.Duration
	ReleaseAt   time.Duration
	NoticeStart time.Duration
	ResumeStart time.Duration
	PauseReason Scenario
	Decisions   []Decision
	Events      []Event
	Interrupts  []Interrupt
	Discarded   int
	Released    bool
}

type pauseState struct {
	reason    Scenario
	triggerID string
	at        time.Duration
	commitAt  time.Duration
	readyAt   time.Duration
	change    *layout.Change
	released  bool
}

// Reader 是朗读协调状态机。同一实例对应一个朗读会话；
// 所有公开方法并发安全（UI 事件线程与 IPC 回调可能同时进入）。
type Reader struct {
	mu  sync.Mutex
	cfg Config
	spk Speaker

	seq int

	layout *layout.Layout // 当前生成遍历文案所用布局（恢复时切换为 After）
	order  []string       // 当前行优先顺序

	current *Utterance  // 在途语句（已开始未结束）
	pending []Utterance // 待开始的完整文案（通知排在遍历之前）
	trail   []string    // 待遍历控件 ID

	lastHeard  string // 最近完整读完的遍历项
	activeID   string // 暂停触发时正在朗读的项
	anchorHint string

	pause *pauseState
	tr    Trace
}

// NewReader 建协调器并校验配置与出口。
func NewReader(cfg Config, spk Speaker) (*Reader, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	if spk == nil {
		return nil, ErrNoSpeaker
	}
	return &Reader{cfg: cfg, spk: spk}, nil
}

// Config 返回当前配置。
func (r *Reader) Config() Config {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.cfg
}

// Trace 返回轨迹副本。
func (r *Reader) Trace() Trace {
	r.mu.Lock()
	defer r.mu.Unlock()
	t := r.tr
	t.Decisions = append([]Decision(nil), r.tr.Decisions...)
	t.Events = append([]Event(nil), r.tr.Events...)
	t.Interrupts = append([]Interrupt(nil), r.tr.Interrupts...)
	return t
}

// Finished 报告整个协调（含通知与恢复后的遍历）是否跑完。
func (r *Reader) Finished() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.pause != nil && !r.pause.released {
		return false // 已暂停但布局尚未提交/稳定
	}
	return r.current == nil && len(r.pending) == 0 && len(r.trail) == 0
}

func (r *Reader) newSeqLocked() int {
	r.seq++
	return r.seq
}

func (r *Reader) logLocked(at time.Duration, typ string, seq int, text, detail string) {
	r.tr.Events = append(r.tr.Events, Event{At: at, Type: typ, Seq: seq, Text: text, Detail: detail})
}

// makeTraversal 按 r.layout 当前行列生成一条遍历语句（位置来自当前布局）。
func (r *Reader) makeTraversalLocked(id string) Utterance {
	u := Utterance{Seq: r.newSeqLocked(), Kind: UtterTraversal, ItemID: id}
	if it, ok := r.layout.ByID(id); ok {
		u.Text = SpeakText(it.Label, id, it.Pos)
		u.Row, u.Col = it.Pos.Row, it.Pos.Col
		u.Positioned = it.Pos.Valid()
	} else {
		u.Text = id
	}
	return u
}

// Prime 用变化前布局初始化朗读队列，并把阅读器置于“已经在读、
// 且第 heardBefore 条已读完、第 heardBefore+1 条正在读”的中途状态。
// inflightElapsed 是在途语句已经播放的时长，用于构造 t=0 时刻。
func (r *Reader) Prime(l *layout.Layout, heardBefore int, inflightElapsed time.Duration) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.layout = l
	r.order = l.Order()
	if heardBefore < 0 {
		heardBefore = 0
	}
	if heardBefore > len(r.order) {
		heardBefore = len(r.order)
	}
	if heardBefore > 0 {
		r.lastHeard = r.order[heardBefore-1]
	}
	r.logLocked(0, "prime", 0, "", "heardBefore="+itoa(heardBefore))

	if heardBefore < len(r.order) {
		id := r.order[heardBefore]
		u := r.makeTraversalLocked(id)
		full := r.cfg.SpeechDuration(u.Text)
		if inflightElapsed >= full {
			inflightElapsed = full - time.Millisecond
		}
		if inflightElapsed < 0 {
			inflightElapsed = 0
		}
		u.Start = -inflightElapsed
		u.End = u.Start + full
		cur := u
		r.current = &cur
		r.activeID = id
		r.spk.Say(u)
		r.logLocked(0, "start", u.Seq, u.Text, "prime-inflight")
		r.trail = append([]string(nil), r.order[heardBefore+1:]...)
	} else {
		r.trail = nil
	}
}

// Trigger 在动画/布局变化开始时调用，返回暂停判定。
// ch 是本次计划的布局差异（强制场景可不传，阈值兜底场景使用）。
func (r *Reader) Trigger(kind Scenario, animMS int, triggerID string, ch *layout.Change, now time.Duration) Decision {
	r.mu.Lock()
	defer r.mu.Unlock()
	d := r.cfg.Decide(kind, animMS, ch)
	r.tr.Decisions = append(r.tr.Decisions, d)
	r.tr.TriggerAt = now
	r.logLocked(now, "trigger", 0, string(kind), "pause="+itoaBool(d.Pause))
	if !d.Pause {
		return d
	}

	r.tr.PauseAt = now
	r.tr.PauseReason = kind
	r.pause = &pauseState{reason: kind, triggerID: triggerID, at: now}

	// 关键：旧队列断点整体作废，恢复时按提交后的布局重建，绝不沿用旧下标。
	r.tr.Discarded = len(r.pending) + len(r.trail)
	r.pending = nil
	r.trail = nil

	if r.current != nil && r.current.Kind == UtterTraversal {
		r.activeID = r.current.ItemID
	} else {
		r.activeID = ""
	}
	r.anchorHint = r.activeID
	if r.anchorHint == "" {
		r.anchorHint = r.lastHeard
	}

	if r.cfg.InterruptCurrent && r.current != nil {
		u := *r.current
		u.Interrupted = true
		r.tr.Interrupts = append(r.tr.Interrupts, Interrupt{
			At: now, Seq: u.Seq, ItemID: u.ItemID, Text: u.Text, Row: u.Row, Col: u.Col,
		})
		r.logLocked(now, "interrupt", u.Seq, u.Text, "cut-current")
		r.current = nil
	}
	r.logLocked(now, "pause", 0, string(kind), "interruptCurrent="+itoaBool(r.cfg.InterruptCurrent))
	return d
}

// Commit 在动画结束、新布局提交时调用（未登记场景按 generic 处理）。
//
// 提交契约：ch.After 是“当前最新的完整布局快照”，ch.Before 是本次过渡
// 开始时的基线布局；多次提交（尾帧）应各自给出相对同一基线的完整 Diff，
// 而不是只给相邻两帧的增量。
func (r *Reader) Commit(ch *layout.Change, now time.Duration) {
	r.CommitKind(ScenarioGeneric, ch, now)
}

// CommitKind 同 Commit，但携带场景标识（尾帧二次提交与首次提交同属一个场景）。
func (r *Reader) CommitKind(kind Scenario, ch *layout.Change, now time.Duration) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.cfg.Mode == ModeLegacy {
		r.logLocked(now, "commit-ignored", 0, "", "legacy")
		return
	}
	if r.cfg.Mode == ModeNotifyOnly {
		// notify-only 的 Trigger 不建暂停周期，提交只补一条通知。
		r.enqueueNoticeLocked(ch)
		r.logLocked(now, "commit-notice", 0, string(kind), "notify-only")
		return
	}
	// 同一暂停周期尚在稳定等待窗口内：合并提交，以最新完整布局为准并重置去抖。
	if r.pause != nil && !r.pause.released {
		r.pause.change = ch
		r.pause.commitAt = now
		r.pause.readyAt = now + time.Duration(r.cfg.SettleMS)*time.Millisecond
		r.tr.CommitAt = now
		r.logLocked(now, "commit-coalesce", 0, "", "settle="+itoa(r.cfg.SettleMS)+"ms")
		return
	}
	// 没有在途周期，或上一周期已经发布（通知/恢复朗读已开始）：
	// 这次提交是一轮新的布局变化，必须重新暂停、通知、按最新布局重排。
	r.startCycleLocked(kind, ch, "", now)
}

// startCycleLocked 开启（或重入开启）一个暂停周期：作废未播队列、
// 按配置打断在途语句、建立新的稳定等待。调用方持锁。
func (r *Reader) startCycleLocked(kind Scenario, ch *layout.Change, triggerID string, now time.Duration) {
	if ch == nil || ch.Severity() == layout.SeverityNone {
		r.logLocked(now, "commit-noop", 0, string(kind), "无行列差异")
		return
	}
	d := Decision{Pause: true, Reason: "commit:" + string(kind)}
	r.tr.Decisions = append(r.tr.Decisions, d)
	r.tr.PauseAt = now
	r.tr.PauseReason = kind
	r.pause = &pauseState{
		reason: kind, triggerID: triggerID, at: now,
		commitAt: now, change: ch,
		readyAt: now + time.Duration(r.cfg.SettleMS)*time.Millisecond,
	}
	r.tr.Discarded += len(r.pending) + len(r.trail)
	r.pending = nil
	r.trail = nil

	// 锚点更新为当前在途的遍历句；若在途的是通知，则退到最近读完的控件。
	r.anchorHint = r.lastHeard
	if r.current != nil && r.current.Kind == UtterTraversal {
		r.activeID = r.current.ItemID
		r.anchorHint = r.activeID
	}
	if r.cfg.InterruptCurrent && r.current != nil {
		u := *r.current
		r.tr.Interrupts = append(r.tr.Interrupts, Interrupt{
			At: now, Seq: u.Seq, ItemID: u.ItemID, Text: u.Text, Row: u.Row, Col: u.Col,
		})
		r.logLocked(now, "interrupt", u.Seq, u.Text, "reentrant-cut")
		r.current = nil
	}
	r.logLocked(now, "pause-reentrant", 0, string(kind), "settle="+itoa(r.cfg.SettleMS)+"ms")
}

// enqueueNoticeLocked 生成一条布局通知并插到待播队列最前。
func (r *Reader) enqueueNoticeLocked(ch *layout.Change) {
	if ch == nil {
		ch = layout.Diff(r.layout, r.layout)
	}
	text := ch.NoticeText(string(r.cfg.Announce), r.cfg.MaxDetailItems)
	nu := Utterance{Seq: r.newSeqLocked(), Kind: UtterNotice, Text: text,
		Positioned: r.cfg.PositionedNotice()}
	r.pending = append(r.pending, nu)
}

// Advance 推进逻辑时钟：结束到期语句、到点释放暂停、泵送队列。
func (r *Reader) Advance(now time.Duration) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.current != nil && now >= r.current.End {
		u := *r.current
		if u.Kind == UtterTraversal && !u.Interrupted {
			r.lastHeard = u.ItemID
		}
		r.logLocked(now, "end", u.Seq, u.Text, "")
		r.current = nil
	}

	if r.pause != nil && !r.pause.released && r.pause.change != nil && now >= r.pause.readyAt {
		r.releaseLocked(now)
	}

	for r.current == nil {
		switch {
		case len(r.pending) > 0:
			u := r.pending[0]
			r.pending = r.pending[1:]
			r.startLocked(u, now)
		case len(r.trail) > 0:
			id := r.trail[0]
			r.trail = r.trail[1:]
			r.startLocked(r.makeTraversalLocked(id), now)
		default:
			return
		}
	}
}

// releaseLocked 在稳定等待结束后：发带新行列的通知，并按 After 重建朗读顺序。
func (r *Reader) releaseLocked(now time.Duration) {
	p := r.pause
	ch := p.change
	if ch != nil && ch.After != nil {
		r.layout = ch.After
		r.order = ch.After.Order()
	}
	r.enqueueNoticeLocked(ch)

	start := anchorIndex(r.cfg.Resume, r.order, p.triggerID, r.anchorHint, r.lastHeard)
	if start < 0 {
		start = 0
	}
	if start > len(r.order) {
		start = len(r.order)
	}
	r.trail = append([]string(nil), r.order[start:]...)
	p.released = true
	r.tr.Released = true
	r.tr.ReleaseAt = now
	r.logLocked(now, "release", 0, "",
		"anchor="+string(r.cfg.Resume)+" start="+itoa(start)+" order="+joinIDs(r.order[start:]))
}

// startLocked 开始一条语句：计算起止时间、交给 Speaker、记录轨迹。
func (r *Reader) startLocked(u Utterance, now time.Duration) {
	u.Start = now
	u.End = now + r.cfg.SpeechDuration(u.Text)
	cur := u
	r.current = &cur
	r.spk.Say(u)
	if u.Kind == UtterNotice && r.tr.NoticeStart == 0 {
		r.tr.NoticeStart = now
	}
	if u.Kind == UtterTraversal && r.pause != nil && r.pause.released && r.tr.ResumeStart == 0 {
		r.tr.ResumeStart = now
	}
	r.logLocked(now, "start", u.Seq, u.Text, string(u.Kind))
}

// anchorIndex 按恢复锚点在“新布局顺序”中定位起点；所有锚点都基于重排后的顺序。
func anchorIndex(anchor ResumeAnchor, order []string, triggerID, hintID, lastHeard string) int {
	idx := func(id string) int {
		for i, x := range order {
			if x == id {
				return i
			}
		}
		return -1
	}
	switch anchor {
	case AnchorRestart:
		return 0
	case AnchorTrigger:
		if i := idx(triggerID); i >= 0 {
			return i
		}
		return 0
	case AnchorLastHeard:
		// 优先暂停瞬间正在读的项（被打断时用户没听完），其次最近完整读完项，
		// 再退到触发控件；都找不到则从头。
		for _, id := range []string{hintID, lastHeard, triggerID} {
			if i := idx(id); i >= 0 {
				return i
			}
		}
		return 0
	default:
		return 0
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		b[i] = '-'
	}
	return string(b[i:])
}

func itoaBool(b bool) string {
	if b {
		return "true"
	}
	return "false"
}

func joinIDs(ids []string) string {
	out := ""
	for i, id := range ids {
		if i > 0 {
			out += ","
		}
		out += id
	}
	return out
}
