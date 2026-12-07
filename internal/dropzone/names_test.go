package dropzone

import "testing"

func TestCaseSensitiveForGOOS(t *testing.T) {
	cases := map[string]bool{
		"linux":   true,
		"Linux":   true,
		"freebsd": true,
		"openbsd": true,
		"darwin":  false, // macOS 默认卷不区分大小写
		"windows": false,
		"Windows": false,
	}
	for goos, want := range cases {
		if got := CaseSensitiveForGOOS(goos); got != want {
			t.Errorf("GOOS=%s 大小写敏感=%v，want %v", goos, got, want)
		}
	}
}

func TestSameNamePlatformRules(t *testing.T) {
	pairs := []struct {
		a, b string
	}{
		{"Photo.JPG", "photo.jpg"},
		{"Report.PDF", "report.pdf"},
		{"报告.PDF", "报告.pdf"},
	}
	for _, p := range pairs {
		if SameName(p.a, p.b, true) {
			t.Errorf("区分大小写时 %q 与 %q 不应同名", p.a, p.b)
		}
		if !SameName(p.a, p.b, false) {
			t.Errorf("不区分大小写时 %q 与 %q 应同名", p.a, p.b)
		}
		if !CaseVariant(p.a, p.b, false) {
			t.Errorf("%q 与 %q 应识别为仅大小写差异", p.a, p.b)
		}
	}
	if !SameName("/x/y/clip.mp4", "/z/w/CLIP.MP4", false) {
		t.Fatal("应按基名比较且不区分大小写")
	}
	if SameName("a.txt", "b.txt", false) {
		t.Fatal("不同基名不应判同名")
	}
}

func TestCaseModeResolution(t *testing.T) {
	if !CaseSensitive.CaseSensitive() {
		t.Fatal("sensitive 模式必须区分")
	}
	if CaseInsensitive.CaseSensitive() {
		t.Fatal("insensitive 模式必须不区分")
	}
	if !CaseAuto.Valid() || !CaseSensitive.Valid() || !CaseInsensitive.Valid() {
		t.Fatal("内置模式都应合法")
	}
	if (CaseMode("weird")).Valid() {
		t.Fatal("非法模式不应通过校验")
	}
}

func TestUniqueName(t *testing.T) {
	taken := map[string]bool{
		NameKey("a.jpg", true):       true,
		NameKey("a (1).jpg", true):   true,
		NameKey("a (2).jpg", true):   true,
		NameKey("REPORT.PDF", false): true, // 不区分大小写时占用键已折叠
	}
	take := func(key string) bool { return taken[key] }

	if got := UniqueName("b.png", take, true); got != "b.png" {
		t.Fatalf("未占用应原名返回，got %q", got)
	}
	if got := UniqueName("a.jpg", take, true); got != "a (3).jpg" {
		t.Fatalf("应递增到 (3)，got %q", got)
	}
	if got := UniqueName("report.pdf", take, false); got != "report (1).pdf" {
		t.Fatalf("大小写折叠后仍应避让，got %q", got)
	}
	// 无扩展名
	taken2 := map[string]bool{NameKey("notes", true): true}
	if got := UniqueName("notes", func(k string) bool { return taken2[k] }, true); got != "notes (1)" {
		t.Fatalf("无扩展名命名不对：%q", got)
	}
}
