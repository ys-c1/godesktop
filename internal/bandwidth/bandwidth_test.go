package bandwidth

import (
	"math"
	"strings"
	"testing"
	"time"
)

func approx(a, b, tol float64) bool { return math.Abs(a-b) <= tol }

// 区间端点由“时限下沿 + 卡顿预算上沿”夹出：下沿 5.4 Mbps 恰好让 120MB
// 包在 180s 内下完，上沿 15.5 Mbps 恰好把卡顿压到 5%（锚点 20% 的四分之一）。
func TestPlanEndpointsPinned(t *testing.T) {
	p := DerivePlan(DefaultConfig())
	if !p.Feasible {
		t.Fatalf("默认配置应可行：%s", p.Reason)
	}
	if !approx(p.CapMin, 5.4, 1e-9) || !approx(p.CapMax, 15.5, 1e-9) {
		t.Fatalf("区间应为 [5.4,15.5]，实为 [%.1f,%.1f]", p.CapMin, p.CapMax)
	}
	if !approx(p.StutterBudgetPct, 5.0, 1e-9) {
		t.Fatalf("卡顿预算应为 5%%，实为 %.2f", p.StutterBudgetPct)
	}
	if !approx(p.NeedSpareMbps, 4.5, 1e-9) {
		t.Fatalf("上沿需留媒体 4.5 Mbps，实为 %.2f", p.NeedSpareMbps)
	}
	if !approx(p.ZeroStutterCap, 14.0, 1e-9) {
		t.Fatalf("零卡顿上限应为 14.0 Mbps，实为 %.2f", p.ZeroStutterCap)
	}
}

// 区间下沿必须刚好达到时限，上沿必须刚好达到卡顿预算；再高一点就越预算。
func TestEndpointConstraints(t *testing.T) {
	p := DerivePlan(DefaultConfig())
	if !p.Lower.MeetsDeadline {
		t.Fatalf("下沿 %.1f Mbps 未达时限，耗时 %.1f s", p.Lower.CapMbps, p.Lower.DownloadSec)
	}
	// 上沿是按 0.1 Mbps 向下取整的：再加 0.1 Mbps 就会越过预算，
	// 说明上沿确实是预算约束下的最大可行上限。
	c := p.Config
	if got := c.StutterPct(p.CapMax + 0.1); got <= c.StutterBudgetPct()+1e-9 {
		t.Fatalf("上沿 +0.1 Mbps 后卡顿 %.2f%% 仍未超预算，上沿不是紧的上界", got)
	}
	if p.Upper.DownloadSec > float64(p.Config.DeadlineSec) {
		t.Fatalf("上沿耗时不应超过时限：%.1f", p.Upper.DownloadSec)
	}
	// 下沿再降 0.1 Mbps 就会超时。
	if c.DownloadSec(capMinLess(p.CapMin)) <= float64(c.DeadlineSec) {
		t.Fatalf("下沿减 0.1 Mbps 后仍达标，说明下沿不是最小可行速率")
	}
}

func capMinLess(x float64) float64 { return x - 0.1 }

