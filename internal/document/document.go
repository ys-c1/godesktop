// Package document 做文档层广播刷新：按文档分频道，广播携带文档版本号，
// 窗口只接受更新的版本，旧版本号一律丢弃，避免旧内容覆盖新内容。
//
// 同一文档在多个窗口打开时，刷新不再由各窗口各自监听文件变更——挂起到
// 托盘的窗口收不到文件事件，恢复后仍是旧内容。改由文档层在保存成功后
// 向该文档频道上的全部窗口（含挂起窗口）广播；挂起窗口把广播排队，恢复
// 可见时按序追平。
package document

import (
	"fmt"
	"sort"
	"sync"

	"godesktop/internal/model"
)

// State 是窗口的两种状态：可见窗口与挂起到托盘的窗口。
type State int

const (
	// Visible 是窗口可见、事件即时生效的状态。
	Visible State = iota
	// Suspended 是窗口挂起到托盘、事件先排队不生效的状态。
	Suspended
)

// String 返回状态名，便于统计与日志。
func (s State) String() string {
	switch s {
	case Visible:
		return "visible"
	case Suspended:
		return "suspended"
	default:
		return "unknown"
	}
}

// Event 是一次文档层广播。按 DocID 分频道，携带单调递增的版本号。
type Event struct {
	DocID   string
	Version int
	Content string
}

// View 是一个窗口在某文档上的视图状态。
type View struct {
	WindowID string
	DocID    string
	State    State
	// Applied 是窗口已生效的版本号，Queued 是挂起期间排队待生效的广播数。
	Applied int
	Queued  int
}

// doc 是一个文档频道：版本号与订阅窗口集合。
type doc struct {
	id      string
	version int
	content string
}

// window 是一个已绑定文档的窗口。
type window struct {
	id      string
	docID   string
	state   State
	applied int
	queue   []Event
}

// Hub 是文档层广播中心，按文档维护频道与订阅窗口，所有方法并发安全。
type Hub struct {
	mu      sync.Mutex
	docs    map[string]*doc
	wins    map[string]*window
	dropped int // 因版本号过旧或频道不符被丢弃的事件数
}

// NewHub 建广播中心。
func NewHub() *Hub {
	return &Hub{docs: map[string]*doc{}, wins: map[string]*window{}}
}

// OpenDoc 在文档层登记一个文档频道，初始版本为 0（尚未保存过）。
// 重复登记返回 ErrBadOption。
func (h *Hub) OpenDoc(docID string) error {
	if docID == "" {
		return fmt.Errorf("%w: 文档标识为空", model.ErrBadOption)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if _, ok := h.docs[docID]; ok {
		return fmt.Errorf("%w: 文档重复 %s", model.ErrBadOption, docID)
	}
	h.docs[docID] = &doc{id: docID}
	return nil
}

// Bind 把窗口绑定到文档频道，初始为可见状态、视图版本对齐文档当前版本。
// 文档不存在返回 ErrNotFound；窗口重复绑定返回 ErrBadOption。
func (h *Hub) Bind(windowID, docID string) error {
	if windowID == "" || docID == "" {
		return fmt.Errorf("%w: 窗口或文档标识为空", model.ErrBadOption)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	d, ok := h.docs[docID]
	if !ok {
		return fmt.Errorf("%w: 文档 %s", model.ErrNotFound, docID)
	}
	if _, ok := h.wins[windowID]; ok {
		return fmt.Errorf("%w: 窗口重复绑定 %s", model.ErrBadOption, windowID)
	}
	h.wins[windowID] = &window{id: windowID, docID: docID, state: Visible, applied: d.version}
	return nil
}

// SetState 切换窗口可见/挂起。挂起窗口恢复可见时，把排队的广播按序追平，
// 追平仍走版本号闸口，过期的排队事件直接丢弃。
func (h *Hub) SetState(windowID string, state State) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	w, ok := h.wins[windowID]
	if !ok {
		return fmt.Errorf("%w: 窗口 %s", model.ErrNotFound, windowID)
	}
	w.state = state
	if state == Visible {
		h.flushLocked(w)
	}
	return nil
}

// Save 是文档保存成功后的入口：版本号自增并向该文档频道的全部窗口广播，
// 包括挂起到托盘的窗口——挂起窗口只排队不生效，恢复时再追平。
// 返回本次广播事件。文档不存在返回 ErrNotFound。
func (h *Hub) Save(docID, content string) (Event, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	d, ok := h.docs[docID]
	if !ok {
		return Event{}, fmt.Errorf("%w: 文档 %s", model.ErrNotFound, docID)
	}
	d.version++
	d.content = content
	ev := Event{DocID: docID, Version: d.version, Content: content}
	for _, w := range h.wins {
		if w.docID == docID {
			h.deliverLocked(w, ev)
		}
	}
	return ev, nil
}

// Replay 向单个窗口重放一条外部迟到事件（模拟文件监听的乱序回包）。
// 频道不符或版本号不新于窗口已生效版本都丢弃。返回 false 表示被丢弃。
func (h *Hub) Replay(windowID string, ev Event) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	w, ok := h.wins[windowID]
	if !ok {
		return false
	}
	return h.deliverLocked(w, ev)
}

