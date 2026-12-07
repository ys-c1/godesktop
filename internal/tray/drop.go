package tray

// drop.go 把托盘图标注册为文件投放目标。
//
// 修复前托盘只有菜单（Menu），没有任何拖放注册：窗口最小化到托盘后，
// 用户把文件拖到托盘图标上，平台把拖放事件发给托盘宿主，但应用侧没有
// 注册 DropTarget / 没有处理器，事件被静默吞掉，表现为"没有任何反应"。
//
// 本文件的约束：
//   - 托盘与主窗口必须共用同一个 dropzone.Rules 和同一个 dropzone.Pipeline
//     （同一判定函数、同一交付 Sink），注册记录里带规则指纹可机器核对；
//   - 反馈以托盘图标变色为主（hover 蓝 / 部分接收琥珀 / 全接收绿 / 拒绝红），
//     不弹气泡或通知；图标状态同时产出无障碍文案；
//   - 投放按整批 []string 处理，一次拖十个文件也是一次 Handle、同一套规则。

import (
	"fmt"
	"sync"

	"godesktop/internal/dropzone"
	"godesktop/internal/model"
)

// IconColor 是托盘图标的逻辑反馈色，平台适配层据此切换图标资源或着色。
type IconColor string

const (
	IconDefault IconColor = "default" // 常态：品牌原色
	IconHover   IconColor = "hover"   // 拖拽悬停进入：强调蓝
	IconPartial IconColor = "partial" // 批次中部分接收：琥珀
	IconAccept  IconColor = "accept"  // 整批全部接收：成功绿
	IconReject  IconColor = "reject"  // 整批全部被规则拒绝：警示红
)

// 反馈色板（逻辑十六进制值；真实平台可映射为系统强调色或成套图标）。
const (
	ColorHexDefault = "#5B6472"
	ColorHexHover   = "#2F7CF6"
	ColorHexPartial = "#E8A33D"
	ColorHexAccept  = "#2FA84F"
	ColorHexReject  = "#D83A34"
)

// ColorHex 返回反馈状态对应的色值。
func ColorHex(c IconColor) string {
	switch c {
	case IconHover:
		return ColorHexHover
	case IconPartial:
		return ColorHexPartial
	case IconAccept:
		return ColorHexAccept
	case IconReject:
		return ColorHexReject
	default:
		return ColorHexDefault
	}
}

// IconState 是托盘图标的可渲染快照，也是无障碍朗读文案的来源。
type IconState struct {
	TargetID    string    `json:"targetId"`
	Color       IconColor `json:"color"`
	Hex         string    `json:"hex"`
	Hover       bool      `json:"hover"`
	Accepted    int       `json:"accepted"`
	Rejected    int       `json:"rejected"`
	Message     string    `json:"message"`
	FeedbackSeq int       `json:"feedbackSeq"`
}

// A11yText 返回屏幕阅读器应朗读的状态文本——图标变色的无障碍等价反馈，
// 保证看不见颜色的用户也能知道"能不能松、投了几个、拒了几个"。
func (i IconState) A11yText() string {
	switch i.Color {
	case IconHover:
		return "托盘图标投放区，文件拖拽悬停中，松开以投放"
	case IconAccept:
		return fmt.Sprintf("托盘投放完成，已接收 %d 个文件", i.Accepted)
	case IconPartial:
		return fmt.Sprintf("托盘投放完成，接收 %d 个文件，拒绝 %d 个类型不支持的文件", i.Accepted, i.Rejected)
	case IconReject:
		return fmt.Sprintf("托盘投放完成，%d 个文件均不在支持类型内", i.Rejected)
	default:
		if i.Message != "" {
			return i.Message
		}
		return "托盘图标"
	}
}

// Surface 是投放面标识，直接复用 dropzone.Source 枚举，避免两端各定义一套。
type Surface = dropzone.Source

