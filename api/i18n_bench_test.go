package api

import "testing"

// BenchmarkRebuildOneWindowInProcess 测“按窗口重建”的粒度成本：
// 包已在进程内，只重取一个窗口的标题与其菜单（4 条文案），不碰其他窗口。
func BenchmarkRebuildOneWindowInProcess(b *testing.B) {
	a := buildEvidenceApp()
	if err := a.Lang.Switch(LangEN); err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := a.RebuildWindow("main"); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkSwitchAllPointsInProcess 测修复版的完整切语言刷新扇出：
// 进程与所有窗口/菜单对象复用，包已加载；每次切换重跑 4 个刷新点、
// 重解析全部 52 条文案面。这是不重启进程的稳态切换成本。
func BenchmarkSwitchAllPointsInProcess(b *testing.B) {
	a := buildEvidenceApp()
	if _, err := a.SwitchLanguage(LangEN); err != nil { // 预热：拉英文包
		b.Fatal(err)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := a.SwitchLanguage(LangEN); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkFullRestartAndSwitch 测“全量重启后切语言”的等价工作量：
// 每次新建 App（新进程等价物）：重新加载中文初始包、构建 40 节点菜单目录、
// 重开 4 个窗口、重建托盘与窗口菜单，再拉英文包并刷新全部面。
// 真实进程重启还额外有进程创建、窗口系统初始化与状态恢复，这里未计入。
func BenchmarkFullRestartAndSwitch(b *testing.B) {
	for i := 0; i < b.N; i++ {
		a := buildEvidenceApp()
		if _, err := a.SwitchLanguage(LangEN); err != nil {
			b.Fatal(err)
		}
	}
}
