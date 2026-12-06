// Package tray 管托盘菜单的可见性与启用规则。
package tray

import "godesktop/internal/model"

// Menu 是一组菜单项。
type Menu struct {
	items []model.TrayItem
	rule  func(model.TrayItem) bool
}

// New 建菜单。
func New(items []model.TrayItem) *Menu {
	cp := append([]model.TrayItem(nil), items...)
	return &Menu{items: cp}
}

// Rule 挂一条启用规则，返回 false 的项会被禁用。
func (m *Menu) Rule(fn func(model.TrayItem) bool) *Menu {
	m.rule = fn
	return m
}

// Render 返回应用规则后的菜单项。
func (m *Menu) Render() []model.TrayItem {
	out := make([]model.TrayItem, 0, len(m.items))
	for _, it := range m.items {
		if m.rule != nil && !m.rule(it) {
			it.Enabled = false
		}
		out = append(out, it)
	}
	return out
}

// Relabel 是托盘菜单的语言刷新点：对所有带 Key 的项用 tr 重新取文案，
// 返回重取条数；没有 Key 的项保持构造时的字面 Label 不变。
func (m *Menu) Relabel(tr func(key string) string) int {
	n := 0
	for i := range m.items {
		if m.items[i].Key != "" {
			m.items[i].Label = tr(m.items[i].Key)
			n++
		}
	}
	return n
}

// Items 返回菜单项的副本（含当前缓存文案与勾选状态），供普查与测试。
func (m *Menu) Items() []model.TrayItem {
	return append([]model.TrayItem(nil), m.items...)
}

// SetChecked 勾选或取消，返回是否找到该项。
func (m *Menu) SetChecked(id string, checked bool) bool {
	for i := range m.items {
		if m.items[i].ID == id {
			m.items[i].Checked = checked
			return true
		}
	}
	return false
}

// Enabled 返回可点击项的数量。
func (m *Menu) Enabled() int {
	n := 0
	for _, it := range m.Render() {
		if it.Enabled {
			n++
		}
	}
	return n
}
