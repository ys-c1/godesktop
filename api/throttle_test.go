package api

import (
	"testing"
	"time"
)

// 限速区间与两端差值从 api 入口可复算，和 internal/bandwidth 测试同一口径。
func TestThrottlePlanViaAPI(t *testing.T) {
	p := DeriveThrottlePlan(DefaultThrottleConfig())
	if !p.Feasible {
		t.Fatalf("默认配置应可行：%s", p.Reason)
	}
	if p.CapMin != 5.4 || p.CapMax != 15.5 {
		t.Fatalf("区间应为 [5.4,15.5]，实为 [%.1f,%.1f]", p.CapMin, p.CapMax)
	}
	d, sp, _, ev, ok := p.EndpointDiff()
	if !ok || d >= 0 || sp != 5.0 || ev != 2 {
		t.Fatalf("端点差值应为 -115.8s / +5pp / +2 次，实为 %.1f / %.2f / %d", d, sp, ev)
	}
}

// 会议进程被限速，用户主动更新与手动暂停按优先级生效。
func TestThrottleDecisionsViaAPI(t *testing.T) {
	p := DeriveThrottlePlan(DefaultThrottleConfig())
	ctrl := NewThrottleController(p)
	now := time.Unix(0, 0)
	meeting := ForegroundSnapshot{Processes: []ProcessInfo{
		{Name: "Zoom", Foreground: true, AudioActive: true},
	}}

	if d := ctrl.Decide(meeting, false, now); d.State != ThrottleThrottled || d.CapMbps != 15.5 {
		t.Fatalf("会议中应限速到 15.5：%+v", d)
	}
	if d := ctrl.Decide(meeting, true, now); d.State != ThrottleLifted {
		t.Fatalf("用户主动更新应解除限速：%+v", d)
	}

	job := NewThrottleJob(p.Config.PackageMB)
	job.Apply(ThrottleDecision{State: ThrottleThrottled, CapMbps: p.CapMax})
	job.Advance(30)
	done := job.DoneMB
	ctrl.Pause("开会中")
	job.Apply(ctrl.Decide(ForegroundSnapshot{}, true, now))
	if !job.Paused || job.Advance(120) != 0 || job.DoneMB != done {
		t.Fatalf("手动暂停应冻结进度且不被主动更新撤销：paused=%v done=%.2f", job.Paused, job.DoneMB)
	}
	if !ctrl.Resume() {
		t.Fatal("Resume 应返回此前暂停")
	}
}
