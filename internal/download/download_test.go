package download

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"testing"
)

const testSHA = "sha256:test"

func sha256Hex(b []byte) string { return fmt.Sprintf("%x", sha256.Sum256(b)) }

func mustSession(t *testing.T, size int64, chunk int) *Session {
	t.Helper()
	s, err := NewSession("1.2.0", size, testSHA, chunk)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func verifyN(t *testing.T, s *Session, n int) {
	t.Helper()
	for i := 0; i < n; i++ {
		if err := s.MarkVerified(s.Chunks()[i]); err != nil {
			t.Fatalf("分片 %d 校验失败：%v", i, err)
		}
	}
}

func TestChunkGrid(t *testing.T) {
	s := mustSession(t, 1_000_000, 300_000)
	cs := s.Chunks()
	if len(cs) != 4 {
		t.Fatalf("分片数不对：%d", len(cs))
	}
	if cs[0].Start != 0 || cs[0].End != 300_000 {
		t.Fatalf("首片不对：%+v", cs[0])
	}
	last := cs[len(cs)-1]
	if last.Start != 900_000 || last.End != 1_000_000 {
		t.Fatalf("末片应被裁到包尾：%+v", last)
	}
	if err := s.MarkVerified(Chunk{Index: 0, Start: 0, End: 299_999}); err == nil {
		t.Fatal("与网格不符的分片应拒绝")
	}
}

func TestProgressAlignedNoBoundaryLoss(t *testing.T) {
	s := mustSession(t, 1_000_000, 128*1024)
	if !s.Aligned() {
		t.Fatal("128KiB 应是 4KiB 的整数倍")
	}
	verifyN(t, s, 5)
	p := s.Progress()
	if p.VerifiedBytes != 655_360 {
		t.Fatalf("可跳过字节不对：%d", p.VerifiedBytes)
	}
	if p.BoundaryLostBytes != 0 {
		t.Fatalf("对齐时不应丢边界：%d", p.BoundaryLostBytes)
	}
	if p.RedownloadChunks != s.ChunkCount()-5 {
		t.Fatalf("重下分片数不对：%d", p.RedownloadChunks)
	}
}

func TestProgressUnalignedBoundaryLoss(t *testing.T) {
	s := mustSession(t, 1_000_000, 300_000)
	verifyN(t, s, 2)
	p := s.Progress()
	// 分片 0+1 校验到 600000，但块 146 跨在 600000 上，整块要重下。
	if p.VerifiedChunkBytes != 600_000 {
		t.Fatalf("已校验分片字节不对：%d", p.VerifiedChunkBytes)
	}
	if p.VerifiedBytes != 598_016 {
		t.Fatalf("块对齐后可跳过字节不对：%d", p.VerifiedBytes)
	}
	if p.BoundaryLostBytes != 1_984 {
		t.Fatalf("边界重下字节不对：%d", p.BoundaryLostBytes)
	}
}

func TestCompareSeventyPercentSaved(t *testing.T) {
	// 十个分片，断网前有七个校验通过；只记偏移的版本整包重下。
	s := mustSession(t, 1_000_000, 100_000)
	verifyN(t, s, 7)
	_ = s.Offline()

	c := s.Compare()
	if c.OffsetOnly.RedownloadBytes != s.Size() {
		t.Fatalf("只记偏移应整包重下：%d", c.OffsetOnly.RedownloadBytes)
	}
	if c.Chunked.RedownloadChunks != 3 {
		t.Fatalf("记分片应只重下 3 片，实为 %d", c.Chunked.RedownloadChunks)
	}
	if c.SavedBytes != 696_320 {
		t.Fatalf("省下字节不对：%d", c.SavedBytes)
	}
	if got := c.SavedRatio; got < 0.69 || got > 0.70 {
		t.Fatalf("省下比例应约七成，实为 %.4f", got)
	}
	if c.WholeVerifySaved != 1 {
		t.Fatalf("整包校验次数差不对：%d", c.WholeVerifySaved)
	}
}

func TestRedownloadChunkSet(t *testing.T) {
	s := mustSession(t, 1_000_000, 100_000)
	verifyN(t, s, 7)
	got := s.RedownloadChunks()
	if len(got) != 3 {
		t.Fatalf("重下集合大小不对：%d", len(got))
	}
	want := []Chunk{
		{Index: 7, Start: 700_000, End: 800_000},
		{Index: 8, Start: 800_000, End: 900_000},
		{Index: 9, Start: 900_000, End: 1_000_000},
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("重下集合第 %d 片不对：%+v", i, got[i])
		}
	}
}

func TestCheckIdentityRejectsReplacedPackage(t *testing.T) {
	s := mustSession(t, 1_000_000, DefaultChunk)
	if err := s.CheckIdentity(1_000_000, testSHA); err != nil {
		t.Fatalf("同包应放行：%v", err)
	}
	if err := s.CheckIdentity(1_000_001, testSHA); err == nil {
		t.Fatal("长度变化应识别为替换")
	}
	if err := s.CheckIdentity(1_000_000, "other"); err == nil {
		t.Fatal("摘要变化应识别为替换")
	}
}

func TestVerifyWhole(t *testing.T) {
	body := bytes.Repeat([]byte("x"), 300_000)
	s, err := NewSession("1.2.0", int64(len(body)), sha256Hex(body), DefaultChunk)
	if err != nil {
		t.Fatal(err)
	}
	n, sum, err := s.VerifyWhole(bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if n != int64(len(body)) || !s.DigestMatches(n, sum) {
		t.Fatalf("整包校验不一致：n=%d sum=%s", n, sum)
	}
	if s.DigestMatches(n, testSHA) {
		t.Fatal("摘要不同应判定不一致")
	}
}

func TestSetChunkSizeKeepsCovered(t *testing.T) {
	s := mustSession(t, 1_000_000, 100_000)
	verifyN(t, s, 7)
	if err := s.SetChunkSize(50_000); err != nil {
		t.Fatal(err)
	}
	// 细分后，原已校验的 700000 字节应全部保留。
	if p := s.Progress(); p.VerifiedChunkBytes != 700_000 {
		t.Fatalf("换细网格应保留已校验字节：%d", p.VerifiedChunkBytes)
	}
	if err := s.SetChunkSize(400_000); err != nil {
		t.Fatal(err)
	}
	// 换粗网格时跨边界的旧分片不能算数，只剩 [0,400000) 覆盖的部分。
	// 400000-500000 与旧分片 [400000,700000) 的剩余部分不重合，整段都不算。
	if p := s.Progress(); p.VerifiedChunkBytes != 400_000 {
		t.Fatalf("换粗网格应只保留被完整覆盖的前 400000 字节：%d", p.VerifiedChunkBytes)
	}
	cs := s.Chunks()
	if cs[0].End != 400_000 {
		t.Fatalf("换粗网格后首片不对：%+v", cs[0])
	}
}
