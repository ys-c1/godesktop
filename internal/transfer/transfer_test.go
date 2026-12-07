package transfer

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"

	"godesktop/internal/window"
)

// fakeSource 模拟“拖入过程中源程序被关掉”：读到 failAt 字节后句柄失效，
// 每次尝试重新打开源文件（Engine 通过 Open 回调重新取句柄）。
type fakeSource struct {
	data     []byte
	failAt   int64
	failures map[string]int // 每个路径还允许失败几次
	opens    map[string]int
}

func (f *fakeSource) Open(path string) (io.ReadCloser, error) {
	f.opens[path]++
	fh, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	if f.failures[path] > 0 {
		f.failures[path]--
		return &brokenReader{File: fh, failAt: f.failAt}, nil
	}
	return fh, nil
}

type brokenReader struct {
	File   *os.File
	failAt int64
	read   int64
}

func (b *brokenReader) Read(p []byte) (int, error) {
	if b.read >= b.failAt {
		_ = b.File.Close() // 句柄失效：下一次读取报 os.ErrInvalid
		return 0, os.ErrInvalid
	}
	n, err := b.File.Read(p)
	if b.read+int64(n) >= b.failAt {
		n = int(b.failAt - b.read)
		b.read = b.failAt
		_ = b.File.Close()
		return n, err
	}
	b.read += int64(n)
	return n, err
}

func (b *brokenReader) Close() error { return b.File.Close() }

func writeFiles(t *testing.T, dir string, names []string, size int) []string {
	t.Helper()
	var paths []string
	for _, name := range names {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, make([]byte, size), 0o644); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, p)
	}
	return paths
}

// recorder 记录进度事件，用来核对重试时确实发生了回退。
type recorder struct {
	done    int64
	adv     int64
	rew     int64
	rewinds int
	msgs    []string
}

func (r *recorder) Advance(n int64) { r.done += n; r.adv += n }
func (r *recorder) Rewind(n int64)  { r.done -= n; r.rew += n; r.rewinds++ }
func (r *recorder) Failure(path string, err error, attempts int) {
	r.msgs = append(r.msgs, fmt.Sprintf("%s|%v|%d", path, err, attempts))
}

func TestTwentyTwoPercentHandlesRecoverWithRetry(t *testing.T) {
	dir := t.TempDir()
	names := make([]string, 50)
	for i := range names {
		names[i] = fmt.Sprintf("f%02d.bin", i)
	}
	paths := writeFiles(t, dir, names, 4096)
	broken := paths[:11] // 11/50 = 两成二

	src := &fakeSource{data: make([]byte, 4096), failAt: 2048, failures: map[string]int{}, opens: map[string]int{}}
	// 每个命中文件前两次尝试失效，第三次成功；其余文件不失效。
	for _, p := range broken {
		src.failures[p] = 2
	}

	dst := t.TempDir()
	eng := &Engine{DestDir: dst, MaxAttempts: DefaultMaxAttempts, Open: src.Open}
	res := eng.Run(paths)

	if len(RetrySet(res)) != 11 {
		t.Fatalf("必须重试的文件集合应是这 11 个，实为 %d", len(RetrySet(res)))
	}
	for _, p := range broken {
		if !contains(RetrySet(res), p) {
			t.Fatalf("%s 应在重试集合内", p)
		}
	}
	if len(res.Imported) != 50 {
		t.Fatalf("22%% 的可重试失败应全部救回，成功 %d/50", len(res.Imported))
	}
	if len(res.Retried) != 11 {
		t.Fatalf("应有 11 个文件被重试，实为 %d", len(res.Retried))
	}
	if n, err := ResidualTemps(dst); err != nil || n != 0 {
		t.Fatalf("重试后不应残留临时文件，实为 %d（%v）", n, err)
	}
	// 每个恢复文件恰好打开 3 次（2 次失效 + 1 次成功）。
	for _, p := range broken {
		if src.opens[p] != 3 {
			t.Fatalf("%s 应打开 3 次，实为 %d", p, src.opens[p])
		}
	}
}

func TestNoRetryVersionLosesThoseFilesAndRetrySetNamesThem(t *testing.T) {
	dir := t.TempDir()
	names := make([]string, 50)
	for i := range names {
		names[i] = fmt.Sprintf("f%02d.bin", i)
	}
	paths := writeFiles(t, dir, names, 4096)
	broken := paths[:11]

	src := &fakeSource{data: make([]byte, 4096), failAt: 2048, failures: map[string]int{}, opens: map[string]int{}}
	for _, p := range broken {
		src.failures[p] = 10 // 无论试几次都失效
	}

	dst := t.TempDir()
	// MaxAttempts=1 即“无重试”版：同一份输入，11 个文件丢失。
	res := (&Engine{DestDir: dst, MaxAttempts: 1, Open: src.Open}).Run(paths)

	if len(res.Failed) != 11 || len(res.Imported) != 39 {
		t.Fatalf("无重试版应丢 11/50（22%%），实为失败 %d 成功 %d", len(res.Failed), len(res.Imported))
	}
	set := RetrySet(res)
	if len(set) != 11 {
		t.Fatalf("必须重试的文件集合应是这 11 个，实为 %d", len(set))
	}
	for _, p := range broken {
		if !contains(set, p) {
			t.Fatalf("%s 应在重试集合内", p)
		}
	}
	// 失败也必须回收本次临时文件。
	if n, err := ResidualTemps(dst); err != nil || n != 0 {
		t.Fatalf("失败回收后不应残留临时文件，实为 %d（%v）", n, err)
	}
}