const (
	// SurfaceTrayIcon 托盘图标本体（StatusNotifierItem / NotifyIcon / NSStatusItem）。
	SurfaceTrayIcon = dropzone.SourceTrayIcon
	// SurfaceMainWindow 主窗口投放区（一致性基准）。
	SurfaceMainWindow = dropzone.SourceMainWindow
)

// PayloadKind 是注册的拖放数据类型。平台差异（Windows CF_HDROP、
// Linux XDND 的 text/uri-list、macOS NSFilenamesPboardType）在 Registrar
// 适配层收敛，骨架内统一抽象为文件路径列表。
type PayloadKind string

// PayloadFilePaths 表示文件路径列表（多选批次）。
const PayloadFilePaths PayloadKind = "file-paths"

// Registration 是一次投放目标注册的可核对记录。
type Registration struct {
	Surface          Surface       `json:"surface"`
	TargetID         string        `json:"targetId"`
	Payloads         []PayloadKind `json:"payloads"`
	RulesFingerprint string        `json:"rulesFingerprint"`
	AllowExt         []string      `json:"allowExt"`
	Handler          string        `json:"handler"`
}

// Registrar 是平台投放注册端口。真实实现对接各平台拖放 API；
// 核对与测试用 MemoryRegistrar 把"注册了哪些目标"落成可断言的记录。
type Registrar interface {
	Register(reg Registration) error
	Unregister(surface Surface, targetID string) error
	Get(surface Surface) (Registration, bool)
	Registrations() []Registration
}

// MemoryRegistrar 用内存表记录注册结果（测试、核对命令、无托盘环境演示共用）。
type MemoryRegistrar struct {
	mu    sync.Mutex
	regs  map[Surface]Registration
	order []Surface
}

// NewMemoryRegistrar 建内存注册器。
func NewMemoryRegistrar() *MemoryRegistrar {
	return &MemoryRegistrar{regs: map[Surface]Registration{}}
}

// Register 登记（同面重复登记为覆盖更新）。
func (r *MemoryRegistrar) Register(reg Registration) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.regs[reg.Surface]; !ok {
		r.order = append(r.order, reg.Surface)
	}
	r.regs[reg.Surface] = cloneRegistration(reg)
	return nil
}

// Unregister 注销指定面与目标；目标不存在返回 model.ErrNotFound。
func (r *MemoryRegistrar) Unregister(surface Surface, targetID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	reg, ok := r.regs[surface]
	if !ok || reg.TargetID != targetID {
		return model.ErrNotFound
	}
	delete(r.regs, surface)
	out := r.order[:0]
	for _, s := range r.order {
		if s != surface {
			out = append(out, s)
		}
	}
	r.order = out
	return nil
}

// Get 取某投放面的注册记录。
func (r *MemoryRegistrar) Get(surface Surface) (Registration, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	reg, ok := r.regs[surface]
	if !ok {
		return Registration{}, false
	}
	return cloneRegistration(reg), true
}

// Registrations 按注册顺序返回全部记录副本。
func (r *MemoryRegistrar) Registrations() []Registration {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]Registration, 0, len(r.order))
	for _, s := range r.order {
		out = append(out, cloneRegistration(r.regs[s]))
	}
	return out
}

func cloneRegistration(reg Registration) Registration {
	reg.Payloads = append([]PayloadKind(nil), reg.Payloads...)
	reg.AllowExt = append([]string(nil), reg.AllowExt...)
	return reg
}

// OutcomeKind 是一次托盘投放的处置类别。
type OutcomeKind string

const (
	// OutcomeHandled 目标已注册，事件经过共用管线处理并给出图标反馈。
	OutcomeHandled OutcomeKind = "handled"
	// OutcomeNoResponse 目标未注册/已注销：事件无接收者，用户侧零反馈
	// （修复前托盘的真实行为）。
	OutcomeNoResponse OutcomeKind = "no-response"
)

