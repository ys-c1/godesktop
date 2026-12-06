// Package redraw 管自绘标题栏的主题失效与强制重绘。
//
// 自绘标题栏不随系统主题自动刷新：系统切到浅色后，非激活窗口的标题栏
// 仍保留旧主题的缓存表面，直到移动、激活等事件顺带重画才消除残影。
// 本包把“外观上下文变化”归一化为一个事件集合，集合内事件由主循环统一
// 调用自绘层的强制重绘入口（Surface.ForceRedraw），集合外事件一律跳过，
// 不允许把清残影寄托在窗口移动等顺带重绘上。
package redraw

import (
	"fmt"
	"sync"

	"godesktop/internal/model"
)

// Kind 是主循环事件分类。
type Kind int

const (
	EvUnknown Kind = iota

	// —— 集合内：外观上下文变化，必须强制重绘 ——
	EvSystemThemeChanged    // 系统明暗模式切换
	EvSystemAccentChanged   // 系统强调色/调色板变化
	EvHighContrastChanged   // 高对比度/无障碍主题切换
	EvAppThemeChanged       // 应用内主题覆盖变化
	EvThemeFollowChanged    // “跟随系统”开关变化：生效主题可能改变而系统事件不来
	EvColorSchemePreference // 配色偏好通知（preferredColorScheme/prefers-color-scheme）
	EvDpiChanged            // 缩放变化：标题栏按 DPI 光栅化，缓存表面失效
	EvDisplayChanged        // 显示器增删/主屏切换：每屏外观上下文不同

	// —— 集合外：不携带外观语义，不得依赖它们清残影 ——
	EvWindowMoved
	EvWindowResized
	EvWindowFocused
	EvWindowUnfocused
	EvWindowExposed
	EvTitleChanged
	EvPointer
	EvKey
)

var kindNames = map[Kind]string{
	EvUnknown:               "unknown",
	EvSystemThemeChanged:    "system-theme-changed",
	EvSystemAccentChanged:   "system-accent-changed",
	EvHighContrastChanged:   "high-contrast-changed",
	EvAppThemeChanged:       "app-theme-changed",
	EvThemeFollowChanged:    "theme-follow-changed",
	EvColorSchemePreference: "color-scheme-preference",
	EvDpiChanged:            "dpi-changed",
	EvDisplayChanged:        "display-changed",
	EvWindowMoved:           "window-moved",
	EvWindowResized:         "window-resized",
	EvWindowFocused:         "window-focused",
	EvWindowUnfocused:       "window-unfocused",
	EvWindowExposed:         "window-exposed",
	EvTitleChanged:          "title-changed",
	EvPointer:               "pointer",
	EvKey:                   "key",
}

// String 返回事件的稳定短名，用于日志与统计。
func (k Kind) String() string {
	if s, ok := kindNames[k]; ok {
		return s
	}
	return "unknown"
}

// requiredOrder 固定集合顺序，保证 RequiredKinds 输出稳定可测。
var requiredOrder = []Kind{
	EvSystemThemeChanged,
	EvSystemAccentChanged,
	EvHighContrastChanged,
	EvAppThemeChanged,
	EvThemeFollowChanged,
	EvColorSchemePreference,
	EvDpiChanged,
	EvDisplayChanged,
}

var requiredSet = func() map[Kind]struct{} {
	m := make(map[Kind]struct{}, len(requiredOrder))
	for _, k := range requiredOrder {
		m[k] = struct{}{}
	}
	return m
}()

// kindReason 说明每个集合内事件为什么必须重绘。
var kindReason = map[Kind]string{
	EvSystemThemeChanged:    "系统明暗模式切换，标题栏背景/文字/按钮配色全部失效",
	EvSystemAccentChanged:   "强调色或系统调色板变化，标题栏激活态与图标着色失效",
	EvHighContrastChanged:   "高对比度主题切换，整套对比度配色失效，同时是无障碍要求",
	EvAppThemeChanged:       "应用内手动切换主题，生效外观直接变化",
	EvThemeFollowChanged:    "跟随系统开关翻转时生效主题可能改变，且系统不一定再发事件",
	EvColorSchemePreference: "工具包/窗口管理通道的配色偏好通知，部分平台只发它不发系统主题事件",
	EvDpiChanged:            "DPI/缩放变化，按 DPI 光栅化的标题栏缓存表面尺寸与颜色都失效",
	EvDisplayChanged:        "显示器增删或主屏切换，每屏可带不同的明暗模式与缩放上下文",
}

