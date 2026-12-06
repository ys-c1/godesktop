// Package model 放桌面端共用的窗口、托盘与 IPC 类型。
package model

import "errors"

var (
	ErrBadOption = errors.New("参数非法")
	ErrNotFound  = errors.New("对象不存在")
	ErrTimeout   = errors.New("调用超时")
	ErrCycle     = errors.New("存在循环依赖")
)

// Rect 是屏幕坐标与尺寸。
type Rect struct {
	X, Y, W, H int
}

// Window 是一个窗口。
type Window struct {
	ID      string
	Title   string
	Kind    string
	Visible bool
	Z       int
	Bounds  Rect
}

// TrayItem 是托盘菜单项。
type TrayItem struct {
	ID      string
	Label   string
	Key     string // Label 的多语言 key；非空时无障碍名称随语言解析，不用硬编码文案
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
