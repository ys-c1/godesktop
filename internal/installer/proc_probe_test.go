package installer

import (
	"os"
	"path/filepath"
	"testing"
)

// procFixture 是一个人造 /proc 树。
type procFixture struct {
	root   string
	target string // 被测目标文件
}

func newProcFixture(t *testing.T) *procFixture {
	t.Helper()
	root := t.TempDir()
	target := filepath.Join(root, "libapp.so")
	if err := os.WriteFile(target, []byte("so"), 0o644); err != nil {
		t.Fatal(err)
	}
	return &procFixture{root: filepath.Join(root, "proc"), target: target}
}

// pidDir 建一个进程目录。
func (f *procFixture) pidDir(t *testing.T, pid int) string {
	t.Helper()
	dir := filepath.Join(f.root, itoa(pid))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "comm"), []byte("proc-"+itoa(pid)+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

// addFD 加一个指向目标文件的 fd，flags 为八进制打开方式（0=O_RDONLY, 1=O_WRONLY, 2=O_RDWR）。
func (f *procFixture) addFD(t *testing.T, pid, fd int, flags int) {
	t.Helper()
	dir := f.pidDir(t, pid)
	fdDir := filepath.Join(dir, "fd")
	if err := os.MkdirAll(fdDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(f.target, filepath.Join(fdDir, itoa(fd))); err != nil {
		t.Fatal(err)
	}
	infoDir := filepath.Join(dir, "fdinfo")
	if err := os.MkdirAll(infoDir, 0o755); err != nil {
		t.Fatal(err)
	}
	content := "pos:\t0\nflags:\t0" + itoa(flags) + "\nmnt_id:\t1\n"
	if err := os.WriteFile(filepath.Join(infoDir, itoa(fd)), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// addMap 加一行目标文件的映射，perms 形如 "r--p" 或 "rw-p"。
func (f *procFixture) addMap(t *testing.T, pid int, perms, line string) {
	t.Helper()
	dir := f.pidDir(t, pid)
	mp := filepath.Join(dir, "maps")
	data := []byte(line)
	if prev, err := os.ReadFile(mp); err == nil {
		data = append(prev, data...)
	}
	if err := os.WriteFile(mp, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	neg := n < 0
	if neg {
		n = -n
	}
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	if neg {
		b = append([]byte{'-'}, b...)
	}
	return string(b)
}

// mapLine 拼一行符合 /proc/<pid>/maps 格式的记录，inode 取自目标文件。
func mapLine(t *testing.T, target, perms string) string {
	t.Helper()
	_, ino, err := fileIdentity(target)
	if err != nil {
		t.Fatal(err)
	}
	return "7f0000000000-7f0000100000 " + perms + " 00000000 08:01 " + itoa(int(ino)) + " " + target + "\n"
}

func TestProcProbeFree(t *testing.T) {
	fx := newProcFixture(t)
	fx.pidDir(t, 100) // 存在进程但不持有目标
	probe := NewProcProbeRoot(fx.root)
	holders, mode, err := probe.Holders(fx.target)
	if err != nil {
		t.Fatal(err)
	}
	if mode != ModeFree || len(holders) != 0 {
		t.Fatalf("无持有者应判空闲，实际 mode=%s holders=%v", mode, holders)
	}
}

func TestProcProbeReadOnlyFD(t *testing.T) {
	fx := newProcFixture(t)
	fx.addFD(t, 101, 3, 0) // O_RDONLY
	probe := NewProcProbeRoot(fx.root)
	holders, mode, err := probe.Holders(fx.target)
	if err != nil {
		t.Fatal(err)
	}
	if mode != ModeReadOnly {
		t.Fatalf("只读 fd 应判 ModeReadOnly，实际 %s", mode)
	}
	if len(holders) != 1 || holders[0].PID != 101 || holders[0].Name != "proc-101" {
		t.Fatalf("持有者信息不对: %+v", holders)
	}
	if hot, _ := Classify(mode); !hot {
		t.Fatal("只读打开应可热替换")
	}
}

func TestProcProbeReadWriteFDBlocks(t *testing.T) {
	fx := newProcFixture(t)
	fx.addFD(t, 201, 4, 0) // 只读
	fx.addFD(t, 202, 5, 2) // O_RDWR，升级为读写占用
	probe := NewProcProbeRoot(fx.root)
	_, mode, err := probe.Holders(fx.target)
	if err != nil {
		t.Fatal(err)
	}
	if mode != ModeReadWrite {
		t.Fatalf("出现可写 fd 应判读写占用，实际 %s", mode)
	}
	got, err := MustDefer([]string{fx.target}, probe)
	if err != nil || len(got) != 1 {
		t.Fatalf("读写占用必须进延后集合，got=%v err=%v", got, err)
	}
}

func TestProcProbeReadOnlyMapHotSwap(t *testing.T) {
	fx := newProcFixture(t)
	fx.addMap(t, 301, "r--p", mapLine(t, fx.target, "r--p"))
	probe := NewProcProbeRoot(fx.root)
	holders, mode, err := probe.Holders(fx.target)
	if err != nil {
		t.Fatal(err)
	}
	if mode != ModeReadOnlyMap {
		t.Fatalf("只读映射应判 ModeReadOnlyMap，实际 %s", mode)
	}
	if len(holders) != 1 || holders[0].Access != "r-map" {
		t.Fatalf("应记录映射持有者: %+v", holders)
	}
}

func TestProcProbeWritableMapBlocks(t *testing.T) {
	fx := newProcFixture(t)
	fx.addMap(t, 401, "r--p", mapLine(t, fx.target, "r--p"))
	fx.addMap(t, 401, "rw-p", mapLine(t, fx.target, "rw-p")) // 同一进程也有可写映射
	probe := NewProcProbeRoot(fx.root)
	_, mode, err := probe.Holders(fx.target)
	if err != nil {
		t.Fatal(err)
	}
	if mode != ModeReadWrite {
		t.Fatalf("可写映射应升级为读写占用，实际 %s", mode)
	}
}

func TestProcProbeMixedHoldersWorstWins(t *testing.T) {
	fx := newProcFixture(t)
	fx.addFD(t, 501, 6, 0)                                   // 只读打开
	fx.addMap(t, 502, "r--p", mapLine(t, fx.target, "r--p")) // 只读映射
	fx.addFD(t, 503, 7, 1)                                   // O_WRONLY
	probe := NewProcProbeRoot(fx.root)
	holders, mode, err := probe.Holders(fx.target)
	if err != nil {
		t.Fatal(err)
	}
	if mode != ModeReadWrite {
		t.Fatalf("混合持有应取最严格形态，实际 %s", mode)
	}
	if len(holders) != 3 {
		t.Fatalf("应聚合三个进程，实际 %d: %+v", len(holders), holders)
	}
}

func TestProcProbeMissingFileFailsSafe(t *testing.T) {
	probe := NewProcProbeRoot(filepath.Join(t.TempDir(), "proc"))
	_, mode, err := probe.Holders(filepath.Join(t.TempDir(), "absent.so"))
	if err == nil {
		t.Fatal("目标不存在应返回错误")
	}
	if mode != ModeReadWrite {
		t.Fatalf("探测失败应按阻塞形态失败安全，实际 %s", mode)
	}
}

func TestProcProbeIgnoresNonProcessEntries(t *testing.T) {
	fx := newProcFixture(t)
	// /proc 下的非数字目录（sys、net 等）不应干扰扫描。
	if err := os.MkdirAll(filepath.Join(fx.root, "sys"), 0o755); err != nil {
		t.Fatal(err)
	}
	fx.addFD(t, 601, 8, 0)
	probe := NewProcProbeRoot(fx.root)
	_, mode, err := probe.Holders(fx.target)
	if err != nil {
		t.Fatal(err)
	}
	if mode != ModeReadOnly {
		t.Fatalf("应忽略非进程目录并正确判定，实际 %s", mode)
	}
}
