// Package narration 协调屏幕阅读器在布局动画期间的行为：
//
//  1. 布局动画开始时，按场景策略暂停朗读（强制场景见 ScenarioRules）；
//  2. 动画结束、布局提交后，发出带“新行列”的布局变化通知；
//  3. 丢弃旧队列断点，按当前（动画后）布局重新计算行优先朗读顺序；
//  4. 按恢复锚点从新顺序的对应位置继续，而不是接着旧下标往下念。
//
// 时间由调用方以毫秒显式传入（事件驱动），Speech 与 Speaker 是接真实
// TTS / 平台辅助技术的唯一接缝；本包只实现可测试的策略与状态机。
package narration

import (
	"fmt"
	"strings"
	"time"

	"godesktop/internal/layout"
	"godesktop/internal/model"
)

// Mode 决定阅读器的工作模式，用于两版对照实验与线上策略切换。
type Mode string

const (
	// ModePolicy 是交付方案：暂停 + 带位置通知 + 按新布局重排恢复。
	ModePolicy Mode = "policy"
	// ModeLegacy 是故障基线：不暂停、不通知、始终沿用旧顺序与旧位置。
	ModeLegacy Mode = "legacy"
	// ModeNotifyOnly 是对照臂：只在布局提交时发位置通知，不暂停、不重排。
	ModeNotifyOnly Mode = "notify-only"
)

// Scenario 是触发布局变化的场景标识。
type Scenario string

const (
	ScenarioExpandCollapse Scenario = "expand-collapse"  // 展开/折叠动画
	ScenarioDropMain       Scenario = "drop-main"        // 主窗口投放后重排
	ScenarioDropTray       Scenario = "drop-tray"        // 托盘投放目标（共用判定）后重排
	ScenarioResizeReflow   Scenario = "resize-reflow"    // 尺寸变化导致换行重排
	ScenarioSortFilter     Scenario = "sort-filter"      // 排序/筛选/搜索重排
	ScenarioModal          Scenario = "modal-open-close" // 模态/对话框开关
	ScenarioVirtualRecycle Scenario = "virtual-recycle"  // 虚拟列表回收后提交
	ScenarioTrayMenu       Scenario = "tray-menu"        // 托盘菜单展开
	ScenarioHover          Scenario = "hover-highlight"  // 悬停高亮（无行列变化）
	ScenarioValueTick      Scenario = "value-tick"       // 同格文本更新（进度/计数）
	ScenarioOpacity        Scenario = "opacity-only"     // 淡入淡出/位移不影响文档流
	ScenarioGeneric        Scenario = "generic"          // 未归类布局事件
)

// AnnounceScope 控制布局通知携带位置的详略。
type AnnounceScope string

const (
	ScopeSummary AnnounceScope = "summary" // 只报数量（端点：无新行列，不满足通知契约）
	ScopeMoved   AnnounceScope = "moved"   // 逐项报移动控件的新行列（默认）
	ScopeAll     AnnounceScope = "all"     // 按新顺序全量播报所有控件行列（端点：最长）
)

// ResumeAnchor 决定重排后从新顺序的哪个位置继续。三者都先按当前布局重建顺序，
// 区别只是起点；不存在“沿用旧断点下标”。
type ResumeAnchor string

const (
	AnchorTrigger   ResumeAnchor = "trigger"    // 从触发控件在新布局中的位置开始
	AnchorLastHeard ResumeAnchor = "last-heard" // 从被打断/正在读的控件按新位置定位
	AnchorRestart   ResumeAnchor = "restart"    // 整组从新顺序第 1 项重读
)

// Config 是朗读协调策略的全部可调取值。Validate 给出可行区间，
// 报告 docs/accessibility-layout-policy.md 中列出每个取值两端的牺牲。
type Config struct {
	// Mode 工作模式，默认 policy。
	Mode Mode
	// SettleMS：最后一次布局提交后再等待多少毫秒才发通知/恢复，用于合并尾帧。
	// 可行取值 0..1000；扫描点 0/80/120/200/300/500；默认 120。
	SettleMS int
	// MinAnimMS：非强制场景中，动画时长小于该值则不暂停。可行 0..2000；默认 120。
	MinAnimMS int
	// MinMovedCells：非强制场景中，移动单元格数少于该值则不暂停。可行 1..64；默认 2。
	MinMovedCells int
	// Announce 通知详略，三选一；默认 ScopeMoved。
	Announce AnnounceScope
	// MaxDetailItems：ScopeMoved 时逐项展开的移动项上限，可行 1..20；默认 5。
	MaxDetailItems int
	// Resume 恢复锚点，三选一；默认 AnchorLastHeard。
	Resume ResumeAnchor
	// InterruptCurrent：暂停瞬间是否立即打断正在朗读的句子；默认 true。
	InterruptCurrent bool
	// BaseSpeechMS / SpeechCharMS 是延迟核对用的朗读时长模型：
	// 一条文案时长 ≈ BaseSpeechMS + SpeechCharMS*字符数。
	BaseSpeechMS int
	SpeechCharMS int
}

