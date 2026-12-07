// Package focus 管理弹窗的焦点转移：打开时捕获、存续时约束、关闭时归还。
//
// 三类转移时机：
//   - TimingEnter：弹窗显示时，保存来处，把焦点移入弹窗并让读屏播报弹窗名。
//   - TimingSustain：弹窗存续时，Tab 在弹窗内循环，越界焦点请求被拒绝，
//     按键只路由给弹窗，窗口重新激活时也会把焦点拉回弹窗。
//   - TimingLeave：弹窗关闭时，焦点归还给触发它的控件；来处失效时逐级回退，
//     绝不落在窗口标题栏等窗口装饰上。
package focus

import (
	"errors"
	"fmt"
	"strings"

	"godesktop/internal/model"
)

// ErrFocusBlocked 表示焦点请求被打开中的弹窗拦下。
var ErrFocusBlocked = errors.New("焦点被弹窗捕获")

// ErrNotFocusable 表示控件不可聚焦。
var ErrNotFocusable = errors.New("控件不可聚焦")

// Role 是控件的无障碍角色。
type Role string

const (
	RoleButton   Role = "button"
	RoleTextbox  Role = "textbox"
	RoleDialog   Role = "dialog"
	RoleContent  Role = "content"
	RoleTitleBar Role = "titlebar" // 窗口装饰，不可聚焦，也不可作归还目标
)

// Target 是一个可聚焦控件。
type Target struct {
	ID     string
	Role   Role
	Name   string // 可读名称；为空时读屏无法播报，不能聚焦
	Window string
}

// Focusable 判断控件能否接收焦点。标题栏与无名控件都不行。
func (t Target) Focusable() bool {
	return t.ID != "" && t.Role != RoleTitleBar && strings.TrimSpace(t.Name) != ""
}

// Policy 分别控制三类时机的行为，便于把“转移”与“不转移”两版摆开对照。
type Policy struct {
	CaptureOnOpen  bool // 进入时机：显示时把焦点移入弹窗
	TrapWhileOpen  bool // 存续时机：拦住越界焦点、把按键留在弹窗内
	RestoreOnClose bool // 离开时机：关闭时归还触发控件
}

// TransferPolicy 是正确版：三个时机全部生效。
var TransferPolicy = Policy{CaptureOnOpen: true, TrapWhileOpen: true, RestoreOnClose: true}

// LegacyPolicy 是对照版：弹窗存在但不转移焦点，用来复现误输入。
var LegacyPolicy = Policy{}

// Timing 标注一次焦点转移发生的时机。
type Timing string

const (
	TimingEnter   Timing = "enter"   // 弹窗显示
	TimingSustain Timing = "sustain" // 弹窗存续
	TimingLeave   Timing = "leave"   // 弹窗关闭
)

// Event 是一次与弹窗有关的焦点转移；Text 是读屏应当播报的内容。
type Event struct {
	Timing Timing
	Target string
	Text   string
}

// Modal 描述一个弹窗。
type Modal struct {
	ID       string
	Name     string
	Window   string
	Initial  string   // 初始焦点；留空取 Controls 第一个
	Controls []string // 弹窗内可聚焦控件，按 Tab 顺序
	Trigger  string   // 触发弹窗的控件；留空取当前焦点。归还时优先用它
	Fallback string   // 触发控件已消失时的回退目标，通常是窗口内容根
}

type modalFrame struct {
	modal   Modal
	trigger string
}

// Manager 管一个窗口组内的焦点。
type Manager struct {
	policy  Policy
	targets map[string]Target
	order   []string // 控件登记顺序，用于确定性的回退查找
	history []string // 焦点来处，最近的在末尾
	modals  []modalFrame
	focused string
	events  []Event
}

// New 建焦点管理器。
func New(p Policy) *Manager {
	return &Manager{
		policy:  p,
		targets: map[string]Target{},
	}
}

// Policy 返回当前策略。
func (m *Manager) Policy() Policy { return m.policy }

// Register 登记一个控件。编号重复会报错。
func (m *Manager) Register(t Target) error {
	if strings.TrimSpace(t.ID) == "" {
		return fmt.Errorf("%w: 控件编号为空", model.ErrBadOption)
	}
	if _, ok := m.targets[t.ID]; ok {
		return fmt.Errorf("%w: 控件重复 %s", model.ErrBadOption, t.ID)
	}
	m.targets[t.ID] = t
	m.order = append(m.order, t.ID)
	return nil
}

// Unregister 移除控件，模拟触发按钮被销毁。焦点正落在它上面时一并清空。
func (m *Manager) Unregister(id string) bool {
	if _, ok := m.targets[id]; !ok {
		return false
	}
	delete(m.targets, id)
	for i, v := range m.order {
		if v == id {
			m.order = append(m.order[:i], m.order[i+1:]...)
			break
		}
	}
	if m.focused == id {
		m.focused = ""
	}
	return true
}

