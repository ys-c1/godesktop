// Package autostart 管开机自启的“用户意图—系统实测状态”对账与提示边界。
//
// 设计立场：自启失败不得静默跳过。Manager.Status 是系统设置页（IPC 快照）与
// 托盘菜单的唯一状态源，勾选位与状态行都由同一次系统读取推导。Policy 把所有
// 事件归入两个集合：MustNotifySet（必须给出打断式回执的失败场景闭集）与集合外
// 场景（状态常驻可见、结果符合意图或同一 episode 已提示，只计数不打断）。
package autostart

import (
	"errors"
	"fmt"
	"sync"
	"time"

	"godesktop/internal/model"
)

// Scenario 是一次自启事件的成因类别，也是提示边界的最小判定单位。
type Scenario string

const (
	// —— 集合外：不弹打断式提示（常驻状态可读 / 结果符合意图 / 同一 episode 已回执）——

	ScnEnableOK         Scenario = "enable_ok"          // 显式开启，读回与意图一致
	ScnDisableOK        Scenario = "disable_ok"         // 显式关闭，读回与意图一致
	ScnIdempotent       Scenario = "idempotent"         // 目标态已成立的重复设置
	ScnTransientRetryOK Scenario = "transient_retry_ok" // 瞬时错误重试后成功
	ScnHealedDrift      Scenario = "healed_drift"       // 启动对账发现漂移并自动修复
	ScnAckedStable      Scenario = "acked_stable"       // 同一 episode 已提示/已知悉，状态未变
	ScnReadTransient    Scenario = "read_transient"     // 状态读取瞬时失败，当次重试恢复
	ScnRenderOnly       Scenario = "render_only"        // 菜单/设置渲染触发的只读，不是事件

	// —— 必须提示集合 M：意图与系统实测矛盾且首次出现，或显式动作最终无法生效 ——

	ScnEnableWriteFailed  Scenario = "enable_write_failed"  // M1 开启写入/落盘最终失败
	ScnDisableWriteFailed Scenario = "disable_write_failed" // M2 关闭删除最终失败
	ScnSystemDisabled     Scenario = "system_disabled"      // M3 系统设置/策略禁用启动项（题面一成五）
	ScnDriftUnrepaired    Scenario = "drift_unrepaired"     // M4 开机时启动项缺失且自动修复失败
	ScnStateUnknownSticky Scenario = "state_unknown_sticky" // M5 持续读不到系统状态，无法给出回执
	ScnBackendUnavailable Scenario = "backend_unavailable"  // M6 平台/环境无自启后端，请求无法落盘
)

// MustNotifySet 是必须提示的失败场景闭集。“划出集合”在代码里就是这张表：
// 不在表内的场景，Policy 一律不产生打断式通知。
var MustNotifySet = map[Scenario]bool{
	ScnEnableWriteFailed:  true,
	ScnDisableWriteFailed: true,
	ScnSystemDisabled:     true,
	ScnDriftUnrepaired:    true,
	ScnStateUnknownSticky: true,
	ScnBackendUnavailable: true,
}

// MustNotifyScenarios 按 M1..M6 顺序返回必须提示集合，供文档与测试核对闭集。
func MustNotifyScenarios() []Scenario {
	return []Scenario{
		ScnEnableWriteFailed,
		ScnDisableWriteFailed,
		ScnSystemDisabled,
		ScnDriftUnrepaired,
		ScnStateUnknownSticky,
		ScnBackendUnavailable,
	}
}

// MustNotify 报告场景是否属于必须提示集合。
func MustNotify(s Scenario) bool { return MustNotifySet[s] }

// Op 标识事件来自哪条路径。
type Op string

const (
	OpSet     Op = "set"     // 用户在设置页/托盘发起的显式切换
	OpObserve Op = "observe" // 启动/定时对账
)

// ErrUnsupported 表示当前平台或后端不具备自启能力。
var ErrUnsupported = errors.New("autostart: 没有可用的自启后端")