// DropEvent 是一次托盘投放（或被吞事件）的完整留痕。
type DropEvent struct {
	Seq      int               `json:"seq"`
	Surface  Surface           `json:"surface"`
	TargetID string            `json:"targetId"`
	Kind     OutcomeKind       `json:"kind"`
	Paths    []string          `json:"paths"`
	Accepted []string          `json:"accepted"`
	Rejected []string          `json:"rejected"`
	Reasons  map[string]string `json:"reasons,omitempty"`
	Color    IconColor         `json:"color"`
	Hex      string            `json:"hex"`
	Message  string            `json:"message"`
}

// DropController 是托盘图标投放目标：负责注册生命周期、图标变色反馈，
// 判定与交付全部委托给与主窗口共用的 dropzone.Pipeline。
type DropController struct {
	mu         sync.Mutex
	id         string
	pipeline   *dropzone.Pipeline
	registrar  Registrar
	icon       IconState
	events     []DropEvent
	seq        int
	registered bool
}

// NewDropController 建托盘投放控制器。pipeline 必须是主窗口共用的那一条
// （传 nil 时自建默认管线，仅用于独立小测试）；registrar 为 nil 时用内存注册器。
func NewDropController(id string, pipeline *dropzone.Pipeline, registrar Registrar) *DropController {
	if pipeline == nil {
		pipeline = dropzone.NewPipeline(dropzone.DefaultRules(), dropzone.NewRecordingSink())
	}
	if registrar == nil {
		registrar = NewMemoryRegistrar()
	}
	return &DropController{
		id:        id,
		pipeline:  pipeline,
		registrar: registrar,
		icon: IconState{
			TargetID: id, Color: IconDefault, Hex: ColorHex(IconDefault),
			Message: "托盘图标，文件投放目标未注册",
		},
	}
}

// Pipeline 返回共用管线（供装配层把主窗口也接到同一条）。
func (c *DropController) Pipeline() *dropzone.Pipeline { return c.pipeline }

// Registrar 返回平台注册器（核对注册清单用）。
func (c *DropController) Registrar() Registrar { return c.registrar }

// Registered 报告托盘目标是否已注册。
func (c *DropController) Registered() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.registered
}

// Registration 构造当前注册记录：规则指纹与白名单直接取自共用管线，
// 因此注册内容天然与主窗口一致。
func (c *DropController) Registration() Registration {
	rules := c.pipeline.Rules()
	return Registration{
		Surface:          SurfaceTrayIcon,
		TargetID:         c.id,
		Payloads:         []PayloadKind{PayloadFilePaths},
		RulesFingerprint: rules.Fingerprint(),
		AllowExt:         rules.AllowExtCopy(),
		Handler:          "tray.DropController.Drop -> dropzone.Pipeline.Handle",
	}
}

// Register 向平台注册托盘图标投放目标（重复调用为幂等覆盖）。
func (c *DropController) Register() (Registration, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	reg := c.Registration()
	if err := c.registrar.Register(reg); err != nil {
		return Registration{}, err
	}
	c.registered = true
	c.icon = IconState{
		TargetID: c.id, Color: IconDefault, Hex: ColorHex(IconDefault),
		Message: "托盘图标，文件投放目标已注册",
	}
	return cloneRegistration(reg), nil
}

// Unregister 注销托盘投放目标（应用退出或托盘宿主重建旧实例时调用）。
func (c *DropController) Unregister() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.registrar.Unregister(SurfaceTrayIcon, c.id); err != nil {
		return err
	}
	c.registered = false
	c.icon = IconState{
		TargetID: c.id, Color: IconDefault, Hex: ColorHex(IconDefault),
		Message: "托盘图标，文件投放目标已注销",
	}
	return nil
}

// DragEnter 处理拖拽进入托盘图标：图标变强调蓝，表示"可以松开"。
// 未注册时不产生任何反馈（与修复前一致）。
func (c *DropController) DragEnter() IconState {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.registered {
		return c.iconSnapshot()
	}
	c.icon.Color = IconHover
	c.icon.Hex = ColorHex(IconHover)
	c.icon.Hover = true
	c.icon.Message = "拖拽悬停：松开以投放文件"
	return c.iconSnapshot()
}

