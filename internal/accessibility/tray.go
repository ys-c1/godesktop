package accessibility

import (
	"fmt"
	"strings"

	"godesktop/internal/model"
)

// TrayWalker 在层级托盘菜单中移动并广播焦点。
// 每次广播都带 Level（层级深度，顶层为 1）与 Path（完整路径），
// 缺了它们读屏只会朗读第一层，用户无法感知子菜单。
type TrayWalker struct {
	root  []model.TrayItem
	sink  Sink
	stack []int // 从顶层到当前层各自选中的序号
}

// NewTrayWalker 建托盘遍历器，items 可带 Children 形成多级菜单。
func NewTrayWalker(items []model.TrayItem, sink Sink) *TrayWalker {
	return &TrayWalker{root: items, sink: sink}
}

// Open 把焦点放到托盘菜单的第一项并广播，Level 为 1。
func (w *TrayWalker) Open() {
	w.stack = []int{0}
	w.announce()
}

// Descend 进入当前项的子菜单：深度加一，焦点落到子菜单第一项。
// 叶子项没有子菜单时返回错误。
func (w *TrayWalker) Descend() error {
	node, err := w.currentNode()
	if err != nil {
		return err
	}
	if len(node.Children) == 0 {
		return fmt.Errorf("%w: 托盘项 %s 没有子菜单", model.ErrBadOption, node.ID)
	}
	w.stack = append(w.stack, 0)
	w.announce()
	return nil
}

// Ascend 从子菜单退回上一层。
func (w *TrayWalker) Ascend() error {
	if len(w.stack) <= 1 {
		return fmt.Errorf("%w: 已在托盘顶层，无法再退回", model.ErrBadOption)
	}
	w.stack = w.stack[:len(w.stack)-1]
	w.announce()
	return nil
}

// Move 在当前层内移动焦点，越界报错。
func (w *TrayWalker) Move(index int) error {
	if len(w.stack) == 0 {
		return fmt.Errorf("%w: 托盘菜单未打开", model.ErrBadOption)
	}
	items := w.currentSiblings()
	if index < 0 || index >= len(items) {
		return fmt.Errorf("%w: 托盘项序号越界 %d，当前层共 %d 项", model.ErrBadOption, index, len(items))
	}
	w.stack[len(w.stack)-1] = index
	w.announce()
	return nil
}

// Next / Prev 在当前层内移动并广播。
func (w *TrayWalker) Next() error { return w.Move(w.stack[len(w.stack)-1] + 1) }
func (w *TrayWalker) Prev() error { return w.Move(w.stack[len(w.stack)-1] - 1) }

// Level 返回当前层级深度，菜单未打开返回 0。
func (w *TrayWalker) Level() int { return len(w.stack) }

// Path 返回从顶层到当前项的可读路径。
func (w *TrayWalker) Path() string {
	parts := make([]string, 0, len(w.stack))
	items := w.root
	for _, idx := range w.stack {
		if idx < 0 || idx >= len(items) {
			break
		}
		node := items[idx]
		parts = append(parts, node.Label)
		items = node.Children
	}
	return strings.Join(parts, " / ")
}

func (w *TrayWalker) currentSiblings() []model.TrayItem {
	items := w.root
	for _, idx := range w.stack[:len(w.stack)-1] {
		items = items[idx].Children
	}
	return items
}

func (w *TrayWalker) currentNode() (model.TrayItem, error) {
	if len(w.stack) == 0 {
		return model.TrayItem{}, fmt.Errorf("%w: 托盘菜单未打开", model.ErrBadOption)
	}
	items := w.currentSiblings()
	idx := w.stack[len(w.stack)-1]
	if idx < 0 || idx >= len(items) {
		return model.TrayItem{}, fmt.Errorf("%w: 托盘项序号越界", model.ErrBadOption)
	}
	return items[idx], nil
}

func (w *TrayWalker) announce() {
	node, err := w.currentNode()
	if err != nil {
		return
	}
	control := node.ID
	if p := w.Path(); p != "" {
		control = p
	}
	emit(w.sink, Event{
		Kind:    EventFocus,
		Role:    RoleTrayItem,
		Control: control,
		Name:    node.Label,
		Level:   len(w.stack),
		Path:    w.Path(),
		Index:   w.stack[len(w.stack)-1],
		Count:   len(w.currentSiblings()),
		Checked: node.Checked,
	})
}