// RequiredKinds 返回必须触发强制重绘的事件集合（顺序固定）。
func RequiredKinds() []Kind {
	out := make([]Kind, len(requiredOrder))
	copy(out, requiredOrder)
	return out
}

// RequiresRedraw 报告事件是否在强制重绘集合内。
func RequiresRedraw(k Kind) bool {
	_, ok := requiredSet[k]
	return ok
}

// Reason 返回集合内事件必须重绘的理由，集合外事件返回空串。
func Reason(k Kind) string { return kindReason[k] }

// nativeEvents 把各平台原生通知归一化到内部事件类型。
// 键统一小写，格式为 “平台:原生消息”。
var nativeEvents = map[string]Kind{
	// Windows
	"windows:wm_settingchange/theme":         EvSystemThemeChanged,
	"windows:wm_themechanged":                EvSystemThemeChanged,
	"windows:wm_settingchange/accent":        EvSystemAccentChanged,
	"windows:wm_dwmcolorizationcolorchanged": EvSystemAccentChanged,
	"windows:wm_settingchange/highcontrast":  EvHighContrastChanged,
	"windows:wm_dpichanged":                  EvDpiChanged,
	"windows:wm_displaychange":               EvDisplayChanged,
	"windows:wm_move":                        EvWindowMoved,
	"windows:wm_size":                        EvWindowResized,
	"windows:wm_activate/focus":              EvWindowFocused,
	"windows:wm_activate/blur":               EvWindowUnfocused,
	"windows:wm_paint":                       EvWindowExposed,
	// Linux（XDG desktop portal / GNOME-KDE 配色约定）
	"linux:xdg_appearance/color-scheme": EvSystemThemeChanged,
	"linux:xdg_appearance/accent-color": EvSystemAccentChanged,
	"linux:gsettings/gtk-theme-name":    EvSystemThemeChanged,
	"linux:gsettings/high-contrast":     EvHighContrastChanged,
	"linux:xdg_output/changed":          EvDisplayChanged,
	"linux:configure_notify/move":       EvWindowMoved,
	"linux:configure_notify/resize":     EvWindowResized,
	"linux:focus_in":                    EvWindowFocused,
	"linux:focus_out":                   EvWindowUnfocused,
	"linux:expose":                      EvWindowExposed,
	// macOS
	"darwin:apple_interface_theme":               EvSystemThemeChanged,
	"darwin:apple_accent_color":                  EvSystemAccentChanged,
	"darwin:nscolorsystemcolorsdidchange":        EvSystemAccentChanged,
	"darwin:nswindow_didchangebackingproperties": EvDpiChanged,
	"darwin:nsworkspace_diddisplaysreconfigure":  EvDisplayChanged,
	"darwin:nswindow_didbecomemain":              EvWindowFocused,
	"darwin:nswindow_didresignmain":              EvWindowUnfocused,
	"darwin:nswindowdidmove":                     EvWindowMoved,
	"darwin:nswindowdidresize":                   EvWindowResized,
}

// Normalize 把平台原生通知归一化到事件类型，未知通知返回 EvUnknown。
// platform 取 windows/linux/darwin，native 为原生消息名，大小写不敏感。
func Normalize(platform, native string) Kind {
	if k, ok := nativeEvents[lower(platform+":"+native)]; ok {
		return k
	}
	return EvUnknown
}

func lower(s string) string {
	b := []byte(s)
	for i := range b {
		if b[i] >= 'A' && b[i] <= 'Z' {
			b[i] += 'a' - 'A'
		}
	}
	return string(b)
}

// Surface 是自绘层（标题栏）必须实现的强制重绘入口。
// 系统不会替自绘层刷新，主题切换后只有走这个入口才能丢弃旧表面。
type Surface interface {
	// ForceRedraw 丢弃缓存表面并按当前主题立即重绘。
	// windowID 为空表示重绘全部窗口；返回实际重绘的窗口数。
	ForceRedraw(windowID string) int
}

