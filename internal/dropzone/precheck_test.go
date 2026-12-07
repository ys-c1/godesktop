package dropzone

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// ---------- 语料构造 ----------

type corpusRow struct {
	name  string
	ext   string
	data  []byte
	video bool // ground truth
}

func fill(size int, b byte) []byte {
	d := make([]byte, size)
	for i := range d {
		d[i] = b
	}
	return d
}

// buildCorpus 构造确定性的正负样本，覆盖容器族、弱签名碰撞与扩展名伪装。
func buildCorpus() []corpusRow {
	ts := fill(200, 0x00)
	ts[0] = 0x47
	ts[188] = 0x47

	tsCollision := fill(200, 0x00)
	tsCollision[0] = 0x47 // 首字节恰好 0x47，但 188 处不是同步字节
	tsCollision[188] = 0x00

	mp4 := make([]byte, 40)
	copy(mp4[4:], "ftypisom")
	matroska := append([]byte{0x1A, 0x45, 0xDF, 0xA3}, fill(28, 0x01)...)
	avi := make([]byte, 40)
	copy(avi[0:], "RIFF")
	copy(avi[8:], "AVI ")
	qtMoov := make([]byte, 40)
	copy(qtMoov[4:], "moov")
	qtMdat := make([]byte, 40)
	copy(qtMdat[4:], "mdat")
	flv := append([]byte("FLV\x01\x05"), fill(27, 0x00)...)
	ps := append([]byte{0x00, 0x00, 0x01, 0xBA}, fill(28, 0x01)...)
	asf := append([]byte{0xD0, 0xCF, 0x11, 0xE0, 0xA1, 0xB1, 0x1A, 0xE1}, fill(24, 0x02)...)

	return []corpusRow{
		// 正样本：真实视频容器，部分故意带错误扩展名以暴露纯扩展名判定的漏判。
		{"mp4-正常扩展名", ".mp4", mp4, true},
		{"mp4-被改名成bin", ".bin", mp4, true},
		{"matroska-正常", ".mkv", matroska, true},
		{"matroska-无扩展名", "", matroska, true},
		{"avi-正常", ".avi", avi, true},
		{"avi-错扩展名", ".txt", avi, true},
		{"quicktime-moov", ".mov", qtMoov, true},
		{"quicktime-mdat", ".mov", qtMdat, true},
		{"flv-正常", ".flv", flv, true},
		{"mpegps-正常", ".mpg", ps, true},
		{"mpegts-正常", ".ts", ts, true},
		{"mpegts-无扩展名", "", ts, true},
		{"asf-正常", ".wmv", asf, true},

		// 负样本：ground truth 非视频。
		{"png伪装mp4", ".mp4", append([]byte{0x89, 'P', 'N', 'G'}, fill(28, 0x00)...), false},
		{"exe伪装avi", ".avi", append([]byte{'M', 'Z'}, fill(30, 0x00)...), false},
		{"随机数据伪装mp4", ".mp4", fill(128, 0xAB), false},
		{"ts弱签名碰撞", ".ts", tsCollision, false},
		{"wav伪装avi", ".avi", append(append([]byte("RIFF"), fill(4, 0x00)...), append([]byte("WAVE"), fill(28, 0x00)...)...), false},
		{"截断ftyp", ".mp4", []byte("fty"), false},
		{"纯零字节伪装mov", ".mov", make([]byte, 64), false},
		{"文本伪装mkv", ".mkv", []byte("this is just a plain text file, no magic here"), false},
	}
}

// judgeExtOnly 复刻旧版纯扩展名预检（无大小、无文件头）。
func judgeExtOnly(row corpusRow, allow map[string]bool) bool {
	return allow[row.ext]
}

// judgePrecheck 走新的流式预检路径（无信任扩展名），只看大小闸门与文件头。
func judgePrecheck(t *testing.T, c *PreChecker, row corpusRow) bool {
	t.Helper()
	r := c.CheckStream(context.Background(), bytes.NewReader(row.data), int64(len(row.data)), row.ext)
	return r.Status == StatusAccept
}

