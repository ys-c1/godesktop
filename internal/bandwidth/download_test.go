package bandwidth

import (
	"math"
	"testing"
	"time"
)

func TestJobPauseResumeKeepsProgress(t *testing.T) {
	j := NewJob(120)
	j.Apply(Decision{State: StateThrottled, CapMbps: 15.5})

	// 15.5 Mbps 跑 60 秒 = 15.5*60/8 = 116.25 MB。
	got := j.Advance(60)
	if !approx(got, 116.25, 1e-9) {
		t.Fatalf("60 秒应下 116.25 MB，实为 %.2f", got)
	}
	if !approx(j.ProgressPct(), 116.25/120*100, 1e-9) {
		t.Fatalf("进度应约 96.9%%，实为 %.2f", j.ProgressPct())
	}

	// 用户手动暂停：进度冻结，不再推进。
	before := j.DoneMB
	j.Pause("开会")
	if j.Advance(600) != 0 {
		t.Fatal("暂停期间不应推进")
	}
	if !approx(j.DoneMB, before, 1e-9) {
		t.Fatal("暂停不应丢失已完成进度")
	}
	if !math.IsInf(j.ETA(), 1) {
		t.Fatalf("暂停时 ETA 应为 Inf，实为 %.1f", j.ETA())
	}

	// 从断点恢复，只补剩余 3.75 MB。
	if !j.Resume() {
		t.Fatal("Resume 应返回此前处于暂停")
	}
	j.Apply(Decision{State: StateThrottled, CapMbps: 15.5})
	got = j.Advance(60)
	if !approx(got, 3.75, 1e-9) {
		t.Fatalf("恢复后应只补 3.75 MB，实为 %.2f", got)
	}
	if !j.Completed() {
		t.Fatal("补满后应完成")
	}
}

func TestJobPausedNeverAdvancesEvenIfCapSet(t *testing.T) {
	j := NewJob(10)
	j.Pause("")
	if j.Advance(100) != 0 {
		t.Fatal("暂停位应压过任何上限")
	}
	// Apply 一条暂停决策同样冻结。
	j.Apply(Decision{State: StatePaused, CapMbps: 0})
	if j.Advance(100) != 0 {
		t.Fatal("暂停决策下不应推进")
	}
	if !contains(j.Summary(), "已暂停") {
		t.Fatalf("摘要应显示已暂停：%s", j.Summary())
	}
}

// 会议期间限速 + 自动暂停一条完整时间线：先限速下完，无需暂停。
func TestTimelineThrottledFinishes(t *testing.T) {
	p := DerivePlan(DefaultConfig())
	c := NewController(p)
	j := NewJob(p.Config.PackageMB)
	now := time.Unix(0, 0)

	// 会议开始前：无占用，满速推进。
	d := c.Decide(Snapshot{}, false, now)
	j.Apply(d)
	j.Advance(10) // 20 Mbps * 10s / 8 = 25 MB

	// 会议开始：限速到上沿，继续推进，直到完成。
	d = c.Decide(meetingSnapshot(), false, now.Add(10*time.Second))
	if d.State != StateThrottled {
		t.Fatalf("会议中应限速：%+v", d)
	}
	j.Apply(d)
	elapsed := 0.0
	for !j.Completed() && elapsed < 200 {
		j.Advance(1)
		elapsed++
	}
	if !j.Completed() {
		t.Fatalf("限速下仍应下完，剩 %.2f MB", j.RemainingMB())
	}
	if j.ProgressPct() != 100 {
		t.Fatalf("应为 100%%，实为 %.2f", j.ProgressPct())
	}
}

// 极限：时限内不可行（区间为空）时自动暂停，进度冻结；会议结束后恢复。
func TestTimelineAutoPauseWhenInfeasible(t *testing.T) {
	plan := DerivePlan(Config{DeadlineSec: 60})
	c := NewController(plan)
	j := NewJob(plan.Config.PackageMB)
	now := time.Unix(0, 0)

	d := c.Decide(meetingSnapshot(), false, now)
	if d.State != StatePaused {
		t.Fatalf("区间为空时会议中应自动暂停：%+v", d)
	}
	j.Apply(d)
	j.Advance(1)
	if j.DoneMB != 0 {
		t.Fatal("自动暂停时不应推进")
	}

	// 会议结束：无占用，恢复满速。
	d = c.Decide(Snapshot{}, false, now.Add(time.Minute))
	j.Apply(d)
	if j.Paused {
		t.Fatal("占用结束后应恢复")
	}
	if got := j.Advance(60); got <= 0 {
		t.Fatal("恢复后应推进")
	}
}
