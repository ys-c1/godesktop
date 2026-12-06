package main

import (
	"os"
	"testing"
)

// TestExperimentContrast 把"共享文件必丢参、socket 全回执、超时可检出"
// 作为 go test 的永久可执行证据，防止结论被后续改动破坏。
func TestExperimentContrast(t *testing.T) {
	rep, dir, err := RunExperiment()
	if err != nil {
		t.Fatalf("RunExperiment: %v", err)
	}
	defer os.RemoveAll(dir)

	if rep.SocketTotalLost != 0 {
		t.Fatalf("socket 对照不应丢失任何回执: %+v", rep.RoundsResults)
	}
	if rep.FileTotalLost <= 0 {
		t.Fatalf("并发共享单文件方案应观测到丢参，实际每轮都全消费: %+v", rep.RoundsResults)
	}
	if rep.Timeout == nil || !rep.Timeout.Detected {
		t.Fatalf("卡住主实例的超时必须被检出: %+v", rep.Timeout)
	}
	t.Logf("共享文件累计丢参 %d/%d；socket 丢回执 0/%d；超时 %dms 检出",
		rep.FileTotalLost, rep.N*rep.Rounds, rep.N*rep.Rounds, rep.Timeout.ElapsedMS)
}
