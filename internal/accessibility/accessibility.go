// Package accessibility 检查屏幕阅读器标签与焦点顺序。
package accessibility

import "strings"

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