// Target 按编号查控件。
func (m *Manager) Target(id string) (Target, bool) {
	t, ok := m.targets[id]
	return t, ok
}

// Focused 返回当前焦点控件；没有焦点时返回零值。
func (m *Manager) Focused() Target {
	t, _ := m.targets[m.focused]
	return t
}

// FocusedID 返回当前焦点控件编号，没有则为空串。
func (m *Manager) FocusedID() string { return m.focused }

// Events 返回焦点转移与读屏播报记录。
func (m *Manager) Events() []Event {
	return append([]Event(nil), m.events...)
}

// Depth 返回当前打开的弹窗层数。
func (m *Manager) Depth() int { return len(m.modals) }

// TopModal 返回最上层弹窗。
func (m *Manager) TopModal() (Modal, bool) {
	if len(m.modals) == 0 {
		return Modal{}, false
	}
	return m.modals[len(m.modals)-1].modal, true
}

// Focus 把焦点移到一个控件。弹窗存续且开启约束时，弹窗外的目标会被拒绝。
// 只有“存续”时机需要读屏补播报；普通焦点移动不该逐次朗读。
func (m *Manager) Focus(id string) error {
	t, ok := m.targets[id]
	if !ok {
		return model.ErrNotFound
	}
	if !t.Focusable() {
		return ErrNotFocusable
	}
	if f := m.top(); f != nil && m.policy.TrapWhileOpen && !f.has(id) {
		return ErrFocusBlocked
	}
	m.setFocus(id, Timing(""))
	return nil
}

// OpenModal 打开弹窗。转移版会记录来处并把焦点移入弹窗；对照版只登记弹窗。
func (m *Manager) OpenModal(mod Modal) error {
	if err := m.validateModal(mod); err != nil {
		return err
	}
	for _, f := range m.modals {
		if f.modal.ID == mod.ID {
			return fmt.Errorf("%w: 弹窗已打开 %s", model.ErrBadOption, mod.ID)
		}
	}
	mod.Controls = append([]string(nil), mod.Controls...)

	trigger := ""
	if mod.Trigger != "" && m.restorable(mod.Trigger, mod) {
		trigger = mod.Trigger
	} else if m.restorable(m.focused, mod) {
		trigger = m.focused
	}

	m.modals = append(m.modals, modalFrame{modal: mod, trigger: trigger})
	if !m.policy.CaptureOnOpen {
		return nil
	}
	// 先播报弹窗本身，再播报初始焦点控件。
	m.events = append(m.events, Event{Timing: TimingEnter, Target: mod.ID, Text: "对话框：" + mod.Name})
	m.setFocus(m.initial(mod), TimingEnter)
	return nil
}

// CloseModal 关闭最上层弹窗。转移版返回归还目标；对照版返回空串且不移动焦点。
func (m *Manager) CloseModal(id string) (string, error) {
	if len(m.modals) == 0 {
		return "", model.ErrNotFound
	}
	top := m.modals[len(m.modals)-1]
	if top.modal.ID != id {
		return "", fmt.Errorf("%w: 只能关闭最上层弹窗 %s", model.ErrBadOption, top.modal.ID)
	}
	m.modals = m.modals[:len(m.modals)-1]
	if !m.policy.RestoreOnClose {
		return "", nil
	}
	restore := m.restoreTarget(top)
	if restore == "" {
		// 宁可清空焦点，也不落到标题栏或已关闭弹窗里的控件上。
		m.focused = ""
		return "", nil
	}
	m.setFocus(restore, TimingLeave)
	return restore, nil
}

// Tab 在弹窗内前后循环焦点。转移版弹窗存续时不会越出弹窗；
// 对照版没有约束，会沿背景控件的登记顺序移动，这正是误输入的入口。
func (m *Manager) Tab(back bool) (string, error) {
	if f := m.top(); f != nil && m.policy.TrapWhileOpen {
		controls := f.modal.Controls
		idx := -1
		for i, c := range controls {
			if c == m.focused {
				idx = i
				break
			}
		}
		step := 1
		next := 0
		if back {
			step = -1
			next = len(controls) - 1
		}
		if idx >= 0 {
			next = (idx + step + len(controls)) % len(controls)
		}
		m.setFocus(controls[next], TimingSustain)
		return controls[next], nil
	}

	ids := m.tabOrder()
	if len(ids) == 0 {
		return "", nil
	}
	idx := -1
	for i, id := range ids {
		if id == m.focused {
			idx = i
			break
		}
	}
	step := 1
	next := 0
	if back {
		step = -1
		next = len(ids) - 1
	}
	if idx >= 0 {
		next = (idx + step + len(ids)) % len(ids)
	}
	m.setFocus(ids[next], Timing(""))
	return ids[next], nil
}

