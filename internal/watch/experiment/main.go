package main

import (
	"fmt"
	"strings"

	"godesktop/internal/watch"
)

// 本程序复现并核对两组数据：
//   1. 不限量 vs 限量 的挂载失败占比；
//   2. 收敛后按活跃度分层的漏事件占比。

func main() {
	fmt.Println("== A. 监控句柄预算：不限量 vs 限量（85 个目录，设备上限 64）==")
	unlimited := watch.New(watch.Options{MaxHandles: 0, DeviceLimit: 64, PollEvery: 4, MaxRetries: 3})
	limited := watch.New(watch.Options{MaxHandles: 24, DeviceLimit: 64, PollEvery: 4, MaxRetries: 3})
	for i := 0; i < 85; i++ {
		id := fmt.Sprintf("project-%02d", i)
		unlimited.Open(id)
		limited.Open(id)
	}
	// 不限量模式句柄不回收，补挂继续失败，连续三次后放弃。
	firstPass := unlimited.Stats()
	for i := 0; i < 3; i++ {
		unlimited.Poll()
	}
	for i := 0; i < 3; i++ {
		limited.Poll()
	}
	for _, c := range []struct {
		name string
		m    *watch.Manager
	}{{"不限量", unlimited}, {"限量 24", limited}} {
		s := c.m.Stats()
		fmt.Printf("%-8s 句柄=%d 挂载尝试=%d 成功=%d 失败=%d 失败占比=%.2f%% 放弃=%d 告警=%d\n",
			c.name, c.m.UsedHandles(), s.Attempts, s.WatchOK, s.Failures,
			s.WatchFailureRate()*100, s.Abandoned, len(c.m.Alerts()))
	}
	fmt.Printf("不限量首轮失败占比 = %d/%d = %.2f%%（21/85）\n\n",
		firstPass.Failures, firstPass.Attempts, firstPass.WatchFailureRate()*100)

	fmt.Println("== B. 收敛后监控范围（限量 24，85 个目录）==")
	scope := limited.Scope()
	fmt.Printf("按需监控（持有句柄）%d：%s\n", len(scope.Watched), head(scope.Watched, 8))
	fmt.Printf("后台轮询（冷目录）  %d：%s\n", len(scope.Cold), head(scope.Cold, 8))
	fmt.Printf("覆盖检查：热+轮询=%d，全部=%d\n\n",
		len(scope.Watched)+len(scope.Cold)+len(scope.Retrying)+len(scope.Abandoned), 85)

	fmt.Println("== C. 收敛后漏事件占比（等频写事件）==")
	runMiss(16, 64, 4) // 4 热 / 64 冷
	runMiss(16, 85, 4)
	runMiss(24, 85, 4)

	fmt.Println("\n== D. 关闭回收与自动补挂 ==")
	m := watch.New(watch.Options{MaxHandles: 3, DeviceLimit: 10, PollEvery: 4, MaxRetries: 3})
	for _, id := range []string{"a", "b", "c"} {
		m.Open(id)
	}
	m.Open("d") // a 降冷
	m.InjectFailure("fail", 5)
	m.Open("fail")
	fmt.Println("打开 a,b,c,d 再开故障目录后：", m.String(), "状态 fail =", m.StateOf("fail"))
	m.Close("b") // 回收 b 的句柄，优先补挂失败的 fail
	fmt.Println("关闭 b 后：", m.String(), "状态 fail =", m.StateOf("fail"))
	m.Close("c")
	fmt.Println("再关闭 c（第三次补挂失败，达上限）：", m.String(), "状态 fail =", m.StateOf("fail"))
	m.Poll()
	fmt.Println("一次轮询（第三次失败，达上限）：", m.String(), "状态 fail =", m.StateOf("fail"))
	for _, a := range m.Alerts() {
		fmt.Printf("告警：目录=%s 连续失败=%d 原因=%s\n", a.Dir, a.Failures, a.Reason)
	}
	fmt.Printf("轮询兜底仍覆盖：%v\n", m.Polled())
}

func runMiss(hot, dirs, pollEvery int) {
	m := watch.New(watch.Options{MaxHandles: hot, DeviceLimit: dirs, PollEvery: pollEvery, MaxRetries: 3})
	for i := 0; i < dirs; i++ {
		m.Open(fmt.Sprintf("d%02d", i))
	}
	var produced, observed int
	for tick := 1; tick <= 40; tick++ {
		produced += dirs
		observed += len(m.OnDemand())
		if tick%pollEvery == 0 {
			observed += len(m.Poll())
		}
	}
	miss := float64(produced-observed) / float64(produced)
	fmt.Printf("热=%2d 冷=%2d 轮询间隔=%d → 漏 %d/%d = %.2f%%（冷目录按事件计漏 %d/%d）\n",
		hot, dirs-hot, pollEvery, produced-observed, produced, miss*100,
		pollEvery-1, pollEvery)
}

func head(s []string, n int) string {
	if len(s) <= n {
		return strings.Join(s, " ")
	}
	return strings.Join(s[:n], " ") + " …（按最近访问排序）"
}