// TransientError 包装可重试的瞬时错误（锁竞争、EBUSY、临时 IO 抖动）。
type TransientError struct{ Err error }

func (e *TransientError) Error() string { return "autostart: 瞬时错误: " + e.Err.Error() }
func (e *TransientError) Unwrap() error { return e.Err }

// Transient 把一个错误标记为瞬时可重试。
func Transient(err error) error { return &TransientError{Err: err} }

// IsTransient 判断错误是否为瞬时错误。
func IsTransient(err error) bool {
	var t *TransientError
	return errors.As(err, &t)
}

// IsUnsupported 判断是否为后端能力缺失。
func IsUnsupported(err error) bool { return errors.Is(err, ErrUnsupported) }

// SystemState 是系统侧自启项的实测真相。与系统设置展示的是同一份数据
// （Linux XDG 下即 ~/.config/autostart/<app>.desktop 及其禁用键）。
type SystemState struct {
	ReadOK   bool   `json:"readOk"`   // 本次读取是否可信
	Entry    bool   `json:"entry"`    // 启动项是否存在
	Disabled bool   `json:"disabled"` // 是否被系统设置/策略标记禁用
	Source   string `json:"source"`   // 实测来源（文件路径/后端名），用于与系统设置逐项核对
	Detail   string `json:"detail"`   // 禁用依据，如 Hidden=true / X-GNOME-Autostart-enabled=false
}

// EffectiveOn 表示系统开机时是否真的会拉起本应用：
// 读得到、条目存在、且没有被禁用键/策略关掉。
func (s SystemState) EffectiveOn() bool { return s.ReadOK && s.Entry && !s.Disabled }

// Fingerprint 标识一个“未解决 episode”。只有状态成因变化才换指纹，
// 同一指纹的重复观测只回执一次。
func (s SystemState) Fingerprint(wanted bool, scn Scenario) string {
	return fmt.Sprintf("%s|w=%t|entry=%t|disabled=%t|src=%s", scn, wanted, s.Entry, s.Disabled, s.Source)
}

// Status 是暴露给所有 UI 的唯一状态快照：Wanted 是用户意图，System 是系统真相。
type Status struct {
	Wanted   bool        `json:"wanted"`   // 用户持久意图（设置开关/托盘勾选表达的请求）
	System   SystemState `json:"system"`   // 系统实测状态
	Known    bool        `json:"known"`    // 最近一次系统读取是否可信
	Scenario Scenario    `json:"scenario"` // 最近一次终结归类
	Updated  time.Time   `json:"updated"`  // 最近一次对账时间
}

// EffectiveOn 返回系统侧实际生效状态——托盘勾选位与设置页都必须读它，
// 而不是读本地“我曾经写成功过”的标记。
func (s Status) EffectiveOn() bool { return s.System.EffectiveOn() }

// Mismatch 报告用户意图与系统真相是否矛盾（静默跳过策略正是让这个矛盾不可见）。
func (s Status) Mismatch() bool { return s.Known && s.Wanted != s.EffectiveOn() }

// StatusLabel 生成托盘状态行/设置页状态文案，与勾选位同源于 Status。
func StatusLabel(s Status) string {
	switch {
	case !s.Known:
		return "自启状态：未知（系统状态读取失败）"
	case s.Wanted && s.System.Disabled:
		return "自启状态：已被系统设置禁用"
	case s.Wanted && !s.System.Entry:
		return "自启状态：启动项缺失"
	case s.Wanted && s.EffectiveOn():
		return "自启状态：已开启（系统启动项生效）"
	case !s.Wanted && s.EffectiveOn():
		return "自启状态：关闭未生效（启动项仍存在）"
	case !s.Wanted && s.System.Disabled:
		return "自启状态：已关闭（系统禁用项保留）"
	default:
		return "自启状态：已关闭"
	}
}

