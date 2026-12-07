package accessibility

import "sync"

// EventKind 是无障碍事件类型。
type EventKind string

const (
	// EventFocus 表示焦点落到了某个控件上，读屏据此朗读新目标。
	EventFocus EventKind = "focus"
	// EventMenuOpen 表示自绘菜单展开。
	EventMenuOpen EventKind = "menu-open"
	// EventMenuClose 表示自绘菜单收起。
	EventMenuClose EventKind = "menu-close"
)

// Role 是控件在辅助技术中的角色。
type Role string

const (
	RoleWindow   Role = "window"
	RoleMenu     Role = "menu"
	RoleMenuItem Role = "menuitem"
	RoleList     Role = "list"
	RoleListItem Role = "listitem"
	RoleTrayItem Role = "trayitem"
	RoleButton   Role = "button"
	RoleNative   Role = "native"
)

// Event 是广播给辅助技术的一条无障碍事件。
type Event struct {
	Kind     EventKind
	Role     Role
	Control  string // 控件唯一标识，读屏据此判断当前朗读目标
	Name     string // 可读名称
	Level    int    // 层级深度，托盘子菜单从 1 起
	Path     string // 完整层级路径，如 "设备 / 打印机"
	Index    int    // 列表或菜单中的序号，从 0 起
	Count    int    // 条目总数
	Checked  bool
	WindowID string
}

// Sink 接收无障碍事件；传 nil 表示不广播，即自绘控件的静默版。
type Sink interface {
	Emit(Event)
}

// emit 在 sink 为空时静默丢弃事件，这是有广播与无广播两版的唯一开关。
func emit(s Sink, e Event) {
	if s != nil {
		s.Emit(e)
	}
}

// Recorder 记录全部广播事件，供测试与跟丢核对使用。
type Recorder struct {
	mu     sync.Mutex
	events []Event
}

// Emit 实现 Sink。
func (r *Recorder) Emit(e Event) {
	r.mu.Lock()
	r.events = append(r.events, e)
	r.mu.Unlock()
}

// Len 返回已记录的事件数。
func (r *Recorder) Len() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.events)
}

// Events 返回事件快照。
func (r *Recorder) Events() []Event {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]Event(nil), r.events...)
}

// Last 返回最后一条事件。
func (r *Recorder) Last() (Event, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.events) == 0 {
		return Event{}, false
	}
	return r.events[len(r.events)-1], true
}

// Reset 清空记录。
func (r *Recorder) Reset() {
	r.mu.Lock()
	r.events = nil
	r.mu.Unlock()
}

// MultiSink 把事件扇出给多个接收方，如读屏模拟器与事件记录器。
type MultiSink []Sink

// Emit 实现 Sink，nil 接收方会被跳过。
func (m MultiSink) Emit(e Event) {
	for _, s := range m {
		emit(s, e)
	}
}