// 两端差值核对：上沿更快，但卡顿更多；不限速最快，卡顿回到 20% 锚点。
func TestEndpointDiffs(t *testing.T) {
	p := DerivePlan(DefaultConfig())

	if !approx(p.Lower.StutterPct, 0, 1e-9) || p.Lower.StutterEvts != 0 {
		t.Fatalf("下沿留出 14.6 Mbps，卡顿应为 0：%.2f%% %d 次", p.Lower.StutterPct, p.Lower.StutterEvts)
	}
	if !approx(p.Upper.StutterPct, 5, 1e-9) {
		t.Fatalf("上沿卡顿应恰为 5%%，实为 %.2f", p.Upper.StutterPct)
	}
	if !approx(p.Unlimited.StutterPct, 20, 1e-9) {
		t.Fatalf("不限速应回到事故锚点 20%%，实为 %.2f", p.Unlimited.StutterPct)
	}

	// 下载耗时：120MB * 8 = 960 Mbit。
	wantLower := 960.0 / 5.4
	wantUpper := 960.0 / 15.5
	wantUnlimit := 960.0 / 20.0
	if !approx(p.Lower.DownloadSec, wantLower, 1e-6) {
		t.Fatalf("下沿耗时应为 %.1f s，实为 %.1f", wantLower, p.Lower.DownloadSec)
	}
	if !approx(p.Upper.DownloadSec, wantUpper, 1e-6) {
		t.Fatalf("上沿耗时应为 %.1f s，实为 %.1f", wantUpper, p.Upper.DownloadSec)
	}

	d, sp, ss, ev, ok := p.EndpointDiff()
	if !ok {
		t.Fatal("可行区间应能取端点差值")
	}
	if !approx(d, -(wantLower-wantUpper), 1e-6) || d >= 0 {
		t.Fatalf("上沿应比下沿快，耗时差应为 %.1f s，实为 %.1f", -(wantLower - wantUpper), d)
	}
	if !approx(sp, 5, 1e-9) || ss <= 0 || ev <= 0 {
		t.Fatalf("上沿卡顿应比下沿多 5pp 且次数为正，实为 %.2fpp / %.1fs / %d 次", sp, ss, ev)
	}
	// 钉住具体次数：上沿一次下载卡顿 3.1 s，按 2 s 一事件折算为 2 次；
	// 下沿 0 次，差值 +2。
	if p.Upper.StutterEvts != 2 || p.Lower.StutterEvts != 0 || ev != 2 {
		t.Fatalf("卡顿次数应为下沿 0 / 上沿 2 / 差 +2，实为 %d / %d / %d",
			p.Lower.StutterEvts, p.Upper.StutterEvts, ev)
	}

	ud, usp, uev, ok := p.UnlimitedDiff()
	if !ok {
		t.Fatal("应能取不限速差值")
	}
	if !approx(ud, wantUnlimit-wantUpper, 1e-6) || ud >= 0 {
		t.Fatalf("不限速应再快 %.1f s，实为 %.1f", wantUnlimit-wantUpper, ud)
	}
	if !approx(usp, 15, 1e-9) {
		t.Fatalf("不限速应比上沿多 15pp 卡顿，实为 %.2f", usp)
	}
	// 不限速卡顿 9.6 s / 2 s = 5 次，比上沿多 3 次。
	if p.Unlimited.StutterEvts != 5 || uev != 3 {
		t.Fatalf("不限速应为 5 次、差值 +3 次，实为 %d / %d", p.Unlimited.StutterEvts, uev)
	}
}

// 区间内单调：上限越高，下载越快、卡顿越多（卡顿次数不减）。
func TestSweepMonotonic(t *testing.T) {
	p := DerivePlan(DefaultConfig())
	if len(p.Sweep) < 5 {
		t.Fatalf("取样点过少：%d", len(p.Sweep))
	}
	for i := 1; i < len(p.Sweep); i++ {
		prev, cur := p.Sweep[i-1], p.Sweep[i]
		if cur.CapMbps <= prev.CapMbps {
			t.Fatalf("取样上限应递增：%.1f -> %.1f", prev.CapMbps, cur.CapMbps)
		}
		if cur.DownloadSec >= prev.DownloadSec {
			t.Fatalf("上限升高后耗时应下降：%.1f -> %.1f", prev.DownloadSec, cur.DownloadSec)
		}
		if cur.StutterPct < prev.StutterPct {
			t.Fatalf("上限升高后卡顿不应下降：%.2f -> %.2f", prev.StutterPct, cur.StutterPct)
		}
	}
}

// 时限压得过紧时区间为空，策略应自动暂停而不是硬限速。
func TestInfeasiblePlan(t *testing.T) {
	cfg := DefaultConfig()
	cfg.DeadlineSec = 60 // 要求至少 16 Mbps，超过卡顿预算允许的 15.5
	p := DerivePlan(cfg)
	if p.Feasible {
		t.Fatalf("T=60s 时区间应为空，实得 [%.1f,%.1f]", p.CapMin, p.CapMax)
	}
	if _, _, _, _, ok := p.EndpointDiff(); ok {
		t.Fatal("空区间不应给端点差值")
	}
	if p.CapMin <= p.CapMax {
		t.Fatalf("不可行时应体现下沿高于上沿：%.1f / %.1f", p.CapMin, p.CapMax)
	}
}

// 检测只看进程身份/前台/标题/音视频设备，不看带宽数字。
func TestDetectIgnoresBandwidthNumbers(t *testing.T) {
	// 低带宽的会议仍然要被保护。
	r := Detect(Snapshot{Processes: []Process{
		{Name: "Zoom.exe", Foreground: true, BandwidthMbps: 0.2},
	}})
	if r.Class != ClassMeeting || r.Signal != SignalForeground {
		t.Fatalf("前台 Zoom 应判会议，实为 %+v", r)
	}

	// 高带宽的普通进程不能被误判成会议/直播。
	r = Detect(Snapshot{Processes: []Process{
		{Name: "steam", Foreground: true, BandwidthMbps: 18},
		{Name: "code", Foreground: false, BandwidthMbps: 0.1},
	}})
	if r.Class != ClassNone {
		t.Fatalf("高带宽普通进程不应判占用，实为 %+v", r)
	}
}

