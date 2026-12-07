package installer

import (
	"os"
	"path/filepath"
	"sort"
	"testing"
)

// fakeProbe 用内存表模拟文件占用形态，可在提示后释放文件模拟进程关闭。
type fakeProbe struct {
	modes   map[string]Mode
	holders map[string][]Holder
}

func (f *fakeProbe) Holders(path string) ([]Holder, Mode, error) {
	if f.holders != nil {
		if hs, ok := f.holders[path]; ok {
			return hs, f.modes[path], nil
		}
	}
	m, ok := f.modes[path]
	if !ok {
		return nil, ModeFree, nil
	}
	return []Holder{{PID: 42, Name: "app", Access: "rw"}}, m, nil
}

// recordingNotifier 记录提示内容，并按配置模拟用户是否关闭进程。
type recordingNotifier struct {
	calls   int
	procs   []Process
	files   []string
	closed  bool
	onClose func() // 用户关闭后释放占用的回调
}

func (n *recordingNotifier) Prompt(procs []Process, files []string) (bool, error) {
	n.calls++
	n.procs = procs
	n.files = files
	if n.closed && n.onClose != nil {
		n.onClose()
	}
	return n.closed, nil
}

// stageFile 在临时目录造一个暂存文件，返回路径。
func stageFile(t *testing.T, dir, name, content string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func newInstaller(t *testing.T, probe Probe, journal string, notifier Notifier) *Installer {
	t.Helper()
	in, err := New(Config{Probe: probe, JournalPath: journal, Notifier: notifier})
	if err != nil {
		t.Fatalf("建安装器失败: %v", err)
	}
	return in
}

func TestClassify(t *testing.T) {
	cases := []struct {
		mode Mode
		hot  bool
	}{
		{ModeFree, true},
		{ModeReadOnly, true},
		{ModeReadOnlyMap, true},
		{ModeReadWrite, false},
		{Mode(99), false}, // 未知形态失败安全
	}
	for _, c := range cases {
		if got, _ := Classify(c.mode); got != c.hot {
			t.Fatalf("Classify(%s)=%v，期望 %v", c.mode, got, c.hot)
		}
	}
}

func TestMustDeferOnlyReadWrite(t *testing.T) {
	probe := &fakeProbe{modes: map[string]Mode{
		"/lib/a.so": ModeReadWrite,
		"/lib/b.so": ModeReadOnlyMap,
		"/lib/c.so": ModeReadOnly,
	}}
	got, err := MustDefer([]string{"/lib/a.so", "/lib/b.so", "/lib/c.so", "/lib/d.so"}, probe)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0] != "/lib/a.so" {
		t.Fatalf("延后集合应只含读写占用文件，实际 %v", got)
	}
	if _, err := MustDefer(nil, nil); err == nil {
		t.Fatal("空 probe 应报参数错误")
	}
}

func TestInstallFreeAndRoMapHotSwap(t *testing.T) {
	root := t.TempDir()
	stage := filepath.Join(root, "stage")
	install := filepath.Join(root, "install")
	srcFree := stageFile(t, stage, "free.bin", "new-free")
	srcMap := stageFile(t, stage, "lib.so", "new-so")
	dstFree := filepath.Join(install, "free.bin")
	dstMap := filepath.Join(install, "lib.so")
	stageFile(t, install, "lib.so", "old-so")

	probe := &fakeProbe{modes: map[string]Mode{dstMap: ModeReadOnlyMap}}
	in := newInstaller(t, probe, filepath.Join(root, "pending.json"), nil)
	rep, err := in.Install([]FileOp{{Src: srcFree, Dst: dstFree}, {Src: srcMap, Dst: dstMap}})
	if err != nil {
		t.Fatalf("安装失败: %v", err)
	}
	if len(rep.Deferred) != 0 || rep.RebootNeed {
		t.Fatalf("只读映射与空闲文件不应延后: %+v", rep)
	}
	if len(rep.Swapped) != 2 {
		t.Fatalf("两个文件都应热替换，实际 %v", rep.Swapped)
	}
	if data, _ := os.ReadFile(dstMap); string(data) != "new-so" {
		t.Fatalf("只读映射文件未完成热替换，内容 %q", data)
	}
	if _, err := os.Stat(filepath.Join(root, "pending.json")); !os.IsNotExist(err) {
		t.Fatal("无延后项时不应生成清单")
	}
}