// deliverLocked 是唯一的事件投递闸口：先对频道，再对版本号，最后按状态
// 决定即时生效还是排队。窗口永远不会被比当前更旧的内容覆盖。
func (h *Hub) deliverLocked(w *window, ev Event) bool {
	if ev.DocID != w.docID {
		h.dropped++
		return false
	}
	if ev.Version <= w.applied {
		h.dropped++
		return false
	}
	if w.state == Suspended {
		w.queue = append(w.queue, ev)
		return true
	}
	w.applied = ev.Version
	return true
}

// flushLocked 在窗口恢复可见时按序消费排队广播，版本闸口同样生效。
func (h *Hub) flushLocked(w *window) {
	for _, ev := range w.queue {
		if ev.DocID != w.docID || ev.Version <= w.applied {
			h.dropped++
			continue
		}
		w.applied = ev.Version
	}
	w.queue = nil
}

// Recipients 返回必须接收某文档广播的窗口集合：该文档频道上的全部窗口，
// 可见与挂起都算。挂起窗口若被排除，恢复后必然残留旧内容。
// 结果按窗口编号排序，保证确定性。
func (h *Hub) Recipients(docID string) []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	var out []string
	for _, w := range h.wins {
		if w.docID == docID {
			out = append(out, w.id)
		}
	}
	sort.Strings(out)
	return out
}

// Outside 返回集合外窗口：已绑定但订阅的是其他文档频道。
// 一个文档的变更不应惊动这些窗口。
func (h *Hub) Outside(docID string) []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	var out []string
	for _, w := range h.wins {
		if w.docID != docID {
			out = append(out, w.id)
		}
	}
	sort.Strings(out)
	return out
}

// Window 返回窗口视图快照，不存在返回 ErrNotFound。
func (h *Hub) Window(windowID string) (View, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	w, ok := h.wins[windowID]
	if !ok {
		return View{}, fmt.Errorf("%w: 窗口 %s", model.ErrNotFound, windowID)
	}
	return View{WindowID: w.id, DocID: w.docID, State: w.state, Applied: w.applied, Queued: len(w.queue)}, nil
}

// DocVersion 返回文档当前版本号，文档不存在返回 ErrNotFound。
func (h *Hub) DocVersion(docID string) (int, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	d, ok := h.docs[docID]
	if !ok {
		return 0, fmt.Errorf("%w: 文档 %s", model.ErrNotFound, docID)
	}
	return d.version, nil
}

// Dropped 返回被版本闸口或频道隔离丢弃的事件总数。
func (h *Hub) Dropped() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.dropped
}

// Stats 按可见/挂起两组统计旧内容残留：窗口已生效版本低于文档当前版本
// 即记为残留。Total 为 0 时残留占比按 0 处理。
type Stats struct {
	VisibleTotal   int
	VisibleStale   int
	SuspendedTotal int
	SuspendedStale int
}

// Stale 是残留窗口总数。
func (s Stats) Stale() int { return s.VisibleStale + s.SuspendedStale }

// Total 是窗口总数。
func (s Stats) Total() int { return s.VisibleTotal + s.SuspendedTotal }

// Percent 是旧内容残留占比（百分比）。
func (s Stats) Percent() float64 {
	if s.Total() == 0 {
		return 0
	}
	return float64(s.Stale()) * 100 / float64(s.Total())
}

// Stats 统计某文档频道上的残留情况；docID 为空时统计全部窗口。
func (h *Hub) Stats(docID string) Stats {
	h.mu.Lock()
	defer h.mu.Unlock()
	var s Stats
	for _, w := range h.wins {
		if docID != "" && w.docID != docID {
			continue
		}
		d := h.docs[w.docID]
		stale := d != nil && w.applied < d.version
		switch w.state {
		case Visible:
			s.VisibleTotal++
			if stale {
				s.VisibleStale++
			}
		case Suspended:
			s.SuspendedTotal++
			if stale {
				s.SuspendedStale++
			}
		}
	}
	return s
}
