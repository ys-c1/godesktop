package watch

import (
	"fmt"
	"testing"
)

func mustState(t *testing.T, m *Manager, id string, want State) {
	t.Helper()
	if got := m.StateOf(id); got != want {
		t.Fatalf("%s 状态应为 %s，实为 %s", id, want, got)
	}
}

func TestUnlimitedModeExhaustsHandles(t *testing.T) {
	const device = 64
	const dirs = 85
	m := New(Options{MaxHandles: 0, DeviceLimit: device, PollEvery: 4, MaxRetries: 3})

	for i := 0; i < dirs; i++ {
		m.Open(fmt.Sprintf("p%02d", i))
	}

	if got := m.UsedHandles(); got != device {
		t.Fatalf("不限量模式应占满设备句柄 %d，实为 %d", device, got)
	}
	// 前 64 个目录占据全部句柄，后 21 个在首次挂载时即失败。
	firstPass := m.Stats()
	if firstPass.Failures != dirs-device {
		t.Fatalf("首轮失败数应为 %d，实为 %d", dirs-device, firstPass.Failures)
	}
	if rate := firstPass.WatchFailureRate(); rate < 0.24 || rate > 0.25 {
		t.Fatalf("不限量模式首轮监控失败占比约 24.7%%，实为 %.2f%%", rate*100)
	}

	// 句柄不回收，补挂继续失败；连续三次后放弃并告警。
	for i := 0; i < 3; i++ {
		m.Poll()
	}
	if alerts := len(m.Alerts()); alerts != dirs-device {
		t.Fatalf("应产生 %d 条放弃告警，实为 %d", dirs-device, alerts)
	}
	if len(m.OnDemand()) != device {
		t.Fatalf("热目录应固定在设备上限 %d", device)
	}
	if len(m.Polled()) != dirs-device {
		t.Fatalf("放弃的目录应仍由轮询兜底")
	}
}

func TestLimitedModeHasNoWatchFailure(t *testing.T) {
	const dirs = 85
	m := New(Options{MaxHandles: 24, DeviceLimit: 64, PollEvery: 4, MaxRetries: 3})
	for i := 0; i < dirs; i++ {
		m.Open(fmt.Sprintf("p%02d", i))
	}

	if got := m.UsedHandles(); got != 24 {
		t.Fatalf("限量模式句柄应停在 24，实为 %d", got)
	}
	s := m.Stats()
	if s.Failures != 0 || s.WatchFailureRate() != 0 {
		t.Fatalf("限量模式不应出现监控失败：%+v", s)
	}
	// 超预算目录退到轮询，全部目录仍被监控。
	if got := len(m.OnDemand()); got != 24 {
		t.Fatalf("按需监控集合应为 24，实为 %d", got)
	}
	if got := len(m.Polled()); got != dirs-24 {
		t.Fatalf("轮询兜底目录应为 %d，实为 %d", dirs-24, got)
	}
	if total := len(m.OnDemand()) + len(m.Polled()); total != dirs {
		t.Fatalf("监控范围应覆盖全部 %d 个目录，实为 %d", dirs, total)
	}
}

func TestScopeConvergesByRecency(t *testing.T) {
	m := New(Options{MaxHandles: 3, DeviceLimit: 10, PollEvery: 4, MaxRetries: 3})
	for _, id := range []string{"a", "b", "c"} {
		m.Open(id)
	}
	if got := m.OnDemand(); got[0] != "c" || got[2] != "a" {
		t.Fatalf("热目录应按最近访问排序，实为 %v", got)
	}

	m.Open("d") // 挤掉最久未访问的 a
	mustState(t, m, "a", StateCold)
	mustState(t, m, "d", StateHot)

	m.Touch("a") // 冷目录重新活跃，挤掉当前最冷的 b
	mustState(t, m, "b", StateCold)
	mustState(t, m, "a", StateHot)

	m.Open("e")
	if got := m.OnDemand(); got[0] != "e" || got[1] != "a" || got[2] != "d" {
		t.Fatalf("收敛后的按需集合应为 [e a d]，实为 %v", got)
	}
	if got := m.Polled(); got[0] != "c" || got[1] != "b" {
		t.Fatalf("轮询集合应按最近访问排序，实为 %v", got)
	}
}

func TestCloseReclaimsAndBackfills(t *testing.T) {
	m := New(Options{MaxHandles: 3, DeviceLimit: 10, PollEvery: 4, MaxRetries: 3})
	for _, id := range []string{"a", "b", "c"} {
		m.Open(id)
	}
	m.Open("d")  // a 变冷
	m.Touch("b") // b 最近访问
	for _, id := range []string{"a"} {
		mustState(t, m, id, StateCold)
	}
	for _, id := range []string{"b", "c", "d"} {
		mustState(t, m, id, StateHot)
	}

	if !m.Close("b") {
		t.Fatal("关闭已打开目录应成功")
	}
	s := m.Stats()
	if s.Reclaimed != 1 || s.Backfilled != 1 {
		t.Fatalf("关闭后应立即补挂一个句柄：%+v", s)
	}
	if m.UsedHandles() != 3 {
		t.Fatalf("有冷目录等待时，回收后的句柄不应闲置，实为 %d/3", m.UsedHandles())
	}
	if got := m.OnDemand(); got[0] != "d" || got[1] != "c" || got[2] != "a" {
		t.Fatalf("补位应按最近访问选择：%v", got)
	}

	if m.Close("not-open") {
		t.Fatal("关闭未打开目录应返回 false")
	}
}

