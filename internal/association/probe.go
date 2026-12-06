package association

import (
	"os"

	"godesktop/internal/window"
)

// WindowChecker 是窗口关联核对的接缝：报告承接文档的窗口 Kind 是否就绪。
type WindowChecker interface {
	WindowKindReady(kind string) bool
}

// OSProbe 用 os.Stat 核对进程关联的可执行路径是否真实存在（不是空指向）；
// 窗口关联核对委托给注入的 WindowChecker（如 ManagerWindowChecker）。
type OSProbe struct {
	Window WindowChecker
}

// FileExists 实现 Probe：路径在文件系统上存在即进程目标有效。
func (p OSProbe) FileExists(path string) bool {
	if path == "" {
		return false
	}
	_, err := os.Stat(path)
	return err == nil
}

// WindowKindReady 实现 Probe。
func (p OSProbe) WindowKindReady(kind string) bool {
	return p.Window != nil && p.Window.WindowKindReady(kind)
}

// ManagerWindowChecker 把 internal/window.Manager 的窗口快照适配为窗口关联核对器：
// 窗口栈中存在指定 Kind 且 Visible 的窗口，即认为该窗口关联已注册、可承接文档。
//
// 这样“窗口与进程的关联都要核对”里的窗口一维直接复用仓库既有的窗口栈，
// 而不是另造一套窗口状态。
type ManagerWindowChecker struct {
	M *window.Manager
}

// WindowKindReady 实现 WindowChecker。
func (c ManagerWindowChecker) WindowKindReady(kind string) bool {
	if c.M == nil || kind == "" {
		return false
	}
	for _, w := range c.M.Snapshot() {
		if w.Kind == kind && w.Visible {
			return true
		}
	}
	return false
}

// 编译期保证适配类型满足接口。
var _ WindowChecker = ManagerWindowChecker{}
var _ Probe = OSProbe{}
