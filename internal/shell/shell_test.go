package shell

import "testing"

// 关闭路径必须把 CloseFields 里的位全部清掉，一个都不能剩。
func TestCloseClearsEveryField(t *testing.T) {
	r := NewRegistry()
	r.Open("w")
	// 把每个状态位都置成“非默认”值，模拟运行一段时间后的外壳。
	r.Update("w", func(s *State) {
		s.Minimized = true
		s.ToolWindow = true
		s.Owned = true
		s.TrayIcon = true
		s.ShellHook = true
		s.Pending = true
		s.AUMID = "godesktop.desktop"
	})
	if got := r.Residue("w"); len(got) != len(CloseFields) {
		t.Fatalf("前置条件：应十个位全在，实为 %v", got)
	}
	cleared := r.Close("w")
	if len(cleared) != len(CloseFields) {
		t.Fatalf("关闭应报告并清掉 %d 个位，实为 %d：%v", len(CloseFields), len(cleared), cleared)
	}
	if _, ok := r.Get("w"); ok {
		t.Fatal("关闭后不应还留着登记条目")
	}
}

// 残留只能来自状态位没清：只摘窗口栈、不清位，位就会留着。
func TestResidueIsUnclearedBits(t *testing.T) {
	s := State{Visible: true, TabRegistered: true, AppWindow: true}
	if got := s.Residue(); len(got) != 3 {
		t.Fatalf("应恰有三个残留，实为 %v", got)
	}
	s.Clear()
	if !s.Clean() {
		t.Fatalf("Clear 后应干净，仍剩 %v", s.Residue())
	}
}

// 最小化到托盘只隐藏，不清任何登记位，所以不能复用关闭路径。
func TestHideKeepsRegistration(t *testing.T) {
	r := NewRegistry()
	r.Open("w")
	r.Hide("w")
	if r.Has("w") == false {
		t.Fatal("隐藏后窗口登记应保留")
	}
	s, ok := r.Get("w")
	if !ok || s.Visible || !s.TabRegistered || !s.AppWindow {
		t.Fatalf("隐藏路径不应清掉任务栏登记位，实为 %+v", s)
	}
}

// 关闭后再最小化/隐藏不应重新产生登记条目。
func TestHideAfterCloseIsNoop(t *testing.T) {
	r := NewRegistry()
	r.Open("w")
	r.Close("w")
	r.Hide("w")
	if r.Has("w") {
		t.Fatal("已关闭的窗口不应因隐藏又留下状态")
	}
	if res := r.Residue("w"); len(res) != 0 {
		t.Fatalf("关闭后不应有任何残留，实为 %v", res)
	}
}
