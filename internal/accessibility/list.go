package accessibility

import (
	"fmt"

	"godesktop/internal/model"
)

// List 是自绘列表。系统只能看到一个无内容的容器，逐行焦点必须自己广播；
// 每条事件都带 Index 与 Count，否则读屏只读第一行，用户会以为列表只有一行。
type List struct {
	id      string
	rows    []string
	sink    Sink
	current int
	inside  bool
}

// NewList 建自绘列表，rows 是各行可读名称。
func NewList(id string, rows []string, sink Sink) *List {
	return &List{id: id, rows: append([]string(nil), rows...), sink: sink, current: -1}
}

// Enter 焦点进入列表：先广播容器（带总行数），再广播当前第一行。
// 只广播第一行而不带 Count，读屏用户就无法知道列表还有后续行。
func (l *List) Enter() {
	l.inside = true
	l.current = 0
	emit(l.sink, Event{Kind: EventFocus, Role: RoleList, Control: l.id, Name: l.id, Count: len(l.rows)})
	l.announceRow()
}

// Leave 焦点离开列表。
func (l *List) Leave() {
	l.inside = false
	l.current = -1
}

// MoveRow 焦点移到第 index 行并广播，事件携带序号与总行数。
func (l *List) MoveRow(index int) error {
	if !l.inside {
		return fmt.Errorf("%w: 焦点不在列表 %s 内", model.ErrBadOption, l.id)
	}
	if index < 0 || index >= len(l.rows) {
		return fmt.Errorf("%w: 列表行序号越界 %d，共 %d 行", model.ErrBadOption, index, len(l.rows))
	}
	l.current = index
	l.announceRow()
	return nil
}

// NextRow / PrevRow 在行间移动并广播。
func (l *List) NextRow() error { return l.MoveRow(l.current + 1) }
func (l *List) PrevRow() error { return l.MoveRow(l.current - 1) }

// Current 返回当前行序号，未进入返回 -1。
func (l *List) Current() int { return l.current }

func (l *List) announceRow() {
	if l.current < 0 || l.current >= len(l.rows) {
		return
	}
	emit(l.sink, Event{
		Kind:    EventFocus,
		Role:    RoleListItem,
		Control: fmt.Sprintf("%s/row-%d", l.id, l.current),
		Name:    l.rows[l.current],
		Index:   l.current,
		Count:   len(l.rows),
	})
}