// 托盘菜单项 ID：勾选位 + 只读状态行。
const (
	ItemToggle = "autostart"       // 可勾选的“开机自动启动”
	ItemState  = "autostart-state" // 只读状态行，展示与系统设置一致的状态
)

// TrayItems 用同一个 Status 构造托盘菜单两项。勾选位读系统实测生效态，
// 状态行读同一快照的文案——设置页经 Snapshot/IPC 读的也是这个对象。
func TrayItems(s Status) []model.TrayItem {
	return []model.TrayItem{
		{ID: ItemToggle, Label: "开机自动启动", Enabled: true, Checked: s.EffectiveOn()},
		{ID: ItemState, Label: StatusLabel(s), Enabled: false, Checked: false},
	}
}

// Notification 是一条打断式回执（系统通知/Toast）。
type Notification struct {
	ID          string    `json:"id"`
	Scenario    Scenario  `json:"scenario"`
	Fingerprint string    `json:"fingerprint"`
	Title       string    `json:"title"`
	Body        string    `json:"body"`
	Action      string    `json:"action"` // retry | open_system_settings | none
	CreatedAt   time.Time `json:"createdAt"`
}

// Notifier 是通知投递通道（系统通知、Toast、测试收集器都实现它）。
type Notifier interface {
	Notify(Notification) error
}

// NopNotifier 丢弃所有通知。
type NopNotifier struct{}

func (NopNotifier) Notify(Notification) error { return nil }

// SliceNotifier 收集已投递通知，供测试与 demo 观察。
type SliceNotifier struct {
	mu   sync.Mutex
	Sent []Notification
	Err  error
}

// NewSliceNotifier 建一个空的收集型通知器。
func NewSliceNotifier() *SliceNotifier { return &SliceNotifier{} }

// Notify 实现 Notifier。
func (n *SliceNotifier) Notify(nt Notification) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.Err != nil {
		return n.Err
	}
	n.Sent = append(n.Sent, nt)
	return nil
}

// All 返回通知副本。
func (n *SliceNotifier) All() []Notification {
	n.mu.Lock()
	defer n.mu.Unlock()
	out := make([]Notification, len(n.Sent))
	copy(out, n.Sent)
	return out
}

// IntentStore 持久化用户的自启意图（重启后据此做漂移对账）。
type IntentStore interface {
	LoadWanted() (wanted bool, exists bool, err error)
	SaveWanted(wanted bool) error
}

// MemoryStore 是内存意图存储，默认无持久记录。
type MemoryStore struct {
	mu      sync.Mutex
	Wanted  bool
	Exists  bool
	SaveErr error
	LoadErr error
}

// NewMemoryStore 建一个空的内存存储。
func NewMemoryStore() *MemoryStore { return &MemoryStore{} }

// LoadWanted 实现 IntentStore。
func (s *MemoryStore) LoadWanted() (bool, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.LoadErr != nil {
		return false, false, s.LoadErr
	}
	return s.Wanted, s.Exists, nil
}

// SaveWanted 实现 IntentStore。
func (s *MemoryStore) SaveWanted(on bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.SaveErr != nil {
		return s.SaveErr
	}
	s.Wanted = on
	s.Exists = true
	return nil
}

// Backend 是系统自启机制的抽象：Apply 让系统侧贴合意图，Read 取回实测真相。
type Backend interface {
	Name() string
	Apply(wanted bool) error
	Read() (SystemState, error)
}

// Decision 是策略对一次归类事件的裁决。
type Decision struct {
	Notify       bool
	Scenario     Scenario
	Fingerprint  string
	Notification Notification
	Reason       string // 不提示/去重原因，供日志与测试
}

// Policy 实现提示边界与 episode 去重：每个指纹只产生一条打断式通知，
// 状态指纹变化（新 episode）后才允许再次提示。
type Policy struct {
	mu       sync.Mutex
	notified map[string]int
	acked    map[string]bool
	seq      int
}

// NewPolicy 建策略。
func NewPolicy() *Policy {
	return &Policy{notified: map[string]int{}, acked: map[string]bool{}}
}

