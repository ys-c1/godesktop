package bandwidth

import (
	"fmt"
	"sync"
	"time"

	"godesktop/internal/model"
)

// State 是限速器当前状态。
type State int

const (
	// StateUnthrottled 无会议/直播占用，后台下载不设上限。
	StateUnthrottled State = iota
	// StateThrottled 识别到会议/直播，按上限区间内的最大值限速。
	StateThrottled
	// StateLifted 用户主动更新或临时解除，按链路满速下载。
	StateLifted
	// StatePaused 暂停下载（用户手动或策略自动），速率为 0。
	StatePaused
)

func (s State) String() string {
	switch s {
	case StateThrottled:
		return "限速"
	case StateLifted:
		return "临时解除"
	case StatePaused:
		return "暂停"
	default:
		return "不限速"
	}
}

// Request 是一次限速决策的输入。
type Request struct {
	Snapshot Snapshot

	// UserInitiated 表示本次下载由用户主动发起：不参与后台限速。
	UserInitiated bool

	// OverrideUntil 是临时解除的截止时间，零值表示没有解除。
	OverrideUntil time.Time

	// Paused 表示用户手动暂停了安装包下载。
	Paused bool
	// PauseReason 是暂停原因（可空）。
	PauseReason string

	Now time.Time
}

// Decision 是一次限速决策。
type Decision struct {
	State     State
	CapMbps   float64 // 当前上限；暂停时为 0
	CapMin    float64
	CapMax    float64
	Detection Result
	Reason    string
	// ExpiresAt 是临时解除的到期时间，零值表示无到期。
	ExpiresAt time.Time
}

func (d Decision) String() string {
	return fmt.Sprintf("%s cap=%.1f Mbps（区间 [%.1f,%.1f]）：%s",
		d.State, d.CapMbps, d.CapMin, d.CapMax, d.Reason)
}

// Decide 根据前台检测、用户意图与暂停状态给出下载上限。
//
// 优先级：
//  1. 用户手动暂停最优先，任何检测都不能把它自动恢复；
//  2. 用户主动更新或临时解除优先于自动限速——用户明确要求不拖慢；
//  3. 识别到会议/直播时按区间上沿限速；区间为空则自动暂停，等占用结束；
//  4. 没有前台占用时不设上限。
func Decide(plan *Plan, req Request) Decision {
	if plan == nil {
		plan = DerivePlan(Config{})
	}
	det := Detect(req.Snapshot)
	d := Decision{
		CapMin:    plan.CapMin,
		CapMax:    plan.CapMax,
		Detection: det,
	}

	if req.Paused {
		d.State = StatePaused
		d.CapMbps = 0
		d.Reason = req.PauseReason
		if d.Reason == "" {
			d.Reason = "用户手动暂停安装包下载，进度保留"
		}
		return d
	}

	if req.UserInitiated {
		d.State = StateLifted
		d.CapMbps = plan.Config.LinkMbps
		d.Reason = "用户主动更新，本次下载不参与后台限速"
		if det.Class != ClassNone {
			d.Reason += "（检测到" + det.Class.String() + "进程，按用户意图放行）"
		}
		return d
	}

	if !req.OverrideUntil.IsZero() && !req.Now.IsZero() && req.Now.Before(req.OverrideUntil) {
		d.State = StateLifted
		d.CapMbps = plan.Config.LinkMbps
		d.ExpiresAt = req.OverrideUntil
		d.Reason = "临时解除限速，到期或下载结束后恢复"
		return d
	}

	if det.Class == ClassNone {
		d.State = StateUnthrottled
		d.CapMbps = plan.Config.LinkMbps
		d.Reason = det.Reason
		return d
	}

	if !plan.Feasible {
		d.State = StatePaused
		d.CapMbps = 0
		d.Reason = "检测到" + det.Class.String() + "占用，且" + plan.Reason
		return d
	}

	d.State = StateThrottled
	d.CapMbps = plan.CapMax
	d.Reason = fmt.Sprintf("检测到%s占用（%s，%s），按区间上沿 %.1f Mbps 限速，预计 %s下完",
		det.Class, det.Process, det.Signal, plan.CapMax, humanDuration(plan.Upper.DownloadSec))
	return d
}

// Controller 持有用户的临时解除与手动暂停状态，重复调用 Decide 得到同一结论。
type Controller struct {
	mu       sync.Mutex
	plan     *Plan
	override time.Time
	oneShot  bool
	paused   bool
	pauseWhy string
}

// NewController 建限速控制器。
func NewController(plan *Plan) *Controller {
	if plan == nil {
		plan = DerivePlan(Config{})
	}
	return &Controller{plan: plan}
}

// OverrideFor 临时解除限速 d 时长；oneShot 为真表示只对本次下载生效，
// 下载结束后自动恢复限速。解除必须有到期时间，避免永久放开。
func (c *Controller) OverrideFor(now time.Time, d time.Duration, oneShot bool) error {
	if d <= 0 {
		return fmt.Errorf("临时解除时长必须为正: %w", model.ErrBadOption)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.override = now.Add(d)
	c.oneShot = oneShot
	return nil
}

// ClearOverride 提前结束临时解除，恢复按前台检测限速。
func (c *Controller) ClearOverride() {
	c.mu.Lock()
	c.override = time.Time{}
	c.oneShot = false
	c.mu.Unlock()
}

// OverrideRemaining 返回临时解除剩余时长；没有解除时返回 0。
func (c *Controller) OverrideRemaining(now time.Time) time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.override.IsZero() || !now.Before(c.override) {
		return 0
	}
	return c.override.Sub(now)
}

// Pause 手动暂停安装包下载；reason 为空时用默认文案。
func (c *Controller) Pause(reason string) {
	c.mu.Lock()
	c.paused = true
	c.pauseWhy = reason
	c.mu.Unlock()
}

// Resume 手动恢复下载；返回此前是否处于暂停，便于界面区分“暂停/继续”。
func (c *Controller) Resume() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	was := c.paused
	c.paused = false
	c.pauseWhy = ""
	return was
}

// Paused 报告当前是否被用户手动暂停。
func (c *Controller) Paused() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.paused
}

// Decide 用控制器持有的状态做一次限速决策。
func (c *Controller) Decide(snap Snapshot, userInitiated bool, now time.Time) Decision {
	c.mu.Lock()
	override := c.override
	paused, why := c.paused, c.pauseWhy
	c.mu.Unlock()

	req := Request{
		Snapshot:      snap,
		UserInitiated: userInitiated,
		OverrideUntil: override,
		Paused:        paused,
		PauseReason:   why,
		Now:           now,
	}
	d := Decide(c.plan, req)
	return d
}

// DownloadFinished 在本次下载结束时调用：一次性解除在此作废，回到自动限速。
func (c *Controller) DownloadFinished() {
	c.mu.Lock()
	if c.oneShot {
		c.oneShot = false
		c.override = time.Time{}
	}
	c.mu.Unlock()
}

// Plan 返回控制器使用的区间核算。
func (c *Controller) Plan() *Plan { return c.plan }
