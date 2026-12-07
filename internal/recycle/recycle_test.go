package recycle

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestMoveInListRestoreExact(t *testing.T) {
	root := t.TempDir()
	bin, err := New(filepath.Join(root, "recycle"))
	if err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(root, "drop", "old.txt")
	writeFile(t, target, "旧文件内容")

	e, err := bin.MoveIn(target)
	if err != nil {
		t.Fatal(err)
	}
	if e.ID == "" || e.Name != "old.txt" || e.OriginalPath != target {
		t.Fatalf("回收记录不对：%+v", e)
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatal("旧文件应已离开原位置")
	}
	if got := readFile(t, e.RecyclePath); got != "旧文件内容" {
		t.Fatalf("回收区内内容不对：%q", got)
	}
	list := bin.List()
	if len(list) != 1 || list[0].ID != e.ID {
		t.Fatalf("清单应为 1 条：%+v", list)
	}

	// 原位置空闲：一键找回应回到原始路径。
	gotPath, err := bin.Restore(e.ID)
	if err != nil {
		t.Fatal(err)
	}
	if gotPath != target {
		t.Fatalf("应恢复到原路径 %s，got %s", target, gotPath)
	}
	if readFile(t, target) != "旧文件内容" {
		t.Fatal("找回内容不对")
	}
	got, _ := bin.Get(e.ID)
	if !got.Restored || got.RestorePath != target {
		t.Fatalf("恢复标记不对：%+v", got)
	}
	// 重复找回幂等。
	if p, err := bin.Restore(e.ID); err != nil || p != target {
		t.Fatalf("重复找回应幂等：%s %v", p, err)
	}
}

func TestRestoreWithOccupiedTargetUsesSuffix(t *testing.T) {
	root := t.TempDir()
	bin, _ := New(filepath.Join(root, "recycle"))
	target := filepath.Join(root, "drop", "report.pdf")
	writeFile(t, target, "旧版报告")
	e, err := bin.MoveIn(target)
	if err != nil {
		t.Fatal(err)
	}
	// 覆盖后新文件占据原位置。
	writeFile(t, target, "新版报告")

	gotPath, err := bin.Restore(e.ID)
	if err != nil {
		t.Fatal(err)
	}
	if gotPath == target {
		t.Fatal("原位置被占时不能覆盖当前文件")
	}
	if !strings.Contains(filepath.Base(gotPath), "恢复") || !strings.HasSuffix(gotPath, ".pdf") {
		t.Fatalf("恢复落点应带恢复后缀且保留扩展名：%s", gotPath)
	}
	if readFile(t, target) != "新版报告" {
		t.Fatal("当前新文件不应被破坏")
	}
	if readFile(t, gotPath) != "旧版报告" {
		t.Fatal("找回的旧文件内容不对")
	}
}

func TestManifestReloadAndPurge(t *testing.T) {
	root := t.TempDir()
	binDir := filepath.Join(root, "recycle")
	bin, err := New(binDir)
	if err != nil {
		t.Fatal(err)
	}
	t1 := filepath.Join(root, "a.txt")
	t2 := filepath.Join(root, "b.txt")
	writeFile(t, t1, "a")
	writeFile(t, t2, "b")
	e1, _ := bin.MoveIn(t1)
	if _, err := bin.MoveIn(t2); err != nil {
		t.Fatal(err)
	}

	// 重新打开：清单与条目应恢复。
	bin2, err := New(binDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(bin2.List()) != 2 {
		t.Fatalf("重开后应有 2 条记录，got %d", len(bin2.List()))
	}
	if _, err := bin2.Get(e1.ID); err != nil {
		t.Fatalf("条目应可按 ID 取出：%v", err)
	}

	if err := bin2.Purge(e1.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := bin2.Get(e1.ID); err == nil {
		t.Fatal("Purge 后记录应消失")
	}
	if _, err := os.Stat(e1.RecyclePath); !os.IsNotExist(err) {
		t.Fatal("Purge 应删除回收文件")
	}
	n, err := bin2.Empty()
	if err != nil || n != 1 {
		t.Fatalf("Empty 应清掉剩余 1 条：n=%d err=%v", n, err)
	}
	if len(bin2.List()) != 0 {
		t.Fatal("清空后清单应为空")
	}
}

func TestMoveInMissingAndBadRoot(t *testing.T) {
	bin, err := New(filepath.Join(t.TempDir(), "bin"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := bin.MoveIn(filepath.Join(t.TempDir(), "nope.txt")); err == nil {
		t.Fatal("回收不存在的文件应报错")
	}
	if _, err := New(""); err == nil {
		t.Fatal("空回收根目录应报错")
	}
	if _, err := bin.Restore("does-not-exist"); err == nil {
		t.Fatal("恢复未知条目应报错")
	}
}
