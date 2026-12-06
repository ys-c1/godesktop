package api

import (
	"testing"

	"godesktop/internal/wake"
)

func TestWakeFacadeAndAppWiring(t *testing.T) {
	a := New(DefaultOptions())
	if a.Wake == nil {
		t.Fatal("App 应装配 Wake 总线")
	}
	if got := WakeRequiredEvents(); len(got) != 4 {
		t.Fatalf("门面应暴露 4 个核心唤醒事件，实为 %v", got)
	}
	// 门面总线与 App 总线是同一类型的独立实例；登记/广播走通。
	var n int32
	s := a.Wake.Register("api-test", func(wake.Jump) { n++ })
	a.Wake.Broadcast(wake.Jump{Seq: 1, ID: "api-j1"})
	if n != 1 {
		t.Fatalf("App.Wake 广播投递异常: n=%d", n)
	}
	s.Unregister()
	a.Wake.Broadcast(wake.Jump{Seq: 2, ID: "api-j2"})
	if n != 1 {
		t.Fatalf("注销后不应再投递: n=%d", n)
	}
	rep := RunWakeSim(DefaultWakeConfig())
	if rep.Stagger.HeadlineRatio != 5.0 {
		t.Fatalf("门面仿真头条比值应为 5.0，实为 %v", rep.Stagger.HeadlineRatio)
	}
	if len(WakeAllEvents()) != 6 {
		t.Fatal("全部事件应为 6 个")
	}
}