func TestInstallReadWriteDeferredAndPrompt(t *testing.T) {
	root := t.TempDir()
	stage := filepath.Join(root, "stage")
	install := filepath.Join(root, "install")
	src := stageFile(t, stage, "busy.dll", "new")
	dst := filepath.Join(install, "busy.dll")
	stageFile(t, install, "busy.dll", "old")

	probe := &fakeProbe{
		modes:   map[string]Mode{dst: ModeReadWrite},
		holders: map[string][]Holder{dst: {{PID: 7, Name: "worker", Access: "rw"}, {PID: 9, Name: "helper", Access: "rw"}}},
	}
	notifier := &recordingNotifier{}
	in := newInstaller(t, probe, filepath.Join(root, "pending.json"), notifier)
	rep, err := in.Install([]FileOp{{Src: src, Dst: dst}})
	if err != nil {
		t.Fatalf("安装不应回滚，应延后: %v", err)
	}
	if notifier.calls != 1 || len(notifier.procs) != 2 {
		t.Fatalf("应提示两个相关进程，实际 calls=%d procs=%v", notifier.calls, notifier.procs)
	}
	if len(rep.Deferred) != 1 || !rep.RebootNeed || len(rep.Swapped) != 0 {
		t.Fatalf("读写占用应延后且不热替换: %+v", rep)
	}
	// 旧文件保持不动，暂存新文件仍在。
	if data, _ := os.ReadFile(dst); string(data) != "old" {
		t.Fatalf("延后文件不得被改动，内容 %q", data)
	}
	pending, err := ReadJournal(filepath.Join(root, "pending.json"))
	if err != nil {
		t.Fatalf("延后清单应已落盘: %v", err)
	}
	if len(pending.Ops) != 1 || pending.Ops[0].Dst != dst {
		t.Fatalf("清单内容不对: %+v", pending)
	}
}

func TestInstallPromptClosedRechecksAndSwaps(t *testing.T) {
	root := t.TempDir()
	stage := filepath.Join(root, "stage")
	install := filepath.Join(root, "install")
	src := stageFile(t, stage, "busy.dll", "new")
	dst := filepath.Join(install, "busy.dll")
	stageFile(t, install, "busy.dll", "old")

	probe := &fakeProbe{modes: map[string]Mode{dst: ModeReadWrite}}
	notifier := &recordingNotifier{
		closed:  true,
		onClose: func() { probe.modes[dst] = ModeFree }, // 用户关闭后释放
	}
	in := newInstaller(t, probe, filepath.Join(root, "pending.json"), notifier)
	rep, err := in.Install([]FileOp{{Src: src, Dst: dst}})
	if err != nil {
		t.Fatalf("关闭后复测应成功: %v", err)
	}
	if !rep.Closed || rep.RebootNeed || len(rep.Deferred) != 0 {
		t.Fatalf("用户已关闭进程，不应再延后: %+v", rep)
	}
	if data, _ := os.ReadFile(dst); string(data) != "new" {
		t.Fatalf("复测释放后应热替换，内容 %q", data)
	}
}

func TestApplyPendingAfterReboot(t *testing.T) {
	root := t.TempDir()
	stage := filepath.Join(root, "stage")
	install := filepath.Join(root, "install")
	src := stageFile(t, stage, "busy.dll", "new")
	dst := filepath.Join(install, "busy.dll")
	stageFile(t, install, "busy.dll", "old")
	journal := filepath.Join(root, "pending.json")

	// 首装：读写占用，落盘延后。
	probe1 := &fakeProbe{modes: map[string]Mode{dst: ModeReadWrite}}
	in1 := newInstaller(t, probe1, journal, nil)
	if _, err := in1.Install([]FileOp{{Src: src, Dst: dst}}); err != nil {
		t.Fatal(err)
	}

	// 重启：新实例、占用已释放，按清单续装。
	probe2 := &fakeProbe{modes: map[string]Mode{}}
	in2 := newInstaller(t, probe2, journal, nil)
	done, remain, err := in2.ApplyPending()
	if err != nil {
		t.Fatalf("重启后续装失败: %v", err)
	}
	if len(done) != 1 || len(remain) != 0 {
		t.Fatalf("应全部完成，done=%v remain=%v", done, remain)
	}
	if data, _ := os.ReadFile(dst); string(data) != "new" {
		t.Fatalf("续装未替换文件，内容 %q", data)
	}
	if _, err := os.Stat(journal); !os.IsNotExist(err) {
		t.Fatal("全部完成后清单应删除")
	}
}

