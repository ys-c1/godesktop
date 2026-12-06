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