// Decide 按闭集与去重规则裁决，并生成通知文案。
func (p *Policy) Decide(scn Scenario, wanted bool, sys SystemState, now time.Time) Decision {
	fp := sys.Fingerprint(wanted, scn)
	if !MustNotify(scn) {
		return Decision{Notify: false, Scenario: scn, Fingerprint: fp,
			Reason: "集合外场景：结果符合意图，或状态已由托盘/设置常驻可见"}
	}
	p.mu.Lock()
	count := p.notified[fp]
	p.notified[fp] = count + 1
	acked := p.acked[fp]
	p.seq++
	id := fmt.Sprintf("autostart-%d", p.seq)
	p.mu.Unlock()
	if count > 0 {
		return Decision{Notify: false, Scenario: scn, Fingerprint: fp,
			Reason: "同一 episode 已回执，状态未变不重复打断（用户仍可在托盘/设置读到同一状态）"}
	}
	nt := Notification{
		ID: id, Scenario: scn, Fingerprint: fp, CreatedAt: now,
	}
	nt.Title, nt.Body, nt.Action = copyFor(scn, sys)
	if acked {
		// 理论上 ack 过的指纹必已 notified；保留语义一致性。
		return Decision{Notify: false, Scenario: scn, Fingerprint: fp, Reason: "用户已知悉该 episode"}
	}
	return Decision{Notify: true, Scenario: scn, Fingerprint: fp, Notification: nt}
}

// Ack 记录用户对某 episode 的知悉（不改变去重表，仅用于上层状态）。
func (p *Policy) Ack(fingerprint string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.acked[fingerprint] = true
}

// Close 结束一个未解决 episode：矛盾已解除（状态回到意图一致）后调用，
// 清除该指纹的去重记录。这样同一禁用态日后再次出现时会被当作新 episode 回执，
// 而不是被“历史上提示过”永久抑制。
func (p *Policy) Close(fingerprint string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.notified, fingerprint)
	delete(p.acked, fingerprint)
}

// NotifiedCount 返回某指纹已裁决提示的次数（测试用）。
func (p *Policy) NotifiedCount(fingerprint string) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.notified[fingerprint]
}

func copyFor(scn Scenario, sys SystemState) (title, body, action string) {
	switch scn {
	case ScnEnableWriteFailed:
		return "开机自启未能开启",
			"写入系统启动项最终失败，你的开启意图没有生效；下次开机可能找不到本程序。可重试，或查看系统设置中的启动项。",
			"retry"
	case ScnDisableWriteFailed:
		return "开机自启未能关闭",
			"删除系统启动项最终失败，下次开机本程序仍可能自动启动。可重试关闭。",
			"retry"
	case ScnSystemDisabled:
		detail := sys.Detail
		if detail == "" {
			detail = sys.Source
		}
		return "开机自启被系统设置禁用",
			fmt.Sprintf("应用内意图为开启，但系统设置/策略中的启动项处于禁用状态（%s）。这正是“以为开了却没开”的来源：可前往系统设置开启，或在托盘菜单重试。", detail),
			"open_system_settings"
	case ScnDriftUnrepaired:
		return "开机自启项丢失且修复失败",
			"启动对账发现系统启动项缺失，自动重建未成功；若现在重启，本程序可能不会启动。请重试或手动在系统设置中添加。",
			"retry"
	case ScnStateUnknownSticky:
		return "无法读取系统自启状态",
			"多次读取系统启动项均失败，托盘与设置页展示的状态可能不是最新；请检查配置目录权限后重试。",
			"retry"
	case ScnBackendUnavailable:
		return "当前环境不支持开机自启",
			"没有可用的系统自启后端，开启/关闭请求无法落盘；托盘与设置会如实显示该状态。",
			"none"
	default:
		return "自启状态变化", "请查看托盘菜单或系统设置中的自启状态。", "none"
	}
}