// RouteKey 返回按键应送达的控件。弹窗存续且开启约束时，按键只会落在弹窗内；
// 若焦点已漂到弹窗外，会先把它拉回弹窗。
func (m *Manager) RouteKey(key string) string {
	if f := m.top(); f != nil && m.policy.TrapWhileOpen {
		if !f.has(m.focused) {
			m.pullInto(f, TimingSustain)
		}
		return m.focused
	}
	return m.focused
}

// Refocus 在窗口重新激活时把焦点拉回弹窗，模拟 WM_ACTIVATE 回来的场景。
func (m *Manager) Refocus() {
	if f := m.top(); f != nil && m.policy.TrapWhileOpen {
		if !f.has(m.focused) {
			m.pullInto(f, TimingSustain)
		}
	}
}

func (m *Manager) initial(mod Modal) string {
	if mod.Initial != "" {
		return mod.Initial
	}
	return mod.Controls[0]
}

func (m *Manager) validateModal(mod Modal) error {
	if strings.TrimSpace(mod.ID) == "" || strings.TrimSpace(mod.Name) == "" {
		return fmt.Errorf("%w: 弹窗编号或名称为空", model.ErrBadOption)
	}
	if len(mod.Controls) == 0 {
		return fmt.Errorf("%w: 弹窗没有可聚焦控件 %s", model.ErrBadOption, mod.ID)
	}
	seen := map[string]bool{}
	for _, id := range mod.Controls {
		if seen[id] {
			return fmt.Errorf("%w: 弹窗控件重复 %s", model.ErrBadOption, id)
		}
		seen[id] = true
		t, ok := m.targets[id]
		if !ok {
			return fmt.Errorf("%w: 弹窗控件未登记 %s", model.ErrBadOption, id)
		}
		if !t.Focusable() {
			return fmt.Errorf("%w: 弹窗控件不可聚焦 %s", model.ErrBadOption, id)
		}
	}
	if mod.Initial != "" && !seen[mod.Initial] {
		return fmt.Errorf("%w: 初始焦点不在弹窗控件内 %s", model.ErrBadOption, mod.Initial)
	}
	return nil
}

func (f modalFrame) has(id string) bool {
	for _, v := range f.modal.Controls {
		if v == id {
			return true
		}
	}
	return false
}

func (m *Manager) top() *modalFrame {
	if len(m.modals) == 0 {
		return nil
	}
	return &m.modals[len(m.modals)-1]
}

func (m *Manager) setFocus(id string, timing Timing) {
	if id == "" {
		m.focused = ""
		return
	}
	if id != m.focused {
		m.focused = id
		m.history = append(m.history, id)
	}
	if timing == "" {
		return
	}
	if t, ok := m.targets[id]; ok && strings.TrimSpace(t.Name) != "" {
		m.events = append(m.events, Event{Timing: timing, Target: id, Text: t.Name})
	}
}

// pullInto 把焦点拉回弹窗，优先回到最近使用过的弹窗控件。
func (m *Manager) pullInto(f *modalFrame, timing Timing) {
	for i := len(m.history) - 1; i >= 0; i-- {
		if f.has(m.history[i]) {
			m.setFocus(m.history[i], timing)
			return
		}
	}
	m.setFocus(m.initial(f.modal), timing)
}

// restoreTarget 按“来处 → 显式回退 → 最近背景焦点 → 内容根 → 清空”的顺序找归还目标。
func (m *Manager) restoreTarget(f modalFrame) string {
	if f.trigger != "" && m.restorable(f.trigger, f.modal) {
		return f.trigger
	}
	if f.modal.Fallback != "" && m.restorable(f.modal.Fallback, f.modal) {
		return f.modal.Fallback
	}
	for i := len(m.history) - 1; i >= 0; i-- {
		id := m.history[i]
		if f.has(id) {
			continue // 已关闭弹窗里的控件不能接收焦点
		}
		if m.restorable(id, f.modal) {
			return id
		}
	}
	for _, id := range m.order {
		t := m.targets[id]
		if t.Role != RoleContent {
			continue
		}
		if m.restorable(id, f.modal) {
			return id
		}
	}
	return ""
}

// restorable 判断一个编号能否作为弹窗关闭后的归还目标。
// 标题栏不是可聚焦控件，因此任何路径都不会选中它。
func (m *Manager) restorable(id string, mod Modal) bool {
	if id == "" {
		return false
	}
	t, ok := m.targets[id]
	if !ok || !t.Focusable() || t.Role == RoleTitleBar {
		return false
	}
	if mod.Window != "" && t.Window != mod.Window {
		return false
	}
	return true
}

// tabOrder 返回无弹窗约束时的 Tab 顺序：全部可聚焦控件，且跳过当前弹窗内的控件。
func (m *Manager) tabOrder() []string {
	f := m.top()
	out := make([]string, 0, len(m.order))
	for _, id := range m.order {
		if f != nil && f.has(id) {
			continue
		}
		if m.targets[id].Focusable() {
			out = append(out, id)
		}
	}
	return out
}
