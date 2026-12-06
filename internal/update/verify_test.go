package update

import (
	"archive/tar"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// smallFixture 在 dir 下构造一个两文件的合法清单树，返回清单。
func smallFixture(t *testing.T, dir string) *Manifest {
	t.Helper()
	files := map[string][]byte{
		"bin/app":       []byte("hello-app-binary"),
		"conf/app.json": []byte(`{"a":1}`),
	}
	var entries []FileEntry
	var total int64
	for rel, content := range files {
		p := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		mode := uint32(0o644)
		if rel == "bin/app" {
			mode = 0o755
		}
		if err := os.WriteFile(p, content, os.FileMode(mode)); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(p, os.FileMode(mode)); err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(content)
		entries = append(entries, FileEntry{Path: rel, Size: int64(len(content)), SHA256: hex.EncodeToString(sum[:]), Mode: mode, Critical: rel == "bin/app"})
		total += int64(len(content))
	}
	m := &Manifest{
		SchemaVersion: ManifestSchemaVersion, AppID: DefaultAppID, Version: "1.0.0",
		Platform: runtimePlatform(), EntryCount: len(entries), TotalBytes: total, Entries: entries,
	}
	if err := WriteManifest(dir, m); err != nil {
		t.Fatal(err)
	}
	// 标记（Updater 流程要求；直接校验时也写上以覆盖 marker 字段）。
	if err := WriteMarker(filepath.Join(dir, MarkerFileName), StageMarker{
		SchemaVersion: ManifestSchemaVersion, AppID: DefaultAppID, RunID: "unit",
		Version: "1.0.0", State: MarkerVerified,
	}); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestVerifyStagingAcceptsValidTree(t *testing.T) {
	dir := t.TempDir()
	m := smallFixture(t, dir)
	rep := VerifyStaging(dir, m, VerifyOptions{RequireMarker: true})
	if !rep.OK {
		t.Fatalf("合法树应通过，失败字段: %s\n%s", rep.FailedFields, rep.FailureSummary())
	}
}

// TestVerifyStagingFieldChecks 逐字段注入损坏，断言对应完整性字段被拦下——
// 这张表就是“切换前必须校验的完整性字段”的可执行清单。
func TestVerifyStagingFieldChecks(t *testing.T) {
	t.Run("content-hash", func(t *testing.T) {
		dir := t.TempDir()
		m := smallFixture(t, dir)
		if err := os.WriteFile(filepath.Join(dir, "bin", "app"), []byte("tampered"), 0o755); err != nil {
			t.Fatal(err)
		}
		rep := VerifyStaging(dir, m, VerifyOptions{})
		if rep.OK {
			t.Fatal("内容被改应校验失败")
		}
		if !hasFailedField(rep, "file:bin/app:sha256") || !hasFailedField(rep, "file:bin/app:size") {
			t.Fatalf("应失败在 size/sha256 字段，实际 %s", rep.FailedFields)
		}
	})
	t.Run("truncation", func(t *testing.T) {
		dir := t.TempDir()
		m := smallFixture(t, dir)
		if err := os.Truncate(filepath.Join(dir, "bin", "app"), 3); err != nil {
			t.Fatal(err)
		}
		rep := VerifyStaging(dir, m, VerifyOptions{})
		if rep.OK || !hasFailedField(rep, "file:bin/app:size") {
			t.Fatalf("截断应触发 size 字段失败: %s", rep.FailedFields)
		}
	})
	t.Run("missing-file", func(t *testing.T) {
		dir := t.TempDir()
		m := smallFixture(t, dir)
		if err := os.Remove(filepath.Join(dir, "conf", "app.json")); err != nil {
			t.Fatal(err)
		}
		rep := VerifyStaging(dir, m, VerifyOptions{})
		if rep.OK || !hasFailedField(rep, "file:conf/app.json:present") {
			t.Fatalf("缺文件应触发 present 失败: %s", rep.FailedFields)
		}
	})
	t.Run("extra-file", func(t *testing.T) {
		dir := t.TempDir()
		m := smallFixture(t, dir)
		if err := os.WriteFile(filepath.Join(dir, "plant.txt"), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		rep := VerifyStaging(dir, m, VerifyOptions{})
		if rep.OK || !hasFailedField(rep, "tree.noExtraFiles") {
			t.Fatalf("清单外文件应触发 noExtraFiles: %s", rep.FailedFields)
		}
	})
	t.Run("symlink", func(t *testing.T) {
		dir := t.TempDir()
		m := smallFixture(t, dir)
		if err := os.Symlink("/etc/hostname", filepath.Join(dir, "bin", "app")); err != nil {
			t.Skipf("当前环境不支持符号链接: %v", err)
		}
		rep := VerifyStaging(dir, m, VerifyOptions{})
		if rep.OK || !hasFailedField(rep, "file:bin/app:type") {
			t.Fatalf("符号链接应触发 type 失败: %s", rep.FailedFields)
		}
	})
	t.Run("mode", func(t *testing.T) {
		dir := t.TempDir()
		m := smallFixture(t, dir)
		if err := os.Chmod(filepath.Join(dir, "bin", "app"), 0o644); err != nil {
			t.Fatal(err)
		}
		rep := VerifyStaging(dir, m, VerifyOptions{})
		if rep.OK || !hasFailedField(rep, "file:bin/app:mode") {
			t.Fatalf("权限位不符应触发 mode 失败: %s", rep.FailedFields)
		}
	})
	t.Run("version-platform-schema-appid", func(t *testing.T) {
		dir := t.TempDir()
		m := smallFixture(t, dir)
		m.Version = "bad"
		m.Platform = "plan9/amd64"
		m.SchemaVersion = 42
		m.AppID = "wrong"
		rep := VerifyStaging(dir, m, VerifyOptions{RequireMarker: true})
		for _, f := range []string{"manifest.version", "manifest.platform", "manifest.schemaVersion", "manifest.appId", "stage.marker"} {
			if !hasFailedField(rep, f) {
				t.Errorf("应失败字段 %s；实际 %s", f, rep.FailedFields)
			}
		}
	})
	t.Run("count-and-total", func(t *testing.T) {
		dir := t.TempDir()
		m := smallFixture(t, dir)
		m.EntryCount = 99
		m.TotalBytes++
		rep := VerifyStaging(dir, m, VerifyOptions{})
		if !hasFailedField(rep, "manifest.entryCount") || !hasFailedField(rep, "manifest.totalBytes") {
			t.Fatalf("计数/总量字段应失败: %s", rep.FailedFields)
		}
	})
}

func hasFailedField(r *IntegrityReport, field string) bool {
	for _, f := range r.FailedFields {
		if f == field || strings.HasPrefix(f, field+":") {
			return true
		}
	}
	return false
}

func TestVerifyArchiveDigest(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "pkg.tar.gz")
	content := []byte("archive-bytes")
	sum := sha256.Sum256(content)
	want := hex.EncodeToString(sum[:])
	if err := os.WriteFile(p, content, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := VerifyArchiveDigest(p, "sha256:"+want, int64(len(content))); err != nil {
		t.Fatalf("正确摘要应通过: %v", err)
	}
	if _, err := VerifyArchiveDigest(p, want, 123); err == nil {
		t.Fatal("大小不符应失败")
	}
	if _, err := VerifyArchiveDigest(p, strings.Repeat("a", 64), int64(len(content))); err == nil {
		t.Fatal("哈希不符应失败")
	}
	if _, err := VerifyArchiveDigest(filepath.Join(dir, "missing"), want, -1); err == nil {
		t.Fatal("归档缺失应失败")
	}
}

// makeTarGz 把 src 目录内容打成 tar.gz（路径相对 src）。
func makeTarGz(t *testing.T, src, dst string) {
	t.Helper()
	out, err := os.Create(dst)
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	gz := gzip.NewWriter(out)
	tw := tar.NewWriter(gz)
	err = filepath.WalkDir(src, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if rel == "." {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		hdr, err := tar.FileInfoHeader(info, "")
		if err != nil {
			return err
		}
		hdr.Name = rel
		if d.IsDir() {
			hdr.Name += "/"
		}
		if err := tw.WriteHeader(hdr); err != nil {
			return err
		}
		if d.Type().IsRegular() {
			f, err := os.Open(p)
			if err != nil {
				return err
			}
			if _, err := io.Copy(tw, f); err != nil {
				_ = f.Close()
				return err
			}
			_ = f.Close()
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestExtractTarGzRejectsZipSlip(t *testing.T) {
	dir := t.TempDir()
	arc := filepath.Join(dir, "evil.tar.gz")
	out, err := os.Create(arc)
	if err != nil {
		t.Fatal(err)
	}
	gz := gzip.NewWriter(out)
	tw := tar.NewWriter(gz)
	hdr := &tar.Header{Name: "../escape.txt", Mode: 0o644, Size: 5, Typeflag: tar.TypeReg}
	if err := tw.WriteHeader(hdr); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write([]byte("pwned")); err != nil {
		t.Fatal(err)
	}
	_ = tw.Close()
	_ = gz.Close()
	_ = out.Close()

	dest := filepath.Join(dir, "stage")
	if err := os.MkdirAll(dest, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := ExtractTarGz(arc, dest); err == nil {
		t.Fatal("含 ../ 路径的 tar 必须被拒绝")
	}
	if _, err := os.Stat(filepath.Join(dir, "escape.txt")); !os.IsNotExist(err) {
		t.Fatalf("逃逸文件不应被写出，stat err=%v", err)
	}
}