// DragLeave 处理拖拽离开：图标复位常态色并清掉本批计数。
func (c *DropController) DragLeave() IconState {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.icon.Color = IconDefault
	c.icon.Hex = ColorHex(IconDefault)
	c.icon.Hover = false
	c.icon.Accepted = 0
	c.icon.Rejected = 0
	c.icon.Message = "托盘图标，文件投放目标已注册"
	return c.iconSnapshot()
}

// ResetFeedback 在结果色展示一段时间后由平台定时器回调，把图标复位常态。
func (c *DropController) ResetFeedback() IconState {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.icon.Color = IconDefault
	c.icon.Hex = ColorHex(IconDefault)
	c.icon.Hover = false
	c.icon.Message = "托盘图标，文件投放目标已注册"
	return c.iconSnapshot()
}

// Icon 返回当前图标状态快照。
func (c *DropController) Icon() IconState {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.iconSnapshot()
}

// Events 返回托盘投放事件日志副本。
func (c *DropController) Events() []DropEvent {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]DropEvent, len(c.events))
	copy(out, c.events)
	return out
}

// Drop 处理一次托盘文件投放（paths 为整批路径，支持一次多选十个）。
// 已注册时：走共用管线统一判定与交付 → 按结果设置图标颜色 → 留痕；
// 未注册时：记录一条 NoResponse 事件，不判定、不交付、不变色。
func (c *DropController) Drop(paths []string) DropEvent {
	c.mu.Lock()
	defer c.mu.Unlock()

	if !c.registered {
		c.seq++
		ev := DropEvent{
			Seq: c.seq, Surface: SurfaceTrayIcon, TargetID: c.id,
			Kind: OutcomeNoResponse, Paths: append([]string(nil), paths...),
			Color: c.icon.Color, Hex: c.icon.Hex,
			Message: "托盘投放目标未注册：拖放事件无接收者",
		}
		c.events = append(c.events, ev)
		return ev
	}

	// 与主窗口完全相同的管线入口（管线内部自带锁与判定）。
	rec := c.pipeline.Handle(SurfaceTrayIcon, paths)
	v := rec.Verdict
	nAccepted, nRejected := len(v.Accepted), len(v.Rejected)
	color, message := ResultFeedback(nAccepted, nRejected)

	c.seq++
	c.icon.Color = color
	c.icon.Hex = ColorHex(color)
	c.icon.Hover = false
	c.icon.Accepted = nAccepted
	c.icon.Rejected = nRejected
	c.icon.Message = message
	c.icon.FeedbackSeq++

	ev := DropEvent{
		Seq:      c.seq,
		Surface:  SurfaceTrayIcon,
		TargetID: c.id,
		Kind:     OutcomeHandled,
		Paths:    append([]string(nil), paths...),
		Accepted: append([]string(nil), v.Accepted...),
		Rejected: append([]string(nil), v.Rejected...),
		Reasons:  v.Reason,
		Color:    color,
		Hex:      ColorHex(color),
		Message:  message,
	}
	c.events = append(c.events, ev)
	return ev
}

func (c *DropController) iconSnapshot() IconState {
	return c.icon
}

// ResultFeedback 按一批的判定结果选择图标反馈色与文案。
func ResultFeedback(nAccepted, nRejected int) (IconColor, string) {
	switch {
	case nAccepted > 0 && nRejected > 0:
		return IconPartial, fmt.Sprintf("部分接收：%d 个文件已导入，%d 个类型不支持", nAccepted, nRejected)
	case nAccepted > 0:
		return IconAccept, fmt.Sprintf("已接收 %d 个文件", nAccepted)
	case nRejected > 0:
		return IconReject, fmt.Sprintf("%d 个文件类型不支持", nRejected)
	default:
		return IconDefault, "空投放：没有文件路径"
	}
}
