package update

import (
	"crypto/ed25519"
	crand "crypto/rand"
	"testing"
)

func TestParseSemverAndCompare(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"1.2.0", "1.2.0", 0},
		{"v2.0.0", "1.9.9", 1},
		{"1.2.3", "1.2.4", -1},
		{"2.0.0-rc1", "2.0.0", -1},
		{"2.0.0", "2.0.0-rc1", 1},
		{"1.10.0", "1.9.9", 1}, // 数值比较而非字典序
	}
	for _, c := range cases {
		if got := CompareSemver(c.a, c.b); got != c.want {
			t.Errorf("CompareSemver(%q,%q)=%d，期望 %d", c.a, c.b, got, c.want)
		}
	}
	if _, _, _, _, ok := ParseSemver("1.2"); ok {
		t.Error("缺少补丁号应判非法")
	}
	if _, _, _, _, ok := ParseSemver("not-version"); ok {
		t.Error("非法版本应判非法")
	}
}

func TestSafeRelPath(t *testing.T) {
	good := []string{"manifest.json", "units/u000.dat", "lib/x.so", "a/b/c"}
	for _, p := range good {
		if _, err := SafeRelPath(p); err != nil {
			t.Errorf("合法路径 %q 被拒: %v", p, err)
		}
	}
	bad := []string{"", "/etc/passwd", "../evil", "a/../../b", `a\b`, "C:\\Windows\\x", "a/../b"}
	for _, p := range bad {
		if _, err := SafeRelPath(p); err == nil {
			t.Errorf("不安全路径 %q 应被拒绝", p)
		}
	}
}

func TestManifestSignRoundTrip(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(crand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	m := &Manifest{
		SchemaVersion: ManifestSchemaVersion, AppID: DefaultAppID, Version: "1.0.0",
		Platform: runtimePlatform(), EntryCount: 1, TotalBytes: 3,
		Entries: []FileEntry{{Path: "a", Size: 3, SHA256: hashBytesSHA256([]byte("abc")), Mode: 0o644}},
	}
	if err := m.ValidateStructure(DefaultAppID, runtimePlatform()); err != nil {
		t.Fatalf("结构校验失败: %v", err)
	}
	if err := m.SignManifest(priv, "k1"); err != nil {
		t.Fatal(err)
	}
	if err := m.VerifySignature(pub); err != nil {
		t.Fatalf("签名往返失败: %v", err)
	}
	// 篡改任一被签名字段都必须验签失败。
	m.Version = "1.0.1"
	if err := m.VerifySignature(pub); err == nil {
		t.Fatal("篡改版本后签名应失效")
	}
}

func TestManifestValidateStructureRejects(t *testing.T) {
	base := func() *Manifest {
		return &Manifest{
			SchemaVersion: ManifestSchemaVersion, AppID: DefaultAppID, Version: "1.0.0",
			Platform: runtimePlatform(), EntryCount: 1, TotalBytes: 3,
			Entries: []FileEntry{{Path: "a", Size: 3, SHA256: hashBytesSHA256([]byte("abc")), Mode: 0o644}},
		}
	}
	cases := map[string]func(*Manifest){
		"schema":    func(m *Manifest) { m.SchemaVersion = 2 },
		"appid":     func(m *Manifest) { m.AppID = "other" },
		"version":   func(m *Manifest) { m.Version = "x" },
		"platform":  func(m *Manifest) { m.Platform = "dos/x86" },
		"count":     func(m *Manifest) { m.EntryCount = 2 },
		"total":     func(m *Manifest) { m.TotalBytes = 99 },
		"sha":       func(m *Manifest) { m.Entries[0].SHA256 = "zz" },
		"path":      func(m *Manifest) { m.Entries[0].Path = "../x" },
		"duplicate": func(m *Manifest) { m.Entries = append(m.Entries, m.Entries[0]) },
	}
	for name, mutate := range cases {
		m := base()
		mutate(m)
		if err := m.ValidateStructure(DefaultAppID, runtimePlatform()); err == nil {
			t.Errorf("用例 %s 应被结构校验拒绝", name)
		}
	}
}