// DefaultConfig 返回推荐取值：强制场景全暂停、移动项带行列逐项通知、
// 打断当前句、按被打断项在新布局中的位置恢复、120ms 稳定去抖。
func DefaultConfig() Config {
	return Config{
		Mode:             ModePolicy,
		SettleMS:         120,
		MinAnimMS:        120,
		MinMovedCells:    2,
		Announce:         ScopeMoved,
		MaxDetailItems:   5,
		Resume:           AnchorLastHeard,
		InterruptCurrent: true,
		BaseSpeechMS:     200,
		SpeechCharMS:     100,
	}
}

// Validate 校验所有取值是否在可行范围内。
func (c Config) Validate() error {
	switch c.Mode {
	case ModePolicy, ModeLegacy, ModeNotifyOnly:
	default:
		return fmt.Errorf("%w: 未知 Mode %q", model.ErrBadOption, c.Mode)
	}
	if c.SettleMS < 0 || c.SettleMS > 1000 {
		return fmt.Errorf("%w: SettleMS 可行区间 [0,1000]，实为 %d", model.ErrBadOption, c.SettleMS)
	}
	if c.MinAnimMS < 0 || c.MinAnimMS > 2000 {
		return fmt.Errorf("%w: MinAnimMS 可行区间 [0,2000]，实为 %d", model.ErrBadOption, c.MinAnimMS)
	}
	if c.MinMovedCells < 1 || c.MinMovedCells > 64 {
		return fmt.Errorf("%w: MinMovedCells 可行区间 [1,64]，实为 %d", model.ErrBadOption, c.MinMovedCells)
	}
	switch c.Announce {
	case ScopeSummary, ScopeMoved, ScopeAll:
	default:
		return fmt.Errorf("%w: 未知 Announce %q", model.ErrBadOption, c.Announce)
	}
	if c.MaxDetailItems < 1 || c.MaxDetailItems > 20 {
		return fmt.Errorf("%w: MaxDetailItems 可行区间 [1,20]，实为 %d", model.ErrBadOption, c.MaxDetailItems)
	}
	switch c.Resume {
	case AnchorTrigger, AnchorLastHeard, AnchorRestart:
	default:
		return fmt.Errorf("%w: 未知 ResumeAnchor %q", model.ErrBadOption, c.Resume)
	}
	if c.BaseSpeechMS < 0 || c.BaseSpeechMS > 2000 {
		return fmt.Errorf("%w: BaseSpeechMS 可行区间 [0,2000]", model.ErrBadOption)
	}
	if c.SpeechCharMS < 20 || c.SpeechCharMS > 400 {
		return fmt.Errorf("%w: SpeechCharMS 可行区间 [20,400]", model.ErrBadOption)
	}
	return nil
}

// SpeechDuration 按字符数估算一条朗读文案的时长，供延迟核对（虚拟时钟）使用。
func (c Config) SpeechDuration(text string) time.Duration {
	return time.Duration(c.BaseSpeechMS+c.SpeechCharMS*len([]rune(text))) * time.Millisecond
}

// ScenarioRule 描述一个场景的暂停/通知策略。
type ScenarioRule struct {
	Kind             Scenario
	Label            string
	MustPause        bool // 是否必须暂停朗读（产品硬性规则，不受阈值参数影响）
	PositionedNotice bool // 通知是否必须携带新行列
	Why              string
}

