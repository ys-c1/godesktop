package wake

import "time"

// Clock 是双时间源抽象：Wall 是真实时间（休眠也前进），
// Mono 是单调时间（Linux CLOCK_MONOTONIC，休眠冻结；Go 运行时定时器基于它）。
//
// 生产实现 SystemClock 用 time.Now() 的墙钟读数与进程内单调锚点；
// 仿真用 VirtualClock 做确定性推进。
type Clock interface {
	WallNanos() int64
	MonoNanos() int64
}

// SystemClock 是真实时钟适配器。
//
// Go 的 time.Time 同时携带墙钟与单调读数，但没有导出“原始单调纳秒”。
// 这里以进程启动时的 time.Now 为单调锚点：time.Since(anchor) 走单调时钟，
// 休眠期间不增长；WallNanos 用 UnixNano() 墙钟读数，休眠期间正常增长。
type SystemClock struct {
	anchor time.Time
}

// NewSystemClock 建真实时钟。
func NewSystemClock() *SystemClock { return &SystemClock{anchor: time.Now()} }

// WallNanos 返回当前墙钟 Unix 纳秒。
func (c *SystemClock) WallNanos() int64 { return time.Now().UnixNano() }

// MonoNanos 返回相对进程锚点的单调纳秒（休眠冻结）。
func (c *SystemClock) MonoNanos() int64 { return int64(time.Since(c.anchor)) }

// VirtualClock 是确定性双时钟：初始 wall=mono=0。
// 正常运行时两个坐标一起前进；Suspend 只推进墙钟，模拟合盖休眠。
type VirtualClock struct {
	wall int64
	mono int64
}

// NewVirtualClock 建从零开始的虚拟时钟。
func NewVirtualClock() *VirtualClock { return &VirtualClock{} }

// WallNanos 返回虚拟墙钟纳秒。
func (c *VirtualClock) WallNanos() int64 { return c.wall }

// MonoNanos 返回虚拟单调纳秒。
func (c *VirtualClock) MonoNanos() int64 { return c.mono }

// AdvanceRunning 推进一段正常运行时间（双时钟同步前进）。
func (c *VirtualClock) AdvanceRunning(d time.Duration) {
	n := int64(d)
	c.wall += n
	c.mono += n
}

// Suspend 模拟休眠 d：墙钟前进、单调冻结，返回本次缺口 d。
func (c *VirtualClock) Suspend(d time.Duration) time.Duration {
	c.wall += int64(d)
	return d
}

// Set 直接设定两个坐标（测试用）。
func (c *VirtualClock) Set(wall, mono int64) { c.wall, c.mono = wall, mono }

// Gap 计算两次观测之间的时间缺口：
//
//	gap = (wallNow-wallPrev) − (monoNow-monoPrev)
//
// 正常运行时 gap≈0（调度噪声在注入模型里为 0）；
// 经历休眠后 gap≈休眠时长。这是“时间跳变”的可观测定义。
func Gap(wallPrev, monoPrev, wallNow, monoNow int64) int64 {
	return (wallNow - wallPrev) - (monoNow - monoPrev)
}
