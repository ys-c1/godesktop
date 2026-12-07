// Command throttlecheck 打印后台下载限速的带宽上限区间核算、两端差值与
// 运行时策略演示。只做只读核算与内存态下载模拟，不触碰真实网络。
package main

import (
	"fmt"
	"time"

	"godesktop/api"
)

func main() {
	plan := api.DeriveThrottlePlan(api.DefaultThrottleConfig())
	fmt.Print(plan.String())

	fmt.Println("\n=== 运行时策略 ===")
	fmt.Println("优先级：手动暂停 > 用户主动更新 > 临时解除 > 自动限速 > 不限速")
	now := time.Unix(1_700_000_000, 0)
	ctrl := api.NewThrottleController(plan)

	noLoad := api.ForegroundSnapshot{}
	meeting := api.ForegroundSnapshot{Processes: []api.ProcessInfo{
		{Name: "Zoom", Foreground: true, AudioActive: true},
		{Name: "steam", Foreground: true, BandwidthMbps: 18},
	}}
	live := api.ForegroundSnapshot{Processes: []api.ProcessInfo{
		{Name: "obs64", Foreground: true, VideoActive: true},
	}}

	show := func(label string, d api.ThrottleDecision) {
		fmt.Printf("  %-22s %s\n", label, d)
	}
	show("无占用", ctrl.Decide(noLoad, false, now))
	show("会议中", ctrl.Decide(meeting, false, now))
	show("直播中", ctrl.Decide(live, false, now))
	show("用户主动更新", ctrl.Decide(meeting, true, now))

	if err := ctrl.OverrideFor(now, 5*time.Minute, false); err != nil {
		panic(err)
	}
	show("临时解除(5分钟)", ctrl.Decide(meeting, false, now))
	show("解除到期", ctrl.Decide(meeting, false, now.Add(6*time.Minute)))
	ctrl.ClearOverride()

	ctrl.Pause("开会中，手动停")
	show("手动暂停", ctrl.Decide(noLoad, true, now))
	ctrl.Resume()
	show("恢复下载", ctrl.Decide(noLoad, false, now))

	fmt.Println("\n=== 安装包下载可暂停（会议中先限速、开会时手动停、散会续传）===")
	job := api.NewThrottleJob(plan.Config.PackageMB)
	step := func(label string, d api.ThrottleDecision, seconds float64) {
		job.Apply(d)
		job.Advance(seconds)
		fmt.Printf("  %-26s %s\n", label, job.Summary())
	}

	step("无占用 10s", ctrl.Decide(noLoad, false, now), 10)
	meetingStart := now.Add(10 * time.Second)
	step("会议开始（限速）30s", ctrl.Decide(meeting, false, meetingStart), 30)
	ctrl.Pause("开会中")
	step("手动暂停 300s", api.ThrottleDecision{State: api.ThrottlePaused}, 300)
	ctrl.Resume()
	step("散会恢复并下完", ctrl.Decide(noLoad, false, meetingStart.Add(6*time.Minute)), 300)

	fmt.Println("\n=== 区间为空：按时完成与保护会议不可兼得 → 自动暂停 ===")
	tight := api.DeriveThrottlePlan(api.ThrottleConfig{DeadlineSec: 60})
	fmt.Printf("  T=60s 区间可行=%v：%s\n", tight.Feasible, tight.Reason)
	fmt.Printf("  会议中决策：%s\n", api.NewThrottleController(tight).Decide(meeting, false, now))
}
