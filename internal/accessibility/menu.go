package accessibility

import (
	"fmt"

	"godesktop/internal/model"
)

// Menu 是自绘菜单：系统不画、不广播，焦点事件必须自己发。
// sink 为 nil 时即无广播版，读屏跟丢正是发生在这一版。
type Menu struct {
	id      string
	items   []string
	sink    Sink
	open    bool
	current int
}

// NewMenu 建自绘菜单，items 是各菜单项的可读名称。
func NewMenu(id string, items []string, sink Sink) *Menu {
	return &Menu{id: id, items: append([]string(nil), items...), sink: sink, current: -1}
}

// Open 展开菜单并广播菜单展开事件，再把焦点落到第一项。
// 不广播时读屏只看到旧焦点控件，读完会停在旧位置。
func (m *Menu) Open() {
	m.open = true
	m.current = 0
	emit(m.sink, Event{Kind: EventMenuOpen, Role: RoleMenu, Control: m.id, Name: m.id, Count: len(m.items)})
	m.announceCurrent()
}

// Close 收起菜单并广播菜单收起事件；焦点退回调用方，由调用方另行广播。
// 不广播时读屏仍以为菜单开着，停在旧菜单项上。
func (m *Menu) Close() {
	m.open = false
	m.current = -1
	emit(m.sink, Event{Kind: EventMenuClose, Role: RoleMenu, Control: m.id, Name: m.id})
}

// Move 把焦点移到第 index 项并广播焦点事件；越界或未展开报错。
// 不广播时读屏不会朗读下一条，表现为"焦点跳了但没声音"。
func (m *Menu) Move(index int) error {
	if !m.open {
		return fmt.Errorf("%w: 菜单 %s 未展开", model.ErrBadOption, m.id)
	}
	if index < 0 || index >= len(m.items) {
		return fmt.Errorf("%w: 菜单项序号越界 %d，共 %d 项", model.ErrBadOption, index, len(m.items))
	}
	m.current = index
	m.announceCurrent()
	return nil
}

// Next / Prev 在菜单项间移动并广播。
func (m *Menu) Next() error { return m.Move(m.current + 1) }
func (m *Menu) Prev() error { return m.Move(m.current - 1) }

// Current 返回当前项序号，未展开返回 -1。
func (m *Menu) Current() int { return m.current }

// IsOpen 报告菜单是否展开。
func (m *Menu) IsOpen() bool { return m.open }

func (m *Menu) announceCurrent() {
	if m.current < 0 || m.current >= len(m.items) {
		return
	}
	emit(m.sink, Event{
		Kind:    EventFocus,
		Role:    RoleMenuItem,
		Control: fmt.Sprintf("%s/item-%d", m.id, m.current),
		Name:    m.items[m.current],
		Index:   m.current,
		Count:   len(m.items),
	})
}