// FuncSurface 用一个回调实现 Surface，方便把真实自绘层接进来。
type FuncSurface func(windowID string) int

// ForceRedraw 转发给包装的回调。
func (f FuncSurface) ForceRedraw(windowID string) int { return f(windowID) }

// Recorder 记录强制重绘调用，供测试与演示核对。
type Recorder struct {
	mu      sync.Mutex
	calls   []string
	windows int
}

// ForceRedraw 记录一次调用：空 id 记为全量重绘。
func (r *Recorder) ForceRedraw(windowID string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls = append(r.calls, windowID)
	if windowID == "" {
		return 0 // 无真实窗口可枚举，只记录全量调用
	}
	r.windows++
	return 1
}

// CallCount 返回累计强制重绘次数。
func (r *Recorder) CallCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.calls)
}

// Calls 返回每次调用的窗口 id 快照（空串代表全量）。
func (r *Recorder) Calls() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]string, len(r.calls))
	copy(out, r.calls)
	return out
}

// Event 是主循环投递给重绘控制器的事件。
type Event struct {
	Kind     Kind
	WindowID string // 全局事件留空
	// Signature 是生效外观签名（如 "dark#accent7"），用于同主题去重；
	// 留空表示无法判断，控制器不做去重，直接重绘。
	Signature string
}

// Stats 是控制器的累计计数快照。
type Stats struct {
	ThemeEvents    int // 收到的集合内事件数
	OtherEvents    int // 收到的集合外事件数（全部跳过，未触发重绘）
	Forced         int // 实际触发的强制重绘次数
	Deduped        int // 同签名去重而跳过的次数
	PendingFlushed int // 经 Invalidate/Flush 合并触发的次数
	WindowsRedrawn int // 累计重绘的窗口数
}

// Controller 把集合内事件翻译成自绘层的统一强制重绘。
// 主循环只跟它打交道，不直接碰自绘层。
type Controller struct {
	mu      sync.Mutex
	surface Surface
	lastSig string
	haveSig bool
	pending bool
	stats   Stats
}

// NewController 绑定一个自绘层，surface 为空返回参数错误。
func NewController(s Surface) (*Controller, error) {
	if s == nil {
		return nil, fmt.Errorf("%w: 自绘层 Surface 为空", model.ErrBadOption)
	}
	return &Controller{surface: s}, nil
}

// Dispatch 处理一条主循环事件。
// 集合内事件：同签名去重后立即强制重绘，返回 true；
// 集合外事件：只计数不重绘，返回 false。
func (c *Controller) Dispatch(ev Event) (bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !RequiresRedraw(ev.Kind) {
		c.stats.OtherEvents++
		return false, nil
	}
	c.stats.ThemeEvents++
	if ev.Signature != "" && c.haveSig && ev.Signature == c.lastSig {
		c.stats.Deduped++
		return false, nil
	}
	n := c.surface.ForceRedraw(ev.WindowID)
	c.pending = false
	if ev.Signature != "" {
		c.lastSig = ev.Signature
		c.haveSig = true
	}
	c.stats.Forced++
	c.stats.WindowsRedrawn += n
	return true, nil
}

// Invalidate 标记外观失效但不立即重绘，供主循环把同一帧内的
// 多个主题事件合并，到帧尾统一 Flush 一次。
func (c *Controller) Invalidate(signature string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.pending = true
	if signature != "" {
		c.lastSig = signature
		c.haveSig = true
	}
}

// Flush 把挂起的失效合并成一次全量强制重绘；没有挂起失效时是空操作。
func (c *Controller) Flush() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.pending {
		return 0
	}
	n := c.surface.ForceRedraw("")
	c.pending = false
	c.stats.Forced++
	c.stats.PendingFlushed++
	c.stats.WindowsRedrawn += n
	return n
}

// ForceRedraw 是暴露给主循环的统一强制重绘入口，
// 主题切换确认后由主循环直接调用，绕过事件去重。
func (c *Controller) ForceRedraw(windowID string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	n := c.surface.ForceRedraw(windowID)
	c.pending = false
	c.stats.Forced++
	c.stats.WindowsRedrawn += n
	return n
}

// Stats 返回累计计数快照。
func (c *Controller) Stats() Stats {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.stats
}
