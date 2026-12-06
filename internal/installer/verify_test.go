package installer

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func hashHex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func TestVerifyBytesAndEmptyPath(t *testing.T) {
	data := []byte("payload")
	if _, err := VerifyBytes(data, hashHex(data)); err != nil {
		t.Fatalf("内存校验应通过：%v", err)
	}
	if _, err := VerifyBytes(data, hashHex([]byte("other"))); !errors.Is(err, ErrChecksumMismatch) {
		t.Fatalf("内存校验不匹配应拒绝：%v", err)
	}
	if _, err := Verify("  ", hashHex(data), -1); !errors.Is(err, ErrPackageMissing) {
		t.Fatalf("空路径应按缺包处理：%v", err)
	}
}

func writePkg(t *testing.T, data string) (string, Digest) {
	t.Helper()
	p := filepath.Join(t.TempDir(), "demo.pkg")
	if err := os.WriteFile(p, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
	return p, Digest{Size: int64(len(data)), SHA256: hashHex([]byte(data))}
}

func TestVerifyGood(t *testing.T) {
	p, want := writePkg(t, "payload-v1")
	dig, err := Verify(p, want.SHA256, want.Size)
	if err != nil {
		t.Fatal(err)
	}
	if dig.SHA256 != want.SHA256 || dig.Size != want.Size {
		t.Fatalf("摘要不一致：%+v", dig)
	}
	if _, err := Verify(p, "sha256:"+want.SHA256, -1); err != nil {
		t.Fatalf("带前缀或省略大小应通过：%v", err)
	}
}

func TestVerifyCorrupted(t *testing.T) {
	p, want := writePkg(t, "payload-v1")
	if err := os.WriteFile(p, []byte("payload-v2"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := Verify(p, want.SHA256, want.Size)
	if !errors.Is(err, ErrChecksumMismatch) {
		t.Fatalf("损坏包应判定不匹配：%v", err)
	}
}

func TestVerifyMissingChecksum(t *testing.T) {
	p, _ := writePkg(t, "payload")
	if _, err := Verify(p, "", -1); !errors.Is(err, ErrChecksumMissing) {
		t.Fatalf("缺校验值应拒绝：%v", err)
	}
	if _, err := VerifyBytes([]byte("x"), ""); !errors.Is(err, ErrChecksumMissing) {
		t.Fatalf("缺校验值应拒绝：%v", err)
	}
	if _, err := Verify(p, "zzzz", -1); !errors.Is(err, ErrChecksumInvalid) {
		t.Fatalf("非法校验值应拒绝：%v", err)
	}
}

func TestVerifyRejectsSymlinkAndMissing(t *testing.T) {
	p, want := writePkg(t, "payload")
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(p, link); err != nil {
		t.Skipf("无法创建符号链接：%v", err)
	}
	if _, err := Verify(link, want.SHA256, want.Size); !errors.Is(err, ErrPackageNotFile) {
		t.Fatalf("符号链接应拒绝：%v", err)
	}
	if _, err := Verify(filepath.Join(t.TempDir(), "nope"), want.SHA256, -1); !errors.Is(err, ErrPackageMissing) {
		t.Fatalf("缺失包应拒绝：%v", err)
	}
}

func TestRetryReceiptTellsReDownload(t *testing.T) {
	r := RetryReceipt(fmt.Errorf("包装 %w", ErrChecksumMismatch))
	if !r.Reinstall || !r.Retry || r.Message != RetryPrompt {
		t.Fatalf("校验失败应提示重下且不执行：%+v", r)
	}
	r = RetryReceipt(ErrPackageMissing)
	if !r.Retry || !r.Reinstall {
		t.Fatalf("缺包应提示重下：%+v", r)
	}
}