func TestDetectProcesses(t *testing.T) {
	cases := []struct {
		name string
		p    Process
		want Class
		sig  string
	}{
		{"前台专用会议", Process{Name: "wemeetapp", Foreground: true}, ClassMeeting, SignalForeground},
		{"后台占用音频的会议", Process{Name: "Teams.exe", AudioActive: true}, ClassMeeting, SignalAudio},
		{"后台占用视频的直播", Process{Name: "obs64.exe", VideoActive: true}, ClassLive, SignalVideo},
		{"前台直播客户端", Process{Name: "streamlabs", Foreground: true}, ClassLive, SignalForeground},
		{"浏览器标题会议", Process{Name: "chrome", Title: "腾讯会议 - 周会", Foreground: true}, ClassMeeting, SignalForeground},
		{"浏览器标题直播", Process{Name: "firefox", Title: "Twitch.tv - 直播", Foreground: true}, ClassLive, SignalForeground},
		{"常驻聊天无音视频", Process{Name: "WeChat.exe", Foreground: true}, ClassNone, ""},
		{"常驻聊天开视频", Process{Name: "feishu", Foreground: true, VideoActive: true}, ClassMeeting, SignalForeground},
		{"后台常驻聊天静音", Process{Name: "slack", Foreground: false}, ClassNone, ""},
		{"普通编辑器", Process{Name: "Code.exe", Foreground: true}, ClassNone, ""},
	}
	for _, c := range cases {
		got := Detect(Snapshot{Processes: []Process{c.p}})
		if got.Class != c.want || got.Signal != c.sig {
			t.Fatalf("%s：want %v/%q，got %v/%q（%s）", c.name, c.want, c.sig, got.Class, got.Signal, got.Reason)
		}
	}
}

// 前台命中优先于后台音视频占用，避免后台挂着的会议抢走前台直播的判定。
func TestDetectPrecedence(t *testing.T) {
	r := Detect(Snapshot{Processes: []Process{
		{Name: "Zoom", AudioActive: true},
		{Name: "obs", Foreground: true},
	}})
	if r.Class != ClassLive || r.Signal != SignalForeground {
		t.Fatalf("前台直播应优先，实为 %+v", r)
	}
	// 没有前台命中时，后台音频会议仍然保护。
	r = Detect(Snapshot{Processes: []Process{
		{Name: "wechat"}, // 后台、无音视频，不算
		{Name: "Teams", AudioActive: true},
	}})
	if r.Class != ClassMeeting || r.Signal != SignalAudio {
		t.Fatalf("后台音频会议应保护，实为 %+v", r)
	}
}

func meetingSnapshot() Snapshot {
	return Snapshot{Processes: []Process{
		{Name: "Zoom", Foreground: true, AudioActive: true},
		{Name: "chrome", Title: "文档", Foreground: false, BandwidthMbps: 19},
	}}
}

func TestDecidePriority(t *testing.T) {
	p := DerivePlan(DefaultConfig())
	now := time.Unix(1_700_000_000, 0)

	// 无占用：不设上限。
	d := Decide(p, Request{Snapshot: Snapshot{}, Now: now})
	if d.State != StateUnthrottled || !approx(d.CapMbps, 20, 1e-9) {
		t.Fatalf("无占用应满速：%+v", d)
	}

	// 会议：按上沿 15.5 限速。
	d = Decide(p, Request{Snapshot: meetingSnapshot(), Now: now})
	if d.State != StateThrottled || !approx(d.CapMbps, p.CapMax, 1e-9) {
		t.Fatalf("会议应限速到上沿：%+v", d)
	}
	if d.CapMbps >= p.Config.LinkMbps {
		t.Fatalf("限速后上限不应等于链路带宽：%.1f", d.CapMbps)
	}

	// 用户主动更新优先于会议检测。
	d = Decide(p, Request{Snapshot: meetingSnapshot(), UserInitiated: true, Now: now})
	if d.State != StateLifted || !approx(d.CapMbps, 20, 1e-9) {
		t.Fatalf("用户主动更新应解除限速：%+v", d)
	}

	// 临时解除优先于自动限速，到期后恢复。
	d = Decide(p, Request{Snapshot: meetingSnapshot(), OverrideUntil: now.Add(2 * time.Minute), Now: now})
	if d.State != StateLifted || !approx(d.CapMbps, 20, 1e-9) || !d.ExpiresAt.Equal(now.Add(2*time.Minute)) {
		t.Fatalf("临时解除应放行且带到期：%+v", d)
	}
	d = Decide(p, Request{Snapshot: meetingSnapshot(), OverrideUntil: now.Add(2 * time.Minute), Now: now.Add(3 * time.Minute)})
	if d.State != StateThrottled {
		t.Fatalf("解除到期后应恢复限速：%+v", d)
	}

	// 手动暂停最优先，连用户主动更新也不能自动恢复。
	d = Decide(p, Request{Snapshot: Snapshot{}, UserInitiated: true, Paused: true, Now: now})
	if d.State != StatePaused || d.CapMbps != 0 {
		t.Fatalf("暂停应压过一切：%+v", d)
	}

	// 区间为空时，会议期间自动暂停。
	bad := DerivePlan(Config{DeadlineSec: 60})
	d = Decide(bad, Request{Snapshot: meetingSnapshot(), Now: now})
	if d.State != StatePaused || d.CapMbps != 0 {
		t.Fatalf("区间为空时应自动暂停：%+v", d)
	}
}

