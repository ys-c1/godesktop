// Package model 放桌面端共用的窗口、托盘与 IPC 类型。
package model

import "errors"

var (
	ErrBadOption = errors.New("参数非法")
	ErrNotFound  = errors.New("对象不存在")
	ErrTimeout   = errors.New("调用超时")
	ErrCycle     = errors.New("存在循环依赖")
)

// Rect 是虚拟桌面坐标系下的矩形与尺寸。
type Rect struct {
	X, Y, W, H int
}

// 窗口布局状态。
const (
	WindowStateNormal     = "normal"     // 普通窗口：Bounds 即用户摆放的矩形
	WindowStateMaximized  = "maximized"  // 最大化：还原后应回到最大化语义
	WindowStateFullscreen = "fullscreen" // 全屏中：由全屏往返记录负责还原
)

// Monitor 描述一块显示器。
//
// Bounds 是该屏在虚拟桌面坐标系下的整块矩形（各屏 Bounds 两两不交）；
// WorkArea 是扣除任务栏/停靠栏后的可用区域；Taskbar 是任务栏保留带，
// 与 WorkArea 互补，专门用于独立的任务栏遮挡判定。
//
// ID 必须是稳定的显示器标识（平台 display id 或 EDID/序列号派生），
// 不能用“当前第几块屏”这类易变序号——全屏恢复要靠它找回同一块屏。
type Monitor struct {
	ID       string // 稳定显示器编号
	Bounds   Rect   // 整块屏幕（虚拟桌面坐标）
	WorkArea Rect   // 工作区（不含任务栏）
	Taskbar  Rect   // 任务栏保留带
	Primary  bool   // 是否主显示器
}

// Window 是一个窗口。
type Window struct {
	ID        string
	Title     string
	Kind      string
	Visible   bool
	Z         int
	Bounds    Rect
	MonitorID string // 窗口归属显示器的稳定编号；空表示旧版单屏数据
	WinState  string // normal / maximized / fullscreen
}

// TrayItem 是托盘菜单项。
type TrayItem struct {
	ID      string
	Label   string
	Enabled bool
	Checked bool
}

// Request 是一条 IPC 请求。
type Request struct {
	ID      string
	Channel string
	Payload string
}

// Response 是 IPC 回包。
type Response struct {
	ID      string
	Payload string
	Err     error
}
