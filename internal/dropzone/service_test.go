package dropzone

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"godesktop/internal/recycle"
)

// newTestService 在临时目录里搭好 target + recycle + 内存/文件记忆。
func newTestService(t *testing.T, persisted bool) (*Service, string, string) {
	t.Helper()
	root := t.TempDir()
	target := filepath.Join(root, "drop")
	bin, err := recycle.New(filepath.Join(root, "recycle"))
	if err != nil {
		t.Fatal(err)
	}
	var prefs *PolicyStore
	if persisted {
		prefs = NewPolicyStore(filepath.Join(root, "drop-policy.json"))
	} else {
		prefs = NewPolicyStore("")
	}
	svc, err := NewService(ServiceConfig{TargetDir: target, Bin: bin, Prefs: prefs, CaseMode: CaseSensitive})
	if err != nil {
		t.Fatal(err)
	}
	return svc, root, target
}

func writeSrc(t *testing.T, dir, name, content string) string {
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

func readPath(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// TestThreeSameNameOverwriteRecycleAndRestore 完整复现事故并验证补救链路：
// 三个同名文件依次投放、显式覆盖 → 两次覆盖、前两个副本进入回收 →
// 在“回收窗口”里逐条一键找回，三份内容全部可恢复。
func TestThreeSameNameOverwriteRecycleAndRestore(t *testing.T) {
	svc, _, target := newTestService(t, false)
	srcA := writeSrc(t, filepath.Join(t.TempDir(), "a"), "合影.jpg", "副本A")
	srcB := writeSrc(t, filepath.Join(t.TempDir(), "b"), "合影.jpg", "副本B")
	srcC := writeSrc(t, filepath.Join(t.TempDir(), "c"), "合影.jpg", "副本C")

	rep, err := svc.Drop(DropRequest{
		Sources:  []string{srcA, srcB, srcC},
		Strategy: StrategyOverwrite,
	})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Counts.Place != 1 || rep.Counts.Replace != 2 || len(rep.Entries) != 2 {
		t.Fatalf("计数不对：%+v entries=%d", rep.Counts, len(rep.Entries))
	}
	// 目标里只剩最后一个副本 C。
	if got := readPath(t, filepath.Join(target, "合影.jpg")); got != "副本C" {
		t.Fatalf("目标最终应为 C，got %q", got)
	}
	// 回收目录里 A、B 两份旧件内容都在。
	entries := svc.Bin().List()
	if len(entries) != 2 {
		t.Fatalf("回收应有 2 条，got %d", len(entries))
	}
	contents := map[string]string{}
	for _, e := range entries {
		contents[readPath(t, e.RecyclePath)] = e.ID
	}
	if contents["副本A"] == "" || contents["副本B"] == "" {
		t.Fatalf("回收内容缺失：%v", contents)
	}

	// 模拟回收窗口“一键找回”：两条都恢复（原位置被 C 占用，自动加恢复后缀）。
	restored := map[string]string{}
	for _, e := range entries {
		path, err := svc.Bin().Restore(e.ID)
		if err != nil {
			t.Fatal(err)
		}
		restored[readPath(t, path)] = path
	}
	if restored["副本A"] == "" || restored["副本B"] == "" {
		t.Fatal("两份旧件都应能找回")
	}
	if readPath(t, filepath.Join(target, "合影.jpg")) != "副本C" {
		t.Fatal("找回过程不应破坏当前文件")
	}
	// 找回的文件确实落在磁盘上且可直接打开。
	for content, path := range restored {
		if readPath(t, path) != content {
			t.Fatalf("找回路径内容不一致：%s", path)
		}
	}
}

// TestThreeSameNameRenameKeepsAll 显式改名策略下三份并存、零覆盖。
func TestThreeSameNameRenameKeepsAll(t *testing.T) {
	svc, _, target := newTestService(t, false)
	srcs := []string{
		writeSrc(t, filepath.Join(t.TempDir(), "a"), "合影.jpg", "A"),
		writeSrc(t, filepath.Join(t.TempDir(), "b"), "合影.jpg", "B"),
		writeSrc(t, filepath.Join(t.TempDir(), "c"), "合影.jpg", "C"),
	}
	rep, err := svc.Drop(DropRequest{Sources: srcs, Strategy: StrategyRename})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Counts.Rename != 2 || rep.Counts.Replace != 0 || len(rep.Entries) != 0 {
		t.Fatalf("改名策略不应有覆盖/回收：%+v", rep.Counts)
	}
	want := map[string]string{
		"合影.jpg":     "A",
		"合影 (1).jpg": "B",
		"合影 (2).jpg": "C",
	}
	for name, content := range want {
		if got := readPath(t, filepath.Join(target, name)); got != content {
			t.Errorf("%s 内容应为 %q，got %q", name, content, got)
		}
	}
}

// TestNoPolicyReturnsNeedDecisionAndNoMutation 首次使用没有记忆时，
// 系统必须要求显式决策，且在应答前不写任何目标文件。
func TestNoPolicyReturnsNeedDecisionAndNoMutation(t *testing.T) {
	svc, _, target := newTestService(t, true) // 文件记忆但尚不存在
	// 目标里已有同名旧文件，制造真实冲突。
	writeSrc(t, target, "a.txt", "目标旧文件")
	src := writeSrc(t, t.TempDir(), "a.txt", "新文件")

	_, err := svc.Drop(DropRequest{Sources: []string{src}})
	if !errors.Is(err, ErrNeedDecision) {
		t.Fatalf("应返回 ErrNeedDecision，got %v", err)
	}
	if got := readPath(t, filepath.Join(target, "a.txt")); got != "目标旧文件" {
		t.Fatalf("待决策期间旧文件不得被改动，got %q", got)
	}
	// 规划结果里携带冲突，UI 可直接渲染对话框。
	var nd *NeedDecisionError
	if !errors.As(err, &nd) || len(nd.Plan.Asks) != 1 {
		t.Fatalf("应携带规划中的 1 个冲突：%v", err)
	}
}

// TestAskRememberThenAuto 对话框选择“改名并记住”后：
// 本批后续冲突不再询问；下一批同类型投放零弹窗、直接按记忆执行；
// 记忆已落盘，新 Service 实例也能读到。
func TestAskRememberThenAuto(t *testing.T) {
	svc, root, _ := newTestService(t, true)
	askCalls := 0
	ask := func(c Conflict) (Decision, error) {
		askCalls++
		if c.Name != "合影.jpg" {
			t.Errorf("冲突名异常：%+v", c)
		}
		return Decision{Strategy: StrategyRename, Remember: true}, nil
	}

	srcs := []string{
		writeSrc(t, filepath.Join(t.TempDir(), "a"), "合影.jpg", "A"),
		writeSrc(t, filepath.Join(t.TempDir(), "b"), "合影.jpg", "B"),
		writeSrc(t, filepath.Join(t.TempDir(), "c"), "合影.jpg", "C"),
	}
	rep, err := svc.Drop(DropRequest{Sources: srcs, Ask: ask})
	if err != nil {
		t.Fatal(err)
	}
	if askCalls != 1 {
		t.Fatalf("记住后本批应只询问 1 次，实际 %d", askCalls)
	}
	if rep.Counts.Rename != 2 || !rep.Policy.Valid() || rep.Policy.Strategy != StrategyRename {
		t.Fatalf("报告/记忆不对：counts=%+v policy=%+v", rep.Counts, rep.Policy)
	}
	if got := readPath(t, filepath.Join(svc.TargetDir(), "合影 (1).jpg")); got != "B" {
		t.Fatal("首个询问决策后的改名结果不对")
	}

	// 第二批：三个同名“周报.docx”，不带 Asker、不指定策略 → 走记忆，零询问。
	batch2 := []string{
		writeSrc(t, filepath.Join(t.TempDir(), "d"), "周报.docx", "D1"),
		writeSrc(t, filepath.Join(t.TempDir(), "e"), "周报.docx", "D2"),
		writeSrc(t, filepath.Join(t.TempDir(), "f"), "周报.docx", "D3"),
	}
	rep2, err := svc.Drop(DropRequest{Sources: batch2})
	if err != nil {
		t.Fatalf("有记忆后不应再要求决策：%v", err)
	}
	if rep2.Counts.Rename != 2 || rep2.Counts.Ask != 0 {
		t.Fatalf("记忆策略应自动改名：%+v", rep2.Counts)
	}
	if askCalls != 1 {
		t.Fatalf("第二批不应再弹窗，ask 总数仍应为 1，got %d", askCalls)
	}
	for _, name := range []string{"周报.docx", "周报 (1).docx", "周报 (2).docx"} {
		if _, err := os.Stat(filepath.Join(svc.TargetDir(), name)); err != nil {
			t.Errorf("记忆改名产物缺失 %s：%v", name, err)
		}
	}

	// 记忆文件确实落盘，新仓库实例可读取。
	prefs2 := NewPolicyStore(filepath.Join(root, "drop-policy.json"))
	p, err := prefs2.Load()
	if err != nil || !p.Valid() || p.Strategy != StrategyRename {
		t.Fatalf("记忆应跨实例持久化：%+v err=%v", p, err)
	}
}

// TestExplicitRememberPersists 直接带 Remember 的显式选择也会写入记忆。
func TestExplicitRememberPersists(t *testing.T) {
	svc, _, _ := newTestService(t, true)
	src := writeSrc(t, t.TempDir(), "x.txt", "x")
	if _, err := svc.Drop(DropRequest{Sources: []string{src}, Strategy: StrategySkip, Remember: true}); err != nil {
		t.Fatal(err)
	}
	p, err := svc.Prefs().Load()
	if err != nil || p.Strategy != StrategySkip || !p.Remember {
		t.Fatalf("显式记住失败：%+v %v", p, err)
	}
}

// TestCaseSensitivityAtFSTLevel 用真实文件验证平台规则差异：
// Linux 区分大小写时 Photo.JPG 与 photo.jpg 共存；切到不敏感规则时判冲突并改名。
func TestCaseSensitivityAtFSTLevel(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "drop-sensitive")
	bin, _ := recycle.New(filepath.Join(root, "recycle-s"))

	// 区分大小写（Linux 默认）：即使请求覆盖策略，两个名字也不构成冲突，直接并存。
	svcSensitive, err := NewService(ServiceConfig{
		TargetDir: target, Bin: bin, Prefs: NewPolicyStore(""), CaseMode: CaseSensitive,
	})
	if err != nil {
		t.Fatal(err)
	}
	writeSrc(t, target, "Photo.JPG", "旧大写")
	srcLower := writeSrc(t, filepath.Join(root, "src-lower"), "photo.jpg", "新小写")
	rep, err := svcSensitive.Drop(DropRequest{Sources: []string{srcLower}, Strategy: StrategyOverwrite})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Counts.Place != 1 || rep.Counts.Replace != 0 {
		t.Fatalf("敏感规则下应直接投放：%+v", rep.Counts)
	}
	if got := readPath(t, filepath.Join(target, "Photo.JPG")); got != "旧大写" {
		t.Fatal("大写旧文件不应被触碰")
	}
	if got := readPath(t, filepath.Join(target, "photo.jpg")); got != "新小写" {
		t.Fatal("小写新文件应并存")
	}

	// 不区分大小写（Windows/macOS 规则）：同一对名字判为冲突，改名策略保留两份。
	target2 := filepath.Join(root, "drop-insensitive")
	bin2, _ := recycle.New(filepath.Join(root, "recycle-i"))
	svcInsensitive, err := NewService(ServiceConfig{
		TargetDir: target2, Bin: bin2, Prefs: NewPolicyStore(""), CaseMode: CaseInsensitive,
	})
	if err != nil {
		t.Fatal(err)
	}
	writeSrc(t, target2, "Photo.JPG", "旧大写")
	srcLower2 := writeSrc(t, filepath.Join(root, "src-lower2"), "photo.jpg", "新小写")
	rep2, err := svcInsensitive.Drop(DropRequest{Sources: []string{srcLower2}, Strategy: StrategyRename})
	if err != nil {
		t.Fatal(err)
	}
	if rep2.Counts.Rename != 1 {
		t.Fatalf("不敏感规则下应判冲突并改名：%+v", rep2.Counts)
	}
	if got := readPath(t, filepath.Join(target2, "Photo.JPG")); got != "旧大写" {
		t.Fatal("旧名文件应保留")
	}
	if got := readPath(t, filepath.Join(target2, "photo (1).jpg")); got != "新小写" {
		t.Fatalf("改名产物内容不对，目录列表：%v", listNames(t, target2))
	}
}

func listNames(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

func mustBin(t *testing.T) *recycle.Bin {
	t.Helper()
	bin, err := recycle.New(filepath.Join(t.TempDir(), "recycle"))
	if err != nil {
		t.Fatal(err)
	}
	return bin
}

// TestNewServiceRequiresRecycle 覆盖安全依赖回收目录，缺失时拒绝构造。
func TestNewServiceRequiresRecycle(t *testing.T) {
	if _, err := NewService(ServiceConfig{TargetDir: t.TempDir()}); err == nil {
		t.Fatal("未配置回收目录应报错")
	}
	if _, err := NewService(ServiceConfig{Bin: mustBin(t)}); err == nil {
		t.Fatal("目标目录为空应报错")
	}
}