func TestRetryBackfillsBeforeColdAndGivesUp(t *testing.T) {
	m := New(Options{MaxHandles: 3, DeviceLimit: 10, PollEvery: 4, MaxRetries: 3})
	for _, id := range []string{"a", "b", "c"} {
		m.Open(id)
	}

	m.InjectFailure("d", 3)
	m.Open("d") // 尝试挂载失败，d 进入补挂队列，a 暂不被挤掉
	mustState(t, m, "d", StateRetrying)
	if m.UsedHandles() != 3 || len(m.Alerts()) != 0 {
		t.Fatalf("首次失败应等待补挂：%+v", m.Stats())
	}

	m.Open("e") // 正常目录，按 LRU 挤掉 a
	mustState(t, m, "a", StateCold)
	if m.Close("b"); m.UsedHandles() != 3 {
		// b 释放的句柄应优先补给失败的 d，剩余补冷目录 a
		t.Fatalf("回收句柄后应重新占满，实为 %d", m.UsedHandles())
	}
	mustState(t, m, "d", StateRetrying) // 第二次失败，仍未放弃
	mustState(t, m, "a", StateHot)      // 冷目录也补上了

	if m.Close("c") { // 第三次补挂失败，达到上限
	}
	mustState(t, m, "d", StateAbandoned)
	alerts := m.Alerts()
	if len(alerts) != 1 || alerts[0].Dir != "d" || alerts[0].Failures != 3 {
		t.Fatalf("连续三次失败应告警一次：%+v", alerts)
	}
	if got := m.Polled(); len(got) != 1 || got[0] != "d" {
		t.Fatalf("放弃的目录应保留轮询兜底：%v", got)
	}
	if m.UsedHandles() != 2 {
		t.Fatalf("放弃后不应继续占位，实为 %d", m.UsedHandles())
	}
}

func TestTransientFailureIsBackfilled(t *testing.T) {
	m := New(Options{MaxHandles: 4, DeviceLimit: 8, PollEvery: 4, MaxRetries: 3})
	for _, id := range []string{"a", "b", "c"} {
		m.Open(id)
	}
	m.InjectFailure("e", 1)
	m.Open("e") // 失败一次；预算尚有空位，其他目录不受影响
	mustState(t, m, "e", StateRetrying)
	if m.UsedHandles() != 3 {
		t.Fatalf("失败不应抢占句柄，实为 %d", m.UsedHandles())
	}

	got := m.Poll() // 后台轮询时自动补挂成功
	if m.StateOf("e") != StateHot {
		t.Fatalf("瞬时故障应被补挂，状态为 %s", m.StateOf("e"))
	}
	if m.UsedHandles() != 4 {
		t.Fatalf("句柄应补给成功目录，实为 %d", m.UsedHandles())
	}
	s := m.Stats()
	if s.Attempts != 5 || s.Failures != 1 || s.WatchFailureRate() != 1.0/5.0 {
		t.Fatalf("失败率应按尝试总数计算：%+v rate=%.3f", s, s.WatchFailureRate())
	}
	if len(got) != 0 {
		t.Fatalf("全部目录已热，不应再有轮询目录：%v", got)
	}
}

// TestConvergedMissRatio 用等频写事件核对收敛后的漏事件占比。
// 热目录每次事件都在当 tick 上报；冷目录每 PollEvery 个 tick 轮询一次，
// 轮询只能看到最近一次变化，所以一个轮询周期内只有 1/PollEvery 的
// 事件被逐条上报。
func TestConvergedMissRatio(t *testing.T) {
	const (
		dirs      = 64
		handles   = 16
		pollEvery = 4
		ticks     = 40
	)
	m := New(Options{MaxHandles: handles, DeviceLimit: 64, PollEvery: pollEvery, MaxRetries: 3})
	for i := 0; i < dirs; i++ {
		m.Open(fmt.Sprintf("d%02d", i))
	}
	if len(m.OnDemand()) != handles || len(m.Polled()) != dirs-handles {
		t.Fatalf("收敛后应 %d 热 / %d 冷：%v", handles, dirs-handles, m.Scope())
	}

	var produced, observed int
	for tick := 1; tick <= ticks; tick++ {
		for i := 0; i < dirs; i++ {
			produced++ // 每个目录每 tick 一次写事件
		}
		observed += len(m.OnDemand()) // 热目录事件逐条上报
		if tick%pollEvery == 0 {
			observed += len(m.Poll()) // 冷目录轮询只取最近状态
		}
	}

	wantMissed := float64(dirs-handles) * float64(pollEvery-1) / float64(pollEvery)
	wantTotal := float64(dirs)
	gotMissed := float64(produced-observed) / float64(produced)
	if ratio := wantMissed / wantTotal; gotMissed < ratio-1e-9 || gotMissed > ratio+1e-9 {
		t.Fatalf("冷目录漏事件占比应约 %.2f%%，实为 %.2f%%", ratio*100, gotMissed*100)
	}
	if gotMissed < 0.5 || gotMissed > 0.6 {
		t.Fatalf("整体漏事件占比应在五成到六成之间，实为 %.2f%%", gotMissed*100)
	}
	t.Logf("produced=%d observed=%d miss=%.2f%% (hot %d, cold %d)",
		produced, observed, gotMissed*100, handles, dirs-handles)
}
