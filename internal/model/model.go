// Package model 放桌面端共用的窗口、托盘与 IPC 类型。
package model

import "errors"

var (
	ErrBadOption  = errors.New("参数非法")
	ErrNotFound   = errors.New("对象不存在")
	ErrTimeout    = errors.New("调用超时")
	ErrCycle      = errors.New("存在循环依赖")
	ErrNoSnapshot = errors.New("无吸附前快照")
)

// 窗口状态。
const (
	StateNormal     = "normal"
	StateMaximized  = "maximized"
	StateFullscreen = "fullscreen"
)

// Rect 是屏幕坐标与尺寸。
type Rect struct {
	X, Y, W, H int
}

// Screen 是一块显示器。ID 由系统分配，热插拔后编号可能变化，
// 所以任何保存 ID 的地方都要容忍 ID 失效、按几何回退。
type Screen struct {
	ID      string
	Bounds  Rect // 全局坐标
	Primary bool
}

// SnapSnapshot 是吸附（贴边最大化）前的窗口状态快照。
// 还原必须完整依赖它，缺任何一个字段都会产生还原误差：
//   - Bounds：吸附前矩形，相对 ScreenID 所指屏幕原点的坐标（多屏坐标基准不同，必须相对化）
//   - ScreenID：坐标基准屏的编号；缺了它跨屏还原会落到主屏，相对位置对但屏不对
//   - ScreenBounds：吸附时该屏的全局几何，用于热插拔重编号后的几何匹配回退
//   - State：吸附前窗口状态，否则还原后仍是最大化
//   - Visible：吸附前可见性
//   - Z：吸附前层叠序，供整栈恢复使用
type SnapSnapshot struct {
	Bounds       Rect
	ScreenID     string
	ScreenBounds Rect
	State        string
	Visible      bool
	Z            int
}

// Window 是一个窗口。
type Window struct {
	ID      string
	Title   string
	Kind    string
	Visible bool
	Z       int
	Bounds  Rect // 全局坐标
	State   string
	PreSnap *SnapSnapshot // 非空表示当前处于吸附态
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