// ScenarioRules 是“必须暂停朗读的场景”总表。
// 前 8 行是必须暂停的布局重排场景；后 3 行是明确不暂停、改用轻量 live region 的场景。
func ScenarioRules() []ScenarioRule {
	return []ScenarioRule{
		{ScenarioExpandCollapse, "展开/折叠动画", true, true,
			"展开后单元格增删、行列重排，旧朗读顺序与动画后布局必然错位（题给基线错读率 44%）"},
		{ScenarioDropMain, "主窗口投放后重排", true, true,
			"投放接受后列表插入/排序，朗读队列指向旧下标；投放判定与托盘共用 dropzone.Registry"},
		{ScenarioDropTray, "托盘投放目标投放后重排", true, true,
			"托盘投放与主窗口共用同一套判定与同一重排流程，策略不得分叉"},
		{ScenarioResizeReflow, "窗口/面板尺寸变化换行", true, true,
			"换行使同一控件行号变化，位置描述立即失效"},
		{ScenarioSortFilter, "排序/筛选/搜索", true, true,
			"行优先顺序整体置换，旧顺序读到的位置与视觉顺序不一致"},
		{ScenarioModal, "模态/对话框开关", true, true,
			"焦点与朗读上下文切换到新布局，旧队列继续念会把背景页位置念给用户"},
		{ScenarioVirtualRecycle, "虚拟列表回收提交", true, true,
			"节点被复用，ID 与行列的对应关系变化，必须以提交后的布局为准"},
		{ScenarioTrayMenu, "托盘菜单展开", true, true,
			"菜单本身是新的行列布局，展开动画期间顺序不稳定"},
		{ScenarioHover, "悬停高亮/焦点框", false, false,
			"只改视觉样式，行列与顺序不变；用轻量状态通知即可，不打断队列"},
		{ScenarioValueTick, "进度/计数/状态文本更新", false, false,
			"同一单元格内文本变化，走 live region 增量播报，不产生位置错配"},
		{ScenarioOpacity, "淡入淡出/纯位移", false, false,
			"不参与文档流、行列不变；动画不改变朗读坐标"},
	}
}

// RuleFor 查场景规则；未登记场景返回 false，由阈值策略兜底。
func RuleFor(k Scenario) (ScenarioRule, bool) {
	for _, r := range ScenarioRules() {
		if r.Kind == k {
			return r, true
		}
	}
	return ScenarioRule{}, false
}

// MandatoryScenarios 返回所有必须暂停的场景（测试与报告共用同一份事实）。
func MandatoryScenarios() []Scenario {
	var out []Scenario
	for _, r := range ScenarioRules() {
		if r.MustPause {
			out = append(out, r.Kind)
		}
	}
	return out
}

// Decision 是一次布局事件的暂停判定结果。
type Decision struct {
	Pause  bool
	Reason string
	Rule   ScenarioRule
}

// Decide 按场景表 + 阈值参数判定是否暂停。
// 强制场景一律暂停，阈值只作用于未登记的 Generic 等兜底事件。
func (c Config) Decide(kind Scenario, animMS int, ch *layout.Change) Decision {
	if c.Mode == ModeLegacy {
		return Decision{Pause: false, Reason: "legacy 基线：不暂停"}
	}
	if c.Mode == ModeNotifyOnly {
		// 对照臂：通知照发，但朗读不暂停、不重排。
		return Decision{Pause: false, Reason: "notify-only 对照：只通知不暂停"}
	}
	if rule, ok := RuleFor(kind); ok {
		if rule.MustPause {
			return Decision{Pause: true, Reason: string(kind), Rule: rule}
		}
		return Decision{Pause: false, Reason: "场景" + string(kind) + "无行列变化，不暂停", Rule: rule}
	}
	// 未登记场景：用时长与移动规模阈值兜底。
	if ch == nil || ch.Severity() == layout.SeverityNone {
		return Decision{Pause: false, Reason: "无布局差异"}
	}
	if animMS < c.MinAnimMS {
		return Decision{Pause: false, Reason: fmt.Sprintf("动画 %dms 短于 MinAnimMS=%d", animMS, c.MinAnimMS)}
	}
	if n := ch.MovedCount(); n < c.MinMovedCells {
		return Decision{Pause: false, Reason: fmt.Sprintf("移动 %d 项少于 MinMovedCells=%d", n, c.MinMovedCells)}
	}
	return Decision{Pause: true, Reason: "generic 阈值命中"}
}

// PositionedNotice 报告给定通知范围是否包含新行列信息。
func (c Config) PositionedNotice() bool { return c.Announce != ScopeSummary }

// SpeakText 是控件的朗读文案：标签 + 当前布局中的行列。
func SpeakText(label, id string, p layout.Position) string {
	name := strings.TrimSpace(label)
	if name == "" {
		name = id
	}
	if !p.Valid() {
		return name
	}
	return name + "，" + p.String()
}
