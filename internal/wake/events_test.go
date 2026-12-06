package wake

import "testing"

func TestRequiredEventSetComplete(t *testing.T) {
	required := RequiredEvents()
	want := map[EventKind]bool{
		EventSystemResume:  false,
		EventUnlock:        false,
		EventWindowVisible: false,
		EventClockJump:     false,
	}
	if len(required) != len(want) {
		t.Fatalf("核心事件集合应为 %d 个，实为 %v", len(want), required)
	}
	for _, k := range required {
		if _, ok := want[k]; !ok {
			t.Fatalf("核心集合出现未约定事件 %q", k)
		}
		want[k] = true
	}
	for k, seen := range want {
		if !seen {
			t.Fatalf("缺少必须监听的唤醒事件 %q", k)
		}
	}
	// 每个事件都必须有平台映射契约，否则“定出事件集合”无法落地。
	for _, e := range EventSet {
		if e.Title == "" || e.PlatformMap == "" {
			t.Fatalf("事件 %s 缺少标题或平台映射", e.Kind)
		}
	}
	// focus/pageshow/visible 属于“可能由普通切窗触发”的兜底信号，
	// 必须标记 FallbackOnly，不能单独直接广播 Jump。
	for _, k := range []EventKind{EventWindowFocus, EventPageShow, EventWindowVisible} {
		spec := eventSpec(k)
		if spec == nil || !spec.FallbackOnly {
			t.Fatalf("事件 %s 必须标记 FallbackOnly（需经时钟缺口校验）", k)
		}
	}
}

func eventSpec(k EventKind) *EventSpec {
	for i := range EventSet {
		if EventSet[i].Kind == k {
			return &EventSet[i]
		}
	}
	return nil
}

func TestCoalesceSignalsOneWakeOneEpisode(t *testing.T) {
	// 一次合盖唤醒，六个规范事件在 3s 窗口内先后到达（含重复来源乱序）。
	base := int64(25_000_000_000)
	signals := []Signal{
		{Kind: EventWindowFocus, AtWall: base + 1600_000_000},
		{Kind: EventSystemResume, AtWall: base},
		{Kind: EventClockJump, AtWall: base + 400_000_000},
		{Kind: EventPageShow, AtWall: base + 1200_000_000},
		{Kind: EventUnlock, AtWall: base + 200_000_000},
		{Kind: EventWindowVisible, AtWall: base + 800_000_000},
	}
	eps := CoalesceSignals(signals, CoalesceWindow)
	if len(eps) != 1 {
		t.Fatalf("同一轮唤醒的多源信号应汇聚为 1 个片段，实为 %d: %+v", len(eps), eps)
	}
	ep := eps[0]
	if ep.Signals != 6 {
		t.Fatalf("片段应包含 6 条信号，实为 %d", ep.Signals)
	}
	if len(ep.Sources) != len(AllEvents()) {
		t.Fatalf("片段应包含全部 %d 类事件，实为 %v", len(AllEvents()), ep.Sources)
	}
	// 来源顺序应按 EventSet 声明顺序，便于报告与测试锁定。
	if ep.Sources[0] != EventSystemResume || ep.Sources[3] != EventClockJump {
		t.Fatalf("事件来源未按约定顺序排列: %v", ep.Sources)
	}
}

func TestCoalesceSignalsSeparateWakes(t *testing.T) {
	// 两次独立唤醒间隔 10s，超出 3s 汇聚窗，必须切成两个片段。
	base := int64(0)
	signals := []Signal{
		{Kind: EventSystemResume, AtWall: base},
		{Kind: EventUnlock, AtWall: base + 1_000_000_000},
		{Kind: EventSystemResume, AtWall: base + 10_000_000_000},
	}
	eps := CoalesceSignals(signals, CoalesceWindow)
	if len(eps) != 2 {
		t.Fatalf("两次独立唤醒应得到 2 个片段，实为 %d", len(eps))
	}
	if len(eps[0].Sources) != 2 || len(eps[1].Sources) != 1 {
		t.Fatalf("片段来源分组错误: %+v %+v", eps[0], eps[1])
	}
}