func TestApplyPendingStillBusyRewritesJournal(t *testing.T) {
	root := t.TempDir()
	src := stageFile(t, root, "stage/busy.dll", "new")
	dst := filepath.Join(root, "install", "busy.dll")
	stageFile(t, root, "install/busy.dll", "old")
	journal := filepath.Join(root, "pending.json")
	if err := WriteJournal(journal, Pending{Ops: []PendingOp{{Src: src, Dst: dst}}}); err != nil {
		t.Fatal(err)
	}

	// 重启后仍被占用：保留并重写清单，attempts 累加。
	probe := &fakeProbe{modes: map[string]Mode{dst: ModeReadWrite}}
	in := newInstaller(t, probe, journal, nil)
	done, remain, err := in.ApplyPending()
	if err != nil {
		t.Fatal(err)
	}
	if len(done) != 0 || len(remain) != 1 {
		t.Fatalf("顽固占用应留在清单，done=%v remain=%v", done, remain)
	}
	pending, err := ReadJournal(journal)
	if err != nil {
		t.Fatalf("清单不应丢失: %v", err)
	}
	if pending.Attempts != 1 || len(pending.Ops) != 1 {
		t.Fatalf("应记录一次续装尝试并保留任务: %+v", pending)
	}
	if data, _ := os.ReadFile(dst); string(data) != "old" {
		t.Fatal("未完成的文件不得被改动")
	}
}

func TestJournalSurvivesNewInstance(t *testing.T) {
	root := t.TempDir()
	journal := filepath.Join(root, "nested", "pending.json")
	want := Pending{CreatedAt: "2026-12-08T00:00:00Z", Attempts: 2, Ops: []PendingOp{
		{Src: "/stage/a", Dst: "/lib/a"},
		{Src: "/stage/b", Dst: "/lib/b"},
	}}
	if err := WriteJournal(journal, want); err != nil {
		t.Fatal(err)
	}
	got, err := ReadJournal(journal) // 模拟重启后的新进程读盘
	if err != nil {
		t.Fatal(err)
	}
	if got.CreatedAt != want.CreatedAt || got.Attempts != 2 || len(got.Ops) != 2 {
		t.Fatalf("清单持久化内容不对: %+v", got)
	}
	if err := WriteJournal(journal, Pending{}); err == nil {
		t.Fatal("空清单写入应被拒绝")
	}
}

func TestInstallRejectsMissingStaging(t *testing.T) {
	root := t.TempDir()
	probe := &fakeProbe{modes: map[string]Mode{}}
	in := newInstaller(t, probe, filepath.Join(root, "pending.json"), nil)
	if _, err := in.Install([]FileOp{{Src: filepath.Join(root, "no-such-file"), Dst: filepath.Join(root, "dst")}}); err == nil {
		t.Fatal("暂存文件缺失应在动刀前报错，不得产生半装")
	}
}

func TestNewRejectsBadConfig(t *testing.T) {
	if _, err := New(Config{}); err == nil {
		t.Fatal("缺 probe 与清单路径应报错")
	}
	ops := []FileOp{{Src: "a", Dst: "b"}, {Src: "c", Dst: "b"}}
	probe := &fakeProbe{modes: map[string]Mode{}}
	in, _ := New(Config{Probe: probe, JournalPath: filepath.Join(t.TempDir(), "p.json")})
	if _, err := in.Install(ops); err == nil {
		t.Fatal("重复目标应报错")
	}
}

func TestHolderOrderingStable(t *testing.T) {
	// 提示进程列表按 PID 排序，保证用户看到的顺序稳定。
	root := t.TempDir()
	src := stageFile(t, root, "stage/x", "new")
	dst := filepath.Join(root, "install", "x")
	stageFile(t, root, "install/x", "old")
	probe := &fakeProbe{
		modes: map[string]Mode{dst: ModeReadWrite},
		holders: map[string][]Holder{dst: {
			{PID: 30, Name: "c", Access: "rw"},
			{PID: 10, Name: "a", Access: "rw"},
			{PID: 20, Name: "b", Access: "rw"},
		}},
	}
	notifier := &recordingNotifier{}
	in := newInstaller(t, probe, filepath.Join(root, "p.json"), notifier)
	if _, err := in.Install([]FileOp{{Src: src, Dst: dst}}); err != nil {
		t.Fatal(err)
	}
	pids := make([]int, len(notifier.procs))
	for i, p := range notifier.procs {
		pids[i] = p.PID
	}
	if !sort.IntsAreSorted(pids) {
		t.Fatalf("提示进程应按 PID 排序，实际 %v", pids)
	}
}
