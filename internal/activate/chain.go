// Package activate 实现"把主窗口拉到前台"的唯一激活调用链。
//
// 托盘菜单项点击与托盘气泡点击都必须进入同一条链（App.ActivateMain），
// 不允许气泡回调私自实现一套 show/focus——两套实现迟早分叉。
//
// 链上环节顺序固定（见 Order）：
//
//	show     显示窗口（取消隐藏/最小化），只保证可见
//	raise    提升 Z 序到栈顶（应用内栈 + 窗口系统 raise）
//	activate 向窗口管理器请求前台激活（焦点窃取防护可能拒绝）
//	verify   回读当前前台窗口，核对目标是否真的前置
//	attend   核对失败时任务栏图标闪烁兜底（Attention），并记录失败
//
// 顺序依据：先映射可见窗口，再抬 stacking 到顶，然后才请求 WM 前台；
// 前台请求是异步/受策略约束的，必须回读核对；闪烁只是核对失败后的兜底，
// 不能替代激活。线上症状"窗口没前置、任务栏图标闪一下"正是缺了
// raise/activate、且把 WM 的注意力闪烁误当成了激活成功。
package activate

import (
	"sync"
	"time"
)

// 来源种类。
const (
	SourceMenu    = "menu"    // 托盘菜单项
	SourceBalloon = "balloon" // 托盘气泡
	SourceCheck   = "check"   // 核对/仿真
)

// 链上固定环节名，顺序即调用顺序。
const (
	StepShow     = "show"     // 显示（可见性）
	StepRaise    = "raise"    // Z 序置顶
	StepActivate = "activate" // 系统前台激活请求
	StepVerify   = "verify"   // 前台回读核对
	StepAttend   = "attend"   // 失败兜底：任务栏闪烁
)

// Source 标识一次激活请求来自哪个入口。
type Source struct {
	Kind string `json:"kind"` // SourceMenu / SourceBalloon / SourceCheck
	ID   string `json:"id"`   // 菜单项 ID 或气泡编号
}

// StepRecord 是链上一个环节的执行记录。
type StepRecord struct {
	Name string `json:"name"`
	OK   bool   `json:"ok"`
	Err  string `json:"err,omitempty"`
	Note string `json:"note,omitempty"`
}

// Result 是一次完整激活链的结果，同时作为审计记录。
type Result struct {
	Source       Source       `json:"source"`
	Target       string       `json:"target"`
	Order        []string     `json:"order"`
	Steps        []StepRecord `json:"steps"`
	Foreground   string       `json:"foreground"`
	BroughtFront bool         `json:"broughtFront"`
	Flashed      bool         `json:"flashed"`
	StartedAt    time.Time    `json:"startedAt"`
	FinishedAt   time.Time    `json:"finishedAt"`
}

// Stack 是窗口栈能力，*window.Manager 天然实现（Show/Focus）。
type Stack interface {
	Show(id string) error
	Focus(id string) (string, error)
}

// OSPort 是窗口系统适配层。真实桌面实现把它接到平台 API：
//   - Electron：win.show()/win.moveTop()/win.focus()，失败 win.flashFrame(true)
//   - Windows：ShowWindow + BringWindowToTop + SetForegroundWindow，FlashWindowEx 兜底
//   - X11：map/XRaiseWindow + 发 _NET_ACTIVE_WINDOW 客户消息，XSetWMProtocols 提示
//   - Wayland：activate 由 compositor 策略决定，只能请求 + 发 attention 提示
//
// 骨架内用 MemoryOS 提供无 OS 依赖的确定性实现，测试与仿真可注入故障。
type OSPort interface {
	Activate(id string) error // 请求前台激活；被 WM 拒绝时返回 nil 但 Foreground 不变
	Foreground() string       // 回读当前前台窗口 ID
	Flash(id string)          // 任务栏/ dock 闪烁兜底
}

// Chain 是有序激活链，串行执行并保留审计日志。
type Chain struct {
	stack Stack
	os    OSPort
	now   func() time.Time

	mu   sync.Mutex
	runs []Result
}

// New 建激活链。
func New(stack Stack, os OSPort) *Chain {
	return &Chain{stack: stack, os: os, now: time.Now}
}

// Order 返回链上环节的固定顺序（拷贝，防止调用方改写）。
func Order() []string {
	return []string{StepShow, StepRaise, StepActivate, StepVerify, StepAttend}
}