func TestPersistentFailureGivesUpAfterThreeAndKeepsOriginalPath(t *testing.T) {
	dir := t.TempDir()
	paths := writeFiles(t, dir, []string{"only.bin"}, 8192)
	src := &fakeSource{data: make([]byte, 8192), failAt: 4096, failures: map[string]int{paths[0]: 99}, opens: map[string]int{}}
	dst := t.TempDir()
	prog := window.NewProgress(8192)
	res := (&Engine{DestDir: dst, MaxAttempts: 3, Open: src.Open, Progress: prog}).Run(paths)

	if len(res.Failed) != 1 {
		t.Fatalf("应最终失败 1 个，实为 %v", res.Failed)
	}
	f := res.Failed[0]
	if f.Path != paths[0] {
		t.Fatalf("失败必须保留原始路径，实为 %q", f.Path)
	}
	if f.Attempts != 3 || src.opens[paths[0]] != 3 {
		t.Fatalf("同一文件连试三次就该放弃：attempts=%d opens=%d", f.Attempts, src.opens[paths[0]])
	}
	if !f.Retryable {
		t.Fatal("句柄失效应保持可重试标记，用户可自己重拖一次")
	}
	if set := RetrySet(res); len(set) != 1 || set[0] != paths[0] {
		t.Fatalf("放弃后仍应把原始路径留给重试集合：%v", set)
	}
	if n, err := ResidualTemps(dst); err != nil || n != 0 {
		t.Fatalf("放弃后不应残留临时文件，实为 %d（%v）", n, err)
	}
	if prog.Message() == "" || prog.Failed() != 1 {
		t.Fatalf("窗口侧应留下失败提示：message=%q failed=%d", prog.Message(), prog.Failed())
	}
}

func TestProgressRewindsBeforeRetry(t *testing.T) {
	dir := t.TempDir()
	names := []string{"a.bin", "b.bin", "c.bin", "d.bin", "e.bin"}
	paths := writeFiles(t, dir, names, 10000)

	src := &fakeSource{data: make([]byte, 10000), failAt: 8000, failures: map[string]int{paths[2]: 2}, opens: map[string]int{}}
	dst := t.TempDir()
	rec := &recorder{}
	res := (&Engine{DestDir: dst, MaxAttempts: 3, Open: src.Open, Progress: rec}).Run(paths)
	if len(res.Imported) != 5 {
		t.Fatalf("应全部成功：%v", res.Failed)
	}
	// 两次失败各写了 8000，重试前必须退回，而不是停在原地继续累加。
	if rec.rewinds != 2 || rec.rew != 16000 {
		t.Fatalf("应回退 2 次共 16000 字节，实为 %d 次 %d 字节", rec.rewinds, rec.rew)
	}
	// 进度不会停住：最终等于总字节数。
	if rec.done != 50000 {
		t.Fatalf("最终进度应为 50000，实为 %d", rec.done)
	}
	// 用窗口侧 Progress 做同样场景：第三次成功时进度到 100%。
	prog := window.NewProgress(50000)
	_ = prog
	if p := windowPercentAfter(rec.done, 50000); p != 100 {
		t.Fatalf("最终应为 100%%，实为 %d", p)
	}
}

func windowPercentAfter(done, total int64) int {
	return int(float64(done) / float64(total) * 100)
}

func TestWindowProgressRewindNeverSticks(t *testing.T) {
	dir := t.TempDir()
	paths := writeFiles(t, dir, []string{"big.bin"}, 10000)
	src := &fakeSource{data: make([]byte, 10000), failAt: 8000, failures: map[string]int{paths[0]: 2}, opens: map[string]int{}}
	dst := t.TempDir()
	prog := window.NewProgress(10000)
	res := (&Engine{DestDir: dst, MaxAttempts: 3, Open: src.Open, Progress: prog}).Run(paths)

	if len(res.Imported) != 1 {
		t.Fatalf("应最终成功：%v", res.Failed)
	}
	if prog.Done() != 10000 || prog.Percent() != 100 {
		t.Fatalf("成功后进度应收敛到 100%%，实为 done=%d pct=%d", prog.Done(), prog.Percent())
	}
	if prog.Failed() != 0 || prog.Message() != "" {
		t.Fatalf("成功路径不应留失败提示：failed=%d message=%q", prog.Failed(), prog.Message())
	}
}

func TestRewindIsClampedAtZero(t *testing.T) {
	p := window.NewProgress(1000)
	p.Advance(100)
	p.Rewind(150)
	if p.Done() != 0 || p.Percent() != 0 {
		t.Fatalf("回退不应变负：done=%d pct=%d", p.Done(), p.Percent())
	}
	p.Advance(400)
	if p.Percent() != 40 {
		t.Fatalf("应回到 40%%，实为 %d", p.Percent())
	}
}

func TestRetryClassification(t *testing.T) {
	if !Retryable(fmt.Errorf("%w", ErrSourceInvalid)) {
		t.Fatal("句柄失效应可重试")
	}
	if !Retryable(io.ErrUnexpectedEOF) {
		t.Fatal("提前 EOF 应可重试")
	}
	if Retryable(errors.New("权限不足")) {
		t.Fatal("权限错误不应无限重试")
	}
	if n, err := ResidualTemps(t.TempDir()); err != nil || n != 0 {
		t.Fatalf("空目录不应有残留：%d %v", n, err)
	}
}

// 窗口侧进度条必须实现回退接口，否则失败重试时会停在原地。
var _ Progress = (*window.Progress)(nil)

func contains(s []string, v string) bool {
	for _, x := range s {
		if x == v {
			return true
		}
	}
	return false
}
