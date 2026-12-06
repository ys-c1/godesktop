// Package accessibility 检查屏幕阅读器标签、焦点框与焦点顺序。
package accessibility

import (
	"strings"

	"godesktop/internal/model"
)

// Label 是一个控件的无障碍信息。
type Label struct {
	Control string
	Text    string
	Role    string
}

// Missing 返回缺少可读名称的控件。
func Missing(labels []Label) []string {
	var out []string
	for _, l := range labels {
		if strings.TrimSpace(l.Text) == "" {
			out = append(out, l.Control)
		}
	}
	return out
}

// Duplicates 返回名称重复的控件组。
func Duplicates(labels []Label) map[string][]string {
	m := map[string][]string{}
	for _, l := range labels {
		t := strings.TrimSpace(l.Text)
		if t == "" {
			continue
		}
		m[t] = append(m[t], l.Control)
	}
	out := map[string][]string{}
	for k, v := range m {
		if len(v) > 1 {
			out[k] = v
		}
	}
	return out
}

// FocusOrderOK 判断键盘顺序与视觉顺序是否一致。
func FocusOrderOK(visual, tab []string) bool {
	if len(visual) != len(tab) {
		return false
	}
	for i := range visual {
		if visual[i] != tab[i] {
			return false
		}
	}
	return true
}

// NeedsOwnRing 判断是否需要自绘焦点框：系统不画，或者控件是自绘的。
func NeedsOwnRing(custom bool, nativeRing bool) bool {
	return custom || !nativeRing
}

// 自绘控件类别。这些控件的系统焦点框会被自绘层盖住，必须自己画。
const (
	KindMenuItem   = "menu-item"      // 自绘菜单项
	KindTrayItem   = "tray-item"      // 托盘菜单项
	KindListItem   = "list-item"      // 列表项
	KindTreeNode   = "tree-node"      // 树节点
	KindTab        = "tab"            // 标签页头
	KindToolbarBtn = "toolbar-button" // 工具栏按钮
	KindButton     = "button"         // 自绘按钮
	KindCheckbox   = "checkbox"       // 复选框
	KindRadio      = "radio"          // 单选框
	KindSwitch     = "switch"         // 开关
	KindSlider     = "slider"         // 滑块
	KindCombo      = "combobox"       // 组合框
	KindTextField  = "text-field"     // 文本输入框
	KindLink       = "link"           // 链接
	KindGridCell   = "grid-cell"      // 表格单元格
	KindDropzone   = "dropzone"       // 文件投放区
)

// RingRequired 是必须自绘焦点框的控件集合。
var RingRequired = map[string]bool{
	KindMenuItem:   true,
	KindTrayItem:   true,
	KindListItem:   true,
	KindTreeNode:   true,
	KindTab:        true,
	KindToolbarBtn: true,
	KindButton:     true,
	KindCheckbox:   true,
	KindRadio:      true,
	KindSwitch:     true,
	KindSlider:     true,
	KindCombo:      true,
	KindTextField:  true,
	KindLink:       true,
	KindGridCell:   true,
	KindDropzone:   true,
}

// 焦点框规范：颜色随系统主题取（高对比色），线宽按 DIP 计并有最小值，
// 与相邻背景的最小对比度为 3:1。
const (
	MinRingStrokeDIP = 2.0 // 最小线宽（DIP），高分屏按缩放换算成物理像素
	MinRingContrast  = 3.0 // 焦点框与相邻色的最小对比度
)

// RingStrokePx 把最小线宽换算成物理像素，scale 为屏幕缩放（如 2.0 表示 200%）。
// 直接用物理像素定宽在高分屏上会被缩到看不见，所以必须先定 DIP 再换算。
func RingStrokePx(scale float64) float64 {
	if scale < 1 {
		scale = 1
	}
	return MinRingStrokeDIP * scale
}

// RingOK 检查焦点框线宽（DIP）是否达到最小尺寸。
func RingOK(strokeDIP float64) bool {
	return strokeDIP >= MinRingStrokeDIP
}

// MisopDelta 返回绘制焦点框前后误操作占比的差值（百分点），正值表示下降。
// before、after 都是百分比，取值 0–100。
func MisopDelta(before, after float64) (float64, error) {
	if before < 0 || before > 100 || after < 0 || after > 100 {
		return 0, model.ErrBadOption
	}
	return before - after, nil
}
