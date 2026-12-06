// Package shell 记录窗口在系统外壳（任务栏、托盘）上的状态位。
//
// 两条路径必须分开：
//
//   - 最小化到托盘：只把 Visible 置 false。窗口对象、Z 序、任务栏与托盘的
//     登记位都保留，恢复时才能原样回来。这条路径不负责清残留。
//   - 关闭：CloseFields 里的位全部清零，再摘出窗口栈。只摘栈不清位，
//     部分系统版本会把任务栏按钮留在壳里，直到用户点一下才刷新。
//
// 判断关闭后“有没有残留”只看 State.Residue 是否为空；最小化路径上
// Residue 返回的是有意保留的登记位，属正常，不是残留。
package shell

import "sync"

// Field 是一个外壳状态位的名字。
type Field string

const (
	// FVisible 对应 WS_VISIBLE；关闭后必须为 false。
	FVisible Field = "Visible"
	// FMinimized 对应 WS_MINIMIZE；关闭后必须为 false。
	FMinimized Field = "Minimized"
	// FTabRegistered 对应 ITaskbarList::AddTab 的登记位；关闭前要 DeleteTab。
	FTabRegistered Field = "TabRegistered"
	// FAppWindow 对应 WS_EX_APPWINDOW 扩展样式。
	FAppWindow Field = "AppWindow"
	// FToolWindow 对应 WS_EX_TOOLWINDOW 扩展样式。
	FToolWindow Field = "ToolWindow"
	// FOwned 表示仍挂在 owner 窗口链上，关闭前要断开。
	FOwned Field = "Owned"
	// FTrayIcon 表示已 Shell_NotifyIcon(NIM_ADD)，关闭前要 NIM_DELETE。
	FTrayIcon Field = "TrayIcon"
	// FShellHook 表示已 RegisterShellHookWindow，关闭前要反注册。
	FShellHook Field = "ShellHook"
	// FPending 表示还有未投递的 shell 通知，关闭前要排空。
	FPending Field = "Pending"
	// FAUMID 是显式 AppUserModelID；窗口死后不应继续带着它。
	FAUMID Field = "AUMID"
)

// CloseFields 是关闭路径必须清零的完整字段集合。
// 新增任何影响任务栏分组、可见性或托盘图标的位，都要加进这里。
var CloseFields = []Field{
	FVisible,
	FMinimized,
	FTabRegistered,
	FAppWindow,
	FToolWindow,
	FOwned,
	FTrayIcon,
	FShellHook,
	FPending,
	FAUMID,
}

// State 是一个窗口对应的外壳状态位。
type State struct {
	Visible       bool
	Minimized     bool
	TabRegistered bool
	AppWindow     bool
	ToolWindow    bool
	Owned         bool
	TrayIcon      bool
	ShellHook     bool
	Pending       bool
	AUMID         string
}

// Residue 按固定顺序返回仍然置位的字段。
func (s State) Residue() []Field {
	out := make([]Field, 0, len(CloseFields))
	if s.Visible {
		out = append(out, FVisible)
	}
	if s.Minimized {
		out = append(out, FMinimized)
	}
	if s.TabRegistered {
		out = append(out, FTabRegistered)
	}
	if s.AppWindow {
		out = append(out, FAppWindow)
	}
	if s.ToolWindow {
		out = append(out, FToolWindow)
	}
	if s.Owned {
		out = append(out, FOwned)
	}
	if s.TrayIcon {
		out = append(out, FTrayIcon)
	}
	if s.ShellHook {
		out = append(out, FShellHook)
	}
	if s.Pending {
		out = append(out, FPending)
	}
	if s.AUMID != "" {
		out = append(out, FAUMID)
	}
	return out
}

// Clean 报告是否已经没有任何残留。
func (s State) Clean() bool { return len(s.Residue()) == 0 }

// Clear 全量清零并返回清零前的残留字段。
func (s *State) Clear() []Field {
	res := s.Residue()
	*s = State{}
	return res
}

// Registry 按窗口编号管理外壳状态位。
type Registry struct {
	mu     sync.Mutex
	states map[string]*State
}

// NewRegistry 建注册表。
func NewRegistry() *Registry {
	return &Registry{states: map[string]*State{}}
}

// 调用方必须持锁。
func (r *Registry) ensure(id string) *State {
	if s, ok := r.states[id]; ok {
		return s
	}
	s := &State{}
	r.states[id] = s
	return s
}

// Open 登记新窗口：可见，并占用一个任务栏按钮。
func (r *Registry) Open(id string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	s := r.ensure(id)
	s.Visible = true
	s.TabRegistered = true
	s.AppWindow = true
}

// Adopt 按持久化时的可见性重建登记：可见的窗口占任务栏按钮，隐藏的不占。
// 用于重启后恢复窗口栈，避免把最小化到托盘的窗口又画回任务栏。
func (r *Registry) Adopt(id string, visible bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	s := r.ensure(id)
	s.Visible = visible
	s.TabRegistered = visible
	s.AppWindow = visible
}

// Show 把窗口重新置为可见并恢复任务栏登记，用于隐藏后再次打开。
// 恢复出来的隐藏窗口没有任务栏登记，也要靠这里补上。
func (r *Registry) Show(id string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	s := r.ensure(id)
	s.Visible = true
	s.TabRegistered = true
	s.AppWindow = true
}

// Hide 是最小化到托盘路径：只把 Visible 置 false，其它位原样保留。
// 对未登记的窗口是空操作，避免已关闭的窗口因迟到的隐藏事件复活。
func (r *Registry) Hide(id string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if s, ok := r.states[id]; ok {
		s.Visible = false
	}
}

// Close 是关闭路径：返回清零前的残留字段，然后全量清零并删除条目。
func (r *Registry) Close(id string) []Field {
	r.mu.Lock()
	defer r.mu.Unlock()
	s, ok := r.states[id]
	if !ok {
		return nil
	}
	res := s.Clear()
	delete(r.states, id)
	return res
}

// Get 返回状态位快照。
func (r *Registry) Get(id string) (State, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	s, ok := r.states[id]
	if !ok {
		return State{}, false
	}
	return *s, true
}

// Update 修改一个已登记窗口的状态位。
func (r *Registry) Update(id string, fn func(*State)) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	s, ok := r.states[id]
	if !ok {
		return false
	}
	fn(s)
	return true
}

// Residue 返回窗口当前仍未清理的字段。
func (r *Registry) Residue(id string) []Field {
	r.mu.Lock()
	defer r.mu.Unlock()
	if s, ok := r.states[id]; ok {
		return s.Residue()
	}
	return nil
}

// Has 报告窗口是否还有登记条目。
func (r *Registry) Has(id string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	_, ok := r.states[id]
	return ok
}