// TestMisjudgmentRates 并排核对两版误判率：扩展名版 vs 大小+文件头版。
func TestMisjudgmentRates(t *testing.T) {
	allow := map[string]bool{
		".mp4": true, ".mkv": true, ".avi": true, ".mov": true,
		".flv": true, ".wmv": true, ".mpg": true, ".ts": true,
	}
	c, err := NewPreChecker(Options{})
	if err != nil {
		t.Fatal(err)
	}
	rows := buildCorpus()

	var pos, neg int
	var falseAcceptA, falseRejectA int
	var falseAcceptB, falseRejectB int
	for _, row := range rows {
		if row.video {
			pos++
		} else {
			neg++
		}
		if !judgeExtOnly(row, allow) && row.video {
			falseRejectA++
		}
		if judgeExtOnly(row, allow) && !row.video {
			falseAcceptA++
		}
		accepted := judgePrecheck(t, c, row)
		if !accepted && row.video {
			falseRejectB++
		}
		if accepted && !row.video {
			falseAcceptB++
		}
	}

	farA := float64(falseAcceptA) / float64(neg)
	frrA := float64(falseRejectA) / float64(pos)
	farB := float64(falseAcceptB) / float64(neg)
	frrB := float64(falseRejectB) / float64(pos)

	t.Logf("语料: 正样本 %d 负样本 %d", pos, neg)
	t.Logf("A 纯扩展名预检: 误判接受 FAR=%.2f%% (%d/%d)  误判拒绝 FRR=%.2f%% (%d/%d)",
		farA*100, falseAcceptA, neg, frrA*100, falseRejectA, pos)
	t.Logf("B 大小+文件头预检: 误判接受 FAR=%.2f%% (%d/%d)  误判拒绝 FRR=%.2f%% (%d/%d)",
		farB*100, falseAcceptB, neg, frrB*100, falseRejectB, pos)
	t.Logf("差值: ΔFAR=%.2f 个百分点  ΔFRR=%.2f 个百分点",
		(farA-farB)*100, (frrA-frrB)*100)

	if farB != 0 || frrB != 0 {
		t.Fatalf("新版预检必须零误判，实际 FAR=%d FRR=%d", falseAcceptB, falseRejectB)
	}
	if falseAcceptA == 0 || falseRejectA == 0 {
		t.Fatal("旧版语料必须能观测到两类误判，否则对照不成立")
	}
}

// TestTrustedExtSkipsHead 信任扩展名命中时只做 stat，不读任何内容字节。
func TestTrustedExtSkipsHead(t *testing.T) {
	c, err := NewPreChecker(Options{TrustedExt: []string{".mp4"}})
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	// 文件头是坏的，但扩展名受信任，应跳过文件头直接放行。
	p := filepath.Join(dir, "trusted.mp4")
	if err := os.WriteFile(p, fill(64, 0x00), 0o600); err != nil {
		t.Fatal(err)
	}
	res := c.Check(p)
	if res.Status != StatusAccept || !res.HeadSkipped || res.BytesRead != 0 {
		t.Fatalf("信任扩展名应零读取放行: %+v", res)
	}

	// 大小闸门不能被信任豁免。
	big := filepath.Join(dir, "big.mp4")
	f, err := os.Create(big)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(DefaultMaxSize + 1); err != nil {
		t.Fatal(err)
	}
	f.Close()
	res = c.Check(big)
	if res.Status != StatusReject || res.BytesRead != 0 {
		t.Fatalf("超限必须零内容字节拒绝: %+v", res)
	}
}

// TestSizeGateBeforeHead 证明大小判定先于文件头：超限文件不读取内容。
func TestSizeGateBeforeHead(t *testing.T) {
	c, err := NewPreChecker(Options{MaxSize: 1024})
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	p := filepath.Join(dir, "huge.bin")
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(4 << 20); err != nil {
		t.Fatal(err)
	}
	f.Close()
	res := c.Check(p)
	if res.Status != StatusReject || res.BytesRead != 0 {
		t.Fatalf("应在 stat 阶段零读取拒绝: %+v", res)
	}
}