// Classify 是纯函数分类器：按意图、路径、操作错误与实测状态把事件归入场景。
// 判定以“读回的系统真相”为准——原始写入报错但读回已一致时不算失败，
// 这是避免把瞬时/歧义错误误报成必须提示的关键。
func Classify(wanted bool, op Op, applyErr error, sys SystemState, readErr error, retryRecovered bool) Scenario {
	if IsUnsupported(applyErr) || IsUnsupported(readErr) {
		return ScnBackendUnavailable
	}
	if readErr != nil {
		return ScnStateUnknownSticky
	}
	if sys.EffectiveOn() == wanted {
		if retryRecovered {
			return ScnTransientRetryOK
		}
		if wanted {
			return ScnEnableOK
		}
		return ScnDisableOK
	}
	// 意图与实测矛盾。
	if wanted {
		switch {
		case !sys.Entry:
			// 启动对账路径下的缺失且修复失败 = M4；显式切换路径 = M1。
			if op == OpObserve {
				return ScnDriftUnrepaired
			}
			return ScnEnableWriteFailed
		case sys.Disabled:
			return ScnSystemDisabled
		default:
			return ScnEnableWriteFailed
		}
	}
	return ScnDisableWriteFailed
}

// Metrics 记录场景观测计数，让失败率不再与感知脱钩：所有场景（含集合外）都计数。
type Metrics struct {
	mu            sync.Mutex
	Counts        map[Scenario]int
	Notifications int
	NotifyErrors  int
}

func newMetrics() *Metrics { return &Metrics{Counts: map[Scenario]int{}} }

func (m *Metrics) inc(scn Scenario, n int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.Counts[scn] += n
}

func (m *Metrics) snapshot() map[Scenario]int {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make(map[Scenario]int, len(m.Counts))
	for k, v := range m.Counts {
		out[k] = v
	}
	return out
}

// Config 是 Manager 的依赖装配。
type Config struct {
	AppName       string
	Backend       Backend
	Store         IntentStore
	Notifier      Notifier
	Policy        *Policy
	Now           func() time.Time
	ApplyAttempts int // 瞬时写错误重试次数（含首次），默认 3
	ReadAttempts  int // 读错误重试次数（含首次），默认 3
}

// Manager 是自启状态的唯一事实源与对账/提示编排者。
// 所有 UI（设置页 IPC、托盘菜单）都通过 Snapshot/TrayItems 读它。
type Manager struct {
	cfg     Config
	policy  *Policy
	metrics *Metrics

	mu       sync.Mutex
	status   Status
	sent     []Notification
	activeFP string // 当前未解决必须提示 episode 的指纹；解除后 Close
}

// New 建管理器并载入持久意图。
func New(cfg Config) *Manager {
	if cfg.Policy == nil {
		cfg.Policy = NewPolicy()
	}
	if cfg.Notifier == nil {
		cfg.Notifier = NopNotifier{}
	}
	if cfg.Store == nil {
		cfg.Store = NewMemoryStore()
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.ApplyAttempts < 1 {
		cfg.ApplyAttempts = 3
	}
	if cfg.ReadAttempts < 1 {
		cfg.ReadAttempts = 3
	}
	m := &Manager{cfg: cfg, policy: cfg.Policy, metrics: newMetrics()}
	if wanted, ok, err := cfg.Store.LoadWanted(); err == nil && ok {
		m.status.Wanted = wanted
	}
	return m
}

// Snapshot 返回当前状态快照（设置页 DTO 的来源）。
func (m *Manager) Snapshot() Snapshot {
	m.mu.Lock()
	defer m.mu.Unlock()
	return Snapshot{
		Status:    m.status,
		Label:     StatusLabel(m.status),
		InMustSet: MustNotify(m.status.Scenario),
		Action:    actionFor(m.status.Scenario),
	}
}

// Snapshot 是暴露给设置页/IPC 的只读 DTO。
type Snapshot struct {
	Status
	Label     string `json:"label"`
	InMustSet bool   `json:"inMustSet"`
	Action    string `json:"action"`
}

func actionFor(scn Scenario) string {
	if MustNotify(scn) {
		_, _, a := copyFor(scn, SystemState{})
		return a
	}
	return "none"
}

// Metrics 返回场景计数副本。
func (m *Manager) Metrics() map[Scenario]int { return m.metrics.snapshot() }

// NotificationCount 返回已实际投递的通知数。
func (m *Manager) NotificationCount() int {
	m.metrics.mu.Lock()
	defer m.metrics.mu.Unlock()
	return m.metrics.Notifications
}

// Sent 返回已产生的通知副本。
func (m *Manager) Sent() []Notification {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]Notification, len(m.sent))
	copy(out, m.sent)
	return out
}