func TestControllerOverrideAndPause(t *testing.T) {
	p := DerivePlan(DefaultConfig())
	now := time.Unix(1_700_000_000, 0)
	c := NewController(p)

	if d := c.Decide(meetingSnapshot(), false, now); d.State != StateThrottled {
		t.Fatalf("初始应限速：%+v", d)
	}

	if err := c.OverrideFor(now, 0, false); err == nil {
		t.Fatal("零时长的临时解除应报错")
	}
	if err := c.OverrideFor(now, 5*time.Minute, false); err != nil {
		t.Fatal(err)
	}
	if got := c.OverrideRemaining(now); got != 5*time.Minute {
		t.Fatalf("剩余解除时长应为 5m，实为 %v", got)
	}
	if d := c.Decide(meetingSnapshot(), false, now); d.State != StateLifted {
		t.Fatalf("解除期内应放行：%+v", d)
	}
	if d := c.Decide(meetingSnapshot(), false, now.Add(6*time.Minute)); d.State != StateThrottled {
		t.Fatalf("超过解除期应恢复限速：%+v", d)
	}

	// 一次性解除：只放行一次下载，DownloadFinished 后恢复。
	if err := c.OverrideFor(now, 10*time.Minute, true); err != nil {
		t.Fatal(err)
	}
	if d := c.Decide(meetingSnapshot(), false, now); d.State != StateLifted {
		t.Fatalf("一次性解除应放行：%+v", d)
	}
	c.DownloadFinished()
	if d := c.Decide(meetingSnapshot(), false, now); d.State != StateThrottled {
		t.Fatalf("下载结束后一次性解除应作废：%+v", d)
	}

	// 手动暂停优先，Resume 恢复并报告此前状态。
	c.Pause("开会中")
	if d := c.Decide(meetingSnapshot(), false, now); d.State != StatePaused {
		t.Fatalf("手动暂停应生效：%+v", d)
	}
	if d := c.Decide(Snapshot{}, true, now); d.State != StatePaused {
		t.Fatalf("用户主动更新不能自动取消手动暂停：%+v", d)
	}
	if !c.Resume() || c.Paused() {
		t.Fatal("Resume 应返回此前处于暂停并清除状态")
	}
	if c.Resume() {
		t.Fatal("未暂停时 Resume 应返回 false")
	}
	if d := c.Decide(meetingSnapshot(), false, now); d.State != StateThrottled {
		t.Fatalf("恢复后回到自动限速：%+v", d)
	}
}

// 调大 StutterBudgetFrac（放宽预算）上沿抬升，收紧则下沿与上沿可能冲突。
func TestBudgetMovesUpperCap(t *testing.T) {
	loose := DefaultConfig()
	loose.StutterBudgetFrac = 0.5
	strict := DefaultConfig()
	strict.StutterBudgetFrac = 0.1

	lp, sp := DerivePlan(loose), DerivePlan(strict)
	if !approx(lp.CapMax, 17, 1e-9) {
		t.Fatalf("预算 50%% 的上沿应为 17.0，实为 %.1f", lp.CapMax)
	}
	if !approx(sp.CapMax, 14.6, 1e-9) {
		t.Fatalf("预算 10%% 的上沿应为 14.6，实为 %.1f", sp.CapMax)
	}
	if lp.CapMax <= sp.CapMax {
		t.Fatal("放宽预算应抬升上沿")
	}
}

func TestStringAndFormatting(t *testing.T) {
	p := DerivePlan(DefaultConfig())
	s := p.String()
	if len(s) == 0 {
		t.Fatal("报告为空")
	}
	for _, want := range []string{"5.4", "15.5", "卡顿", "区间"} {
		if !contains(s, want) {
			t.Fatalf("报告缺少 %q", want)
		}
	}
	empty := DerivePlan(Config{DeadlineSec: 60})
	if !contains(empty.String(), "空") || !contains(empty.String(), "暂停") {
		t.Fatalf("空区间报告应提示暂停：%s", empty.String())
	}
}

func contains(s, sub string) bool { return strings.Contains(s, sub) }