// TestCheckBasic 覆盖接受、坏头、空文件、目录、不存在路径。
func TestCheckBasic(t *testing.T) {
	c, err := NewPreChecker(Options{})
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()

	good := filepath.Join(dir, "a.mp4")
	mp4 := make([]byte, 40)
	copy(mp4[4:], "ftypisom")
	if err := os.WriteFile(good, mp4, 0o600); err != nil {
		t.Fatal(err)
	}
	if r := c.Check(good); r.Status != StatusAccept || r.Container != "mp4" || r.BytesRead > int64(DefaultHeadBytes) {
		t.Fatalf("正常 mp4 判定不对: %+v", r)
	}

	bad := filepath.Join(dir, "b.mp4")
	if err := os.WriteFile(bad, fill(64, 0x01), 0o600); err != nil {
		t.Fatal(err)
	}
	if r := c.Check(bad); r.Status != StatusReject {
		t.Fatalf("坏文件头必须拒绝: %+v", r)
	}

	empty := filepath.Join(dir, "c.mp4")
	if err := os.WriteFile(empty, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if r := c.Check(empty); r.Status != StatusReject {
		t.Fatalf("空文件必须拒绝: %+v", r)
	}

	if r := c.Check(filepath.Join(dir, "missing.mp4")); r.Status != StatusReject {
		t.Fatalf("不存在路径必须拒绝: %+v", r)
	}
	if r := c.Check(dir); r.Status != StatusReject {
		t.Fatalf("目录必须拒绝: %+v", r)
	}
}

// TestTSWeakSignature TS 单字节弱签名必须靠 188 字节处二次确认。
func TestTSWeakSignature(t *testing.T) {
	c, err := NewPreChecker(Options{})
	if err != nil {
		t.Fatal(err)
	}
	good := fill(200, 0x00)
	good[0], good[188] = 0x47, 0x47
	r := c.CheckStream(context.Background(), bytes.NewReader(good), int64(len(good)), ".ts")
	if r.Status != StatusAccept || r.Container != "mpeg-ts" {
		t.Fatalf("TS 正样本应通过: %+v", r)
	}

	collision := fill(200, 0x00)
	collision[0] = 0x47
	r = c.CheckStream(context.Background(), bytes.NewReader(collision), int64(len(collision)), ".ts")
	if r.Status != StatusReject {
		t.Fatalf("弱签名碰撞必须拒绝: %+v", r)
	}

	// 短于 189 字节拿不到确认字节，同样拒绝。
	short := []byte{0x47, 0x00}
	r = c.CheckStream(context.Background(), bytes.NewReader(short), 2, ".ts")
	if r.Status != StatusReject {
		t.Fatalf("短 TS 无法二次确认应拒绝: %+v", r)
	}
}

// TestStreamKnownSizeReadsHeadOnly 已知大小的流式预检在头部窗口后即出结论。
func TestStreamKnownSizeReadsHeadOnly(t *testing.T) {
	c, err := NewPreChecker(Options{})
	if err != nil {
		t.Fatal(err)
	}
	mp4 := make([]byte, 1<<20)
	copy(mp4[4:], "ftypisom")
	r := c.CheckStream(context.Background(), bytes.NewReader(mp4), int64(len(mp4)), ".mp4")
	if r.Status != StatusAccept || r.BytesRead != int64(DefaultHeadBytes) {
		t.Fatalf("已知大小应只读 %d 字节即定论，实际读 %d: %+v",
			DefaultHeadBytes, r.BytesRead, r)
	}
}

// TestStreamUnknownSizeAbortsAtLimit 大小未知时逐块累计，超限立即中止。
func TestStreamUnknownSizeAbortsAtLimit(t *testing.T) {
	c, err := NewPreChecker(Options{MaxSize: 2048})
	if err != nil {
		t.Fatal(err)
	}
	r := c.CheckStream(context.Background(), bytes.NewReader(fill(8192, 0x01)), -1, ".bin")
	if r.Status != StatusReject || r.BytesRead > 2048+streamChunk {
		t.Fatalf("未知大小流应在越过上限后立即中止: %+v", r)
	}
}

// TestFrameTimeoutDeferred 超出一帧预算必须返回 Deferred，而不是阻塞调用方。
func TestFrameTimeoutDeferred(t *testing.T) {
	c, err := NewPreChecker(Options{FrameBudget: 2 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	slow := &slowReader{delay: 50 * time.Millisecond, data: fill(4096, 0x01)}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Millisecond)
	defer cancel()
	start := time.Now()
	r := c.CheckStream(ctx, slow, -1, ".bin")
	waited := time.Since(start)
	if r.Status != StatusDeferred {
		t.Fatalf("超时应返回 Deferred: %+v", r)
	}
	if waited > 20*time.Millisecond {
		t.Fatalf("调用方被阻塞 %v，窗口会假死", waited)
	}
}

// TestCheckAsync 进度态回收后台结论。
func TestCheckAsync(t *testing.T) {
	c, err := NewPreChecker(Options{})
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	p := filepath.Join(dir, "a.mp4")
	mp4 := make([]byte, 40)
	copy(mp4[4:], "ftypisom")
	if err := os.WriteFile(p, mp4, 0o600); err != nil {
		t.Fatal(err)
	}
	ch, cancel := c.CheckAsync(p)
	defer cancel()
	select {
	case r := <-ch:
		if r.Status != StatusAccept {
			t.Fatalf("后台结论不对: %+v", r)
		}
	case <-time.After(time.Second):
		t.Fatal("后台预检未在限定时间内回传")
	}
}

// TestNewPreCheckerValidation 参数校验。
func TestNewPreCheckerValidation(t *testing.T) {
	if _, err := NewPreChecker(Options{MaxSize: -1}); err == nil {
		t.Fatal("负 MaxSize 应报错")
	}
	if _, err := NewPreChecker(Options{HeadBytes: 0, FrameBudget: 0}); err != nil {
		t.Fatalf("零值应回落默认值: %v", err)
	}
}

// TestTwoGiBSparseFile 复现事故场景：2GiB 视频必须在一帧内、只读取头部即定论。
func TestTwoGiBSparseFile(t *testing.T) {
	if testing.Short() {
		t.Skip("短模式跳过 2GiB 稀疏文件用例")
	}
	c, err := NewPreChecker(Options{})
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()

	p := filepath.Join(dir, "two-gib.mp4")
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(DefaultMaxSize); err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteAt([]byte{0, 0, 0, 0x18}, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteAt([]byte("ftypisom"), 4); err != nil {
		t.Fatal(err)
	}
	f.Close()

	res := c.Check(p)
	if res.Status != StatusAccept || res.Container != "mp4" {
		t.Fatalf("2GiB 文件预检不对: %+v", res)
	}
	if res.BytesRead > int64(DefaultHeadBytes) {
		t.Fatalf("2GiB 文件只应读取头部窗口，实际读 %d 字节", res.BytesRead)
	}
	if res.Elapsed >= c.FrameBudget() {
		t.Fatalf("预检耗时 %v 超出一帧预算 %v，界面会假死", res.Elapsed, c.FrameBudget())
	}
	t.Logf("2GiB 预检: 读取 %d 字节 / 耗时 %v / 预算 %v", res.BytesRead, res.Elapsed, c.FrameBudget())

	// 对照旧实现：整份读入会触碰 stat 大小那么多字节并等比分配内存；
	// 不在测试里真的读 2GiB（那本身就是 OOM 隐患），用文件大小做分析性对照。
	fi, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	baselineBytes := fi.Size()
	t.Logf("整份读取基线: 必须读入 %d 字节并等比分配内存；预检实际读 %d 字节，缩减 %d 倍",
		baselineBytes, res.BytesRead, baselineBytes/res.BytesRead)
	if baselineBytes <= res.BytesRead {
		t.Fatal("基线读取量应远超预检")
	}

	// 边界：2GiB+1 必须在 stat 阶段拒绝。
	over := filepath.Join(dir, "over.mp4")
	of, err := os.Create(over)
	if err != nil {
		t.Fatal(err)
	}
	if err := of.Truncate(DefaultMaxSize + 1); err != nil {
		t.Fatal(err)
	}
	of.Close()
	if r := c.Check(over); r.Status != StatusReject || r.BytesRead != 0 {
		t.Fatalf("超限文件应零读取拒绝: %+v", r)
	}
}

// TestFirstByteLatency 实测两版首字节到结论的耗时差，并附带宽模型外推。
func TestFirstByteLatency(t *testing.T) {
	if testing.Short() {
		t.Skip("短模式跳过节流读取用例")
	}
	const (
		size = 1 << 20 // 1 MiB
		rate = 4 << 20 // 4 MiB/s，模拟慢速磁盘/网络挂载
	)
	c, err := NewPreChecker(Options{})
	if err != nil {
		t.Fatal(err)
	}
	data := make([]byte, size)
	copy(data[4:], "ftypisom")

	baselineStart := time.Now()
	n, err := io.ReadAll(&throttledReader{r: bytes.NewReader(data), rate: rate})
	baseline := time.Since(baselineStart)
	if err != nil || len(n) != size {
		t.Fatalf("基线读取失败: %v len=%d", err, len(n))
	}

	preStart := time.Now()
	r := c.CheckStream(context.Background(),
		&throttledReader{r: bytes.NewReader(data), rate: rate}, size, ".mp4")
	pre := time.Since(preStart)
	if r.Status != StatusAccept || r.BytesRead != int64(DefaultHeadBytes) {
		t.Fatalf("流式预检结果不对: %+v", r)
	}

	delta := baseline - pre
	t.Logf("实测 (1MiB @4MiB/s): 整份读取 %v  预检 %v  差值 %v  预检读取 %d 字节",
		baseline, pre, delta, r.BytesRead)
	t.Logf("带宽模型（首字节耗时 = 读取字节数/带宽）:")
	t.Logf("  %8s  %12s  %14s  %14s  %10s", "大小", "带宽", "整份读取", "预检(头部32B)", "差值/卡死帧数")
	for _, s := range []int64{32 << 20, 256 << 20, DefaultMaxSize} {
		for _, bw := range []int64{50 << 20, 200 << 20} {
			full := time.Duration(float64(s) / float64(bw) * float64(time.Second))
			head := time.Duration(float64(DefaultHeadBytes) / float64(bw) * float64(time.Second))
			frames := float64(full) / float64(DefaultFrameBudget)
			t.Logf("  %8d  %8d/s  %14v  %14v  %8d 帧",
				s, bw, full.Round(time.Microsecond), head.Round(time.Nanosecond), int(frames))
		}
	}

	if pre >= DefaultFrameBudget {
		t.Fatalf("预检耗时 %v 超出一帧预算", pre)
	}
	if delta < 100*time.Millisecond {
		t.Fatalf("两版耗时差仅 %v，对照不充分", delta)
	}
}

// ---------- 辅助与基准 ----------

type slowReader struct {
	delay time.Duration
	data  []byte
	pos   int
}

func (s *slowReader) Read(p []byte) (int, error) {
	time.Sleep(s.delay)
	if s.pos >= len(s.data) {
		return 0, io.EOF
	}
	n := copy(p, s.data[s.pos:])
	s.pos += n
	return n, nil
}

type throttledReader struct {
	r    io.Reader
	rate int64 // 字节/秒
}

func (t *throttledReader) Read(p []byte) (int, error) {
	chunk := streamChunk
	if len(p) < chunk {
		chunk = len(p)
	}
	time.Sleep(time.Duration(float64(chunk) / float64(t.rate) * float64(time.Second)))
	return t.r.Read(p[:chunk])
}

func readAllBaseline(path string) (int, time.Duration, error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, 0, err
	}
	defer f.Close()
	start := time.Now()
	data, err := io.ReadAll(f)
	if err != nil {
		return 0, 0, err
	}
	return len(data), time.Since(start), nil
}

func benchFile(b *testing.B, size int64) (string, func()) {
	dir := b.TempDir()
	p := filepath.Join(dir, "bench.mp4")
	f, err := os.Create(p)
	if err != nil {
		b.Fatal(err)
	}
	if err := f.Truncate(size); err != nil {
		b.Fatal(err)
	}
	if _, err := f.WriteAt([]byte("ftyp"), 4); err != nil {
		b.Fatal(err)
	}
	f.Close()
	return p, func() {}
}

func BenchmarkPrecheckHead(b *testing.B) {
	c, _ := NewPreChecker(Options{})
	for _, size := range []int64{1 << 10, 1 << 20, DefaultMaxSize} {
		p, cleanup := benchFile(b, size)
		b.Run(fmt.Sprintf("size=%d", size), func(b *testing.B) {
			for i := 0; i < b.N; i++ {
				if r := c.Check(p); r.Status != StatusAccept {
					b.Fatalf("预检失败: %+v", r)
				}
			}
		})
		cleanup()
	}
}

func BenchmarkFullRead(b *testing.B) {
	// 不含 2GiB：整份读入该尺寸本身就是事故现场，基准不应复制 OOM；
	// 2GiB 的字节量对照在 TestTwoGiBSparseFile 里以分析方式给出。
	for _, size := range []int64{1 << 10, 1 << 20} {
		p, cleanup := benchFile(b, size)
		b.Run(fmt.Sprintf("size=%d", size), func(b *testing.B) {
			for i := 0; i < b.N; i++ {
				if n, _, err := readAllBaseline(p); err != nil || n != int(size) {
					b.Fatalf("基线读取失败: %v n=%d", err, n)
				}
			}
		})
		cleanup()
	}
}