// Ack 转交用户知悉。
func (m *Manager) Ack(fingerprint string) { m.policy.Ack(fingerprint) }

// Policy 暴露策略（测试/高级装配用）。
func (m *Manager) Policy() *Policy { return m.policy }

// Refresh 只做一次系统真相读取并刷新缓存状态，不触发对账与通知。
// 打开托盘菜单/设置页前调用，保证读到的是与系统设置同源的最新状态。
func (m *Manager) Refresh() Status {
	m.mu.Lock()
	st, _ := m.readLocked()
	m.status.System = st
	m.status.Known = st.ReadOK
	m.status.Updated = m.cfg.Now()
	s := m.status
	m.mu.Unlock()
	return s
}

// Toggle 按“当前系统实测生效态”翻转请求：托盘勾选位的点击语义。
// 勾选位显示 false 时点击一定请求开启（覆盖“意图=开但被系统禁用”的修复场景）。
func (m *Manager) Toggle() Result {
	return m.SetWanted(!m.Snapshot().EffectiveOn())
}

// SetWanted 处理用户显式切换：持久意图 → 写入系统项（瞬时重试）→ 读回真相
// → 分类 → 按边界策略决定是否回执。
func (m *Manager) SetWanted(on bool) Result {
	m.mu.Lock()
	now := m.cfg.Now()
	wasSame := m.status.Wanted == on && m.status.EffectiveOn()
	m.status.Wanted = on

	persistErr := m.cfg.Store.SaveWanted(on)

	applyErr, recovered := m.applyLocked(on)
	sys, readErr := m.readLocked()
	m.status.System = sys
	m.status.Known = readErr == nil
	m.status.Updated = now

	scn := Classify(on, OpSet, applyErr, sys, readErr, recovered)
	if (scn == ScnEnableOK || scn == ScnDisableOK) && wasSame {
		scn = ScnIdempotent
	}
	m.status.Scenario = scn
	m.metrics.inc(scn, 1)

	dec := m.policy.Decide(scn, on, sys, now)
	m.trackEpisodeLocked(scn, dec.Fingerprint)
	res := Result{Status: m.status, Decision: dec, PersistErr: persistErr}
	var notes []Notification
	if dec.Notify {
		m.sent = append(m.sent, dec.Notification)
		m.metrics.incNotify()
		notes = append(notes, dec.Notification)
	}
	m.mu.Unlock()

	m.deliver(notes)
	return res
}

