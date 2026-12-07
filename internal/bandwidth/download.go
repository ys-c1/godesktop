package bandwidth

import (
	"fmt"
	"math"
)

// Job 是一次安装包后台下载的进度与限速状态。
//
// 暂停会保留已完成字节，恢复后从断点继续，不会从头重下；下载上限由
// Controller 的决策写入，Job 只负责按上限推进进度。这样“用户开会时手动
// 停”与“识别到会议自动限速”共用同一条下载管线，不需要两套流程。
type Job struct {
	// TotalMB 是安装包总量（MB，十进制）。
	TotalMB float64
	// DoneMB 是已下载量（MB）。
	DoneMB float64

	// CapMbps 是当前生效的下载上限；0 表示暂停。
	CapMbps float64
	// Paused 表示当前是否停止推进（手动暂停或策略自动暂停）。
	Paused bool
	// State 是最近一次决策的状态，仅用于展示。
	State State
	// Reason 是最近一次决策/暂停的原因，仅用于展示。
	Reason string
}

// NewJob 建一个安装包下载任务。
func NewJob(totalMB float64) *Job {
	return &Job{TotalMB: totalMB}
}

// Apply 把一次限速决策写进下载任务：上限、暂停位与展示状态一并更新。
func (j *Job) Apply(d Decision) {
	j.CapMbps = d.CapMbps
	j.Paused = d.State == StatePaused
	j.State = d.State
	j.Reason = d.Reason
}

// Pause 手动停止推进，保留已完成进度。
func (j *Job) Pause(reason string) {
	j.Paused = true
	j.CapMbps = 0
	j.State = StatePaused
	if reason == "" {
		reason = "用户手动暂停安装包下载，进度保留"
	}
	j.Reason = reason
}

// Resume 从断点继续；返回恢复前是否处于暂停。
func (j *Job) Resume() bool {
	was := j.Paused
	j.Paused = false
	return was
}

// Completed 报告是否已下完。
func (j *Job) Completed() bool {
	return j.DoneMB >= j.TotalMB-1e-9
}

// RemainingMB 是尚未下载的量。
func (j *Job) RemainingMB() float64 {
	left := j.TotalMB - j.DoneMB
	if left < 0 {
		return 0
	}
	return left
}

// ProgressPct 是完成百分比（0..100）。
func (j *Job) ProgressPct() float64 {
	if j.TotalMB <= 0 {
		return 100
	}
	p := j.DoneMB / j.TotalMB * 100
	if p > 100 {
		p = 100
	}
	return p
}

// Advance 推进 dtSec 秒的下载，返回本次完成的 MB。
//
// 暂停或上限为 0 时不推进；上限生效时按 cap 计算，最多补满剩余量。
func (j *Job) Advance(dtSec float64) float64 {
	if dtSec <= 0 || j.Paused || j.CapMbps <= 0 || j.Completed() {
		return 0
	}
	got := j.CapMbps * dtSec / 8
	if left := j.RemainingMB(); got > left {
		got = left
	}
	j.DoneMB += got
	return got
}

// ETA 返回在当前上限下下完剩余量所需秒数；暂停或已完成时为 0/Inf。
func (j *Job) ETA() float64 {
	if j.Completed() {
		return 0
	}
	if j.Paused || j.CapMbps <= 0 {
		return math.Inf(1)
	}
	return j.RemainingMB() * 8 / j.CapMbps
}

// Summary 输出一行下载状态，供演示与日志核对。
func (j *Job) Summary() string {
	state := "下载中"
	switch {
	case j.Completed():
		state = "已完成"
	case j.Paused:
		state = "已暂停"
	}
	return fmt.Sprintf("%s %.1f%%（%.1f/%.1f MB），上限 %.1f Mbps，剩余 %s",
		state, j.ProgressPct(), j.DoneMB, j.TotalMB, j.CapMbps, humanDuration(j.ETA()))
}
