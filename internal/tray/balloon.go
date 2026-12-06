package tray

import (
	"fmt"
	"sync"
	"time"
)

// Balloon 是一条托盘气泡（通知）。ID 是气泡编号，由 BalloonCenter
// 单调分配（B-0001 起），同一条气泡的所有点击事件都携带该编号。
type Balloon struct {
	ID      string    `json:"id"`
	Title   string    `json:"title"`
	Body    string    `json:"body"`
	Created time.Time `json:"created"`
}

// ClickEvent 是一次气泡点击的来源记录。无论是否被去重，每次点击都落日志，
// 用于"气泡点击记录来源气泡编号"的审计与核对。
type ClickEvent struct {
	BalloonID string    `json:"balloonId"`
	At        time.Time `json:"at"`
	// First 为 true 表示这是该气泡编号的首次点击，调用方应执行激活链；
	// false 表示同一条气泡的连点/重复事件，已被去重，不得再次激活。
	First bool `json:"first"`
}

// BalloonCenter 管理气泡发布、点击来源记录与"同一气泡只激活一次"的去重。
//
// 去重以气泡编号为键（而不是时间窗）：气泡编号全局唯一，同一条气泡被
// 连点两次、或平台重复投递同一点击事件，都只放行第一次。不同气泡编号
// 各自放行一次。气泡关闭（Dismiss）不清除已触发记录，迟到的重复点击
// 仍然被吞掉；需要再次激活请走托盘菜单项（同一条激活链，不受此闸门限制）。
type BalloonCenter struct {
	mu     sync.Mutex
	seq    int
	now    func() time.Time
	active map[string]Balloon
	fired  map[string]struct{} // 已放行过激活的气泡编号
	clicks []ClickEvent
}

// NewBalloonCenter 建气泡中心。
func NewBalloonCenter() *BalloonCenter {
	return &BalloonCenter{
		now:    time.Now,
		active: map[string]Balloon{},
		fired:  map[string]struct{}{},
	}
}

// Publish 发布一条气泡并分配唯一编号 B-0001、B-0002……
func (c *BalloonCenter) Publish(title, body string) Balloon {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.seq++
	b := Balloon{
		ID:      fmt.Sprintf("B-%04d", c.seq),
		Title:   title,
		Body:    body,
		Created: c.now(),
	}
	c.active[b.ID] = b
	return b
}

// Add 登记一条自带编号的气泡（测试或外部编号源使用）；编号重复报错。
func (c *BalloonCenter) Add(b Balloon) error {
	if b.ID == "" {
		return fmt.Errorf("气泡编号为空")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, exists := c.active[b.ID]; exists {
		return fmt.Errorf("气泡编号重复: %s", b.ID)
	}
	if _, fired := c.fired[b.ID]; fired {
		return fmt.Errorf("气泡编号已使用: %s", b.ID)
	}
	if b.Created.IsZero() {
		b.Created = c.now()
	}
	c.active[b.ID] = b
	return nil
}

// Click 记录一次气泡点击并判定是否放行。
// 返回的 ClickEvent.First 是唯一需要关心的判定：只有首次点击为 true。
func (c *BalloonCenter) Click(balloonID string) ClickEvent {
	c.mu.Lock()
	defer c.mu.Unlock()

	ev := ClickEvent{BalloonID: balloonID, At: c.now()}
	if _, known := c.active[balloonID]; !known {
		// 未知编号或气泡已关闭：仍记录来源，但绝不放行激活。
		c.clicks = append(c.clicks, ev)
		return ev
	}
	if _, done := c.fired[balloonID]; done {
		// 同一条气泡的连点：记录但去重。
		c.clicks = append(c.clicks, ev)
		return ev
	}
	c.fired[balloonID] = struct{}{}
	ev.First = true
	c.clicks = append(c.clicks, ev)
	return ev
}

// Dismiss 关闭并移除一条气泡；点击日志与去重记录保留。
func (c *BalloonCenter) Dismiss(balloonID string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.active, balloonID)
}

// Clicks 返回全部点击记录的拷贝（按到达顺序）。
func (c *BalloonCenter) Clicks() []ClickEvent {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]ClickEvent, len(c.clicks))
	copy(out, c.clicks)
	return out
}

// ClickCount 返回某气泡编号被点击（含重复）的次数。
func (c *BalloonCenter) ClickCount(balloonID string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	n := 0
	for _, ev := range c.clicks {
		if ev.BalloonID == balloonID {
			n++
		}
	}
	return n
}

// Activated 报告某气泡编号是否已经放行过激活。
func (c *BalloonCenter) Activated(balloonID string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	_, ok := c.fired[balloonID]
	return ok
}

// Active 返回当前未关闭的气泡（拷贝）。
func (c *BalloonCenter) Active() []Balloon {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]Balloon, 0, len(c.active))
	for _, b := range c.active {
		out = append(out, b)
	}
	return out
}