// Observe 是启动/定时对账：读取真相，对“条目缺失”类漂移尝试一次自愈，
// 对“系统显式禁用”不擅自改写（避免与用户在系统设置里的选择对抗），
// 然后按边界策略产出通知。返回本次新投递的通知。
func (m *Manager) Observe() []Notification {
	m.mu.Lock()
	now := m.cfg.Now()

	sys, readErr := m.readLocked()
	m.status.System = sys
	m.status.Known = readErr == nil
	m.status.Updated = now

	var scn Scenario
	var applyErr error
	recovered := false

	switch {
	case readErr != nil:
		scn = Classify(m.status.Wanted, OpObserve, nil, sys, readErr, false)
	case m.status.Wanted == sys.EffectiveOn():
		// 意图与真相一致，无需动作。
		if m.status.Wanted {
			scn = ScnEnableOK
		} else {
			scn = ScnDisableOK
		}
	case m.status.Wanted && sys.Disabled:
		// M3：系统设置/策略明确禁用。只回执 + 引导，不偷偷重写禁用键。
		scn = ScnSystemDisabled
	case m.status.Wanted && !sys.Entry:
		// M4 候选：启动项缺失，先尝试自愈重建。
		applyErr, recovered = m.applyLocked(true)
		sys2, rerr := m.readLocked()
		m.status.System = sys2
		m.status.Known = rerr == nil
		if rerr == nil && sys2.EffectiveOn() {
			scn = ScnHealedDrift
			m.metrics.inc(ScnHealedDrift, 1)
		} else {
			scn = Classify(true, OpObserve, applyErr, sys2, rerr, recovered)
		}
	default:
		// 意图为关但系统仍生效：尝试删除。
		applyErr, recovered = m.applyLocked(false)
		sys2, rerr := m.readLocked()
		m.status.System = sys2
		m.status.Known = rerr == nil
		scn = Classify(false, OpObserve, applyErr, sys2, rerr, recovered)
	}

	m.status.Scenario = scn
	if scn != ScnHealedDrift {
		m.metrics.inc(scn, 1)
	}
	dec := m.policy.Decide(scn, m.status.Wanted, m.status.System, now)
	m.trackEpisodeLocked(scn, dec.Fingerprint)

	var notes []Notification
	if dec.Notify {
		m.sent = append(m.sent, dec.Notification)
		m.metrics.incNotify()
		notes = append(notes, dec.Notification)
	}
	m.mu.Unlock()

	m.deliver(notes)
	return notes
}

// Result 是一次切换的完整结果。
type Result struct {
	Status     Status
	Decision   Decision
	PersistErr error // 本地意图存储失败（不影响系统侧分类，单独暴露）
}

func (m *Manager) deliver(notes []Notification) {
	for _, n := range notes {
		if err := m.cfg.Notifier.Notify(n); err != nil {
			m.metrics.incNotifyError()
		}
	}
}

// trackEpisodeLocked 维护当前未解决 episode：出现必须提示场景时登记指纹；
// 回到集合外（矛盾解除/成功/幂等/自愈）时关闭旧指纹，使复发能再次回执。
// 调用方须持有 m.mu。
func (m *Manager) trackEpisodeLocked(scn Scenario, fp string) {
	if MustNotify(scn) {
		m.activeFP = fp
		return
	}
	if m.activeFP != "" {
		m.policy.Close(m.activeFP)
		m.activeFP = ""
	}
}

// applyLocked 带瞬时重试；调用方须持有 m.mu（Backend 自身可有锁）。
func (m *Manager) applyLocked(on bool) (error, bool) {
	var err error
	recovered := false
	for attempt := 0; attempt < m.cfg.ApplyAttempts; attempt++ {
		err = m.cfg.Backend.Apply(on)
		if err == nil {
			if attempt > 0 {
				recovered = true
			}
			return nil, recovered
		}
		if !IsTransient(err) {
			return err, false
		}
	}
	return err, recovered
}

// readLocked 带瞬时重试，并把“重试后恢复”计入 ScnReadTransient 观测。
func (m *Manager) readLocked() (SystemState, error) {
	var lastErr error
	for attempt := 0; attempt < m.cfg.ReadAttempts; attempt++ {
		st, err := m.cfg.Backend.Read()
		if err == nil {
			if attempt > 0 {
				m.metrics.inc(ScnReadTransient, 1)
			}
			return st, nil
		}
		lastErr = err
		if !IsTransient(err) {
			return SystemState{ReadOK: false}, err
		}
	}
	return SystemState{ReadOK: false}, lastErr
}

func (m *Metrics) incNotify() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.Notifications++
}

func (m *Metrics) incNotifyError() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.NotifyErrors++
}