// Run 对目标窗口执行完整激活链。
func (c *Chain) Run(target string, src Source) Result {
	return c.run(target, src, nil)
}

// run 执行链；skip 中的环节只记录为跳过（仅供消融核对使用）。
func (c *Chain) run(target string, src Source, skip map[string]bool) Result {
	c.mu.Lock()
	defer c.mu.Unlock()

	started := c.now()
	res := Result{
		Source:    src,
		Target:    target,
		Order:     Order(),
		StartedAt: started,
	}

	record := func(name string, ok bool, err error, note string) {
		r := StepRecord{Name: name, OK: ok, Note: note}
		if err != nil {
			r.Err = err.Error()
		}
		res.Steps = append(res.Steps, r)
	}

	skipped := func(name string) bool {
		if skip != nil && skip[name] {
			record(name, true, nil, "消融实验：本环节缺失")
			return true
		}
		return false
	}

	// 1) show：只保证窗口可见，不涉及层级与焦点。
	if !skipped(StepShow) {
		err := c.stack.Show(target)
		record(StepShow, err == nil, err, "")
	}

	// 2) raise：在应用窗口栈里置顶（等价 raise/moveTop/BringWindowToTop）。
	if !skipped(StepRaise) {
		_, err := c.stack.Focus(target)
		record(StepRaise, err == nil, err, "")
	}

	// 3) activate：向窗口管理器发起前台激活请求。这是旧气泡回调缺掉的关键一步。
	if !skipped(StepActivate) {
		err := c.os.Activate(target)
		record(StepActivate, err == nil, err, "")
	}

	// 4) verify：回读真实前台窗口，而不是假设请求成功。
	verified := false
	if !skipped(StepVerify) {
		res.Foreground = c.os.Foreground()
		res.BroughtFront = res.Foreground == target
		verified = true
		note := ""
		if !res.BroughtFront {
			note = "前台仍是 " + res.Foreground + "，激活未生效"
		}
		record(StepVerify, true, nil, note)
	}

	// 5) attend：核对失败才闪烁任务栏兜底；没有核对结果时不盲目闪烁。
	if !skipped(StepAttend) {
		if !verified {
			record(StepAttend, true, nil, "缺少核对结果，跳过兜底闪烁")
		} else if !res.BroughtFront {
			c.os.Flash(target)
			res.Flashed = true
			record(StepAttend, true, nil, "已请求任务栏闪烁兜底")
		} else {
			record(StepAttend, true, nil, "已前置，无需闪烁")
		}
	}

	res.FinishedAt = c.now()
	c.runs = append(c.runs, res)
	return res
}

// Runs 返回全部激活记录的拷贝（按时间顺序），供来源审计与核对。
func (c *Chain) Runs() []Result {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]Result, len(c.runs))
	copy(out, c.runs)
	return out
}

// Count 返回激活链执行次数。
func (c *Chain) Count() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.runs)
}

// MemoryOS 是 OSPort 的内存实现：维护"当前前台窗口"与闪烁计数，
// 默认激活放行；Deny/Fail 用于复现窗口管理器拒绝前台的环境。
type MemoryOS struct {
	mu            sync.Mutex
	foreground    string
	flashes       map[string]int
	activateCalls []string
	Deny          bool // 请求发出但 WM 不授予前台（焦点窃取防护）
	Fail          error
}

// NewMemoryOS 建一个默认放行的内存窗口系统。
func NewMemoryOS() *MemoryOS {
	return &MemoryOS{flashes: map[string]int{}}
}

// Activate 实现 OSPort。
func (o *MemoryOS) Activate(id string) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.activateCalls = append(o.activateCalls, id)
	if o.Fail != nil {
		return o.Fail
	}
	if o.Deny {
		// 真实 WM 的焦点窃取策略：请求被静默拒绝，只留任务栏注意力提示。
		return nil
	}
	o.foreground = id
	return nil
}

// Foreground 实现 OSPort。
func (o *MemoryOS) Foreground() string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.foreground
}

// Flash 实现 OSPort。
func (o *MemoryOS) Flash(id string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.flashes[id]++
}

// FlashCount 返回某窗口被闪烁兜底的次数。
func (o *MemoryOS) FlashCount(id string) int {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.flashes[id]
}

// ActivateCalls 返回激活请求的目标序列。
func (o *MemoryOS) ActivateCalls() []string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return append([]string(nil), o.activateCalls...)
}
