package redact

import (
	"strings"
	"testing"
)

func TestScrubPathHomeAndSystemRoots(t *testing.T) {
	cases := []struct{ in, want string }{
		{"/home/ys/feedback/uid-x/artifacts/shot.png", "<HOME>/shot.png"},
		{"/home/ys", "<HOME>"},
		{"/Users/alice/Documents/plan.md", "<HOME>/plan.md"},
		{`C:\Users\alice\Documents\roadmap.docx`, "<HOME>/roadmap.docx"},
		{"/usr/lib/go-1.26/src/runtime/panic.go", "<GOROOT>/src/runtime/panic.go"},
		{"/home/ys/go/pkg/mod/github.com/foo/bar@v1.2.3/x.go", "<GOMODCACHE>/github.com/foo/bar@v1.2.3/x.go"},
		{"/opt/godesktop/bin/godesktop", "<INSTALL>/bin/godesktop"},
		{"/var/log/godesktop/run.log", "/var/log/godesktop/run.log"}, // 非用户路径原样
	}
	for _, tc := range cases {
		if got := ScrubPath(tc.in); got != tc.want {
			t.Errorf("ScrubPath(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestScrubProjectPathKeepsProjectRel(t *testing.T) {
	roots := []string{"/home/ys/feedback/uidreczz28iVpXhOVcD"}
	in := "/home/ys/feedback/uidreczz28iVpXhOVcD/internal/window/window.go"
	got := ScrubProjectPath(in, roots, "godesktop")
	want := "<MODULE_ROOT>:godesktop/internal/window/window.go"
	if got != want {
		t.Fatalf("got %q want %q", got, want)
	}
	if got := ScrubProjectPath(roots[0], roots, "godesktop"); got != "<MODULE_ROOT>:godesktop" {
		t.Fatalf("root itself -> %q", got)
	}
}

func TestFrameCoordinatePreservesLocation(t *testing.T) {
	// 主模块帧：即使磁盘目录名与模块名不同，也能用包路径还原模块相对坐标。
	got := FrameCoordinate(
		"/home/ys/feedback/uidreczz28iVpXhOVcD/internal/window/window.go",
		"godesktop/internal/window", "godesktop", nil)
	if got != "internal/window/window.go" {
		t.Fatalf("main module coord = %q", got)
	}
	// 标准库帧：归一到 GOROOT 令牌并去掉 src/。
	got = FrameCoordinate("/usr/lib/go-1.26/src/runtime/panic.go", "runtime", "godesktop", nil)
	if got != "<GOROOT>/runtime/panic.go" {
		t.Fatalf("runtime coord = %q", got)
	}
	// 项目根优先。
	got = FrameCoordinate("/repo/internal/x/x.go", "godesktop/internal/x", "godesktop", []string{"/repo"})
	if got != "internal/x/x.go" {
		t.Fatalf("project coord = %q", got)
	}
}

func TestScrubTitleStripsDirectoriesKeepsBasename(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"/home/ys/feedback/uid-x/artifacts/shot.png — godesktop", "shot.png — godesktop"},
		{"/home/ys/Documents/季度汇报/方案 v3.md - 编辑器", "方案 v3.md - 编辑器"},
		{`C:\Users\alice\Documents\secret\roadmap.docx — Word`, "roadmap.docx — Word"},
		{"~/Pictures/Screenshots/shot-2026.png - 看图", "shot-2026.png - 看图"},
		{"设置", "设置"},
	}
	for _, tc := range cases {
		r := ScrubTitle(tc.in)
		if r.Text != tc.want {
			t.Errorf("ScrubTitle(%q) = %q (changed=%v), want %q", tc.in, r.Text, r.Changed, tc.want)
		}
		if strings.Contains(r.Text, "/home/") || strings.Contains(strings.ToLower(r.Text), `\users\`) {
			t.Errorf("标题仍含路径前缀：%q", r.Text)
		}
	}
}

func TestScrubTextMasksSecretsEmailAndIP(t *testing.T) {
	in := "token ghp_a1b2c3d4e5f6g7h8i9j0k1l2m3n4o5p6q7r8 mail a@b.com ip 172.28.16.42 kernel 6.18.54.1-microsoft"
	out := ScrubText(in)
	for _, leak := range []string{"ghp_a1b2", "a@b.com", "172.28.16.42"} {
		if strings.Contains(out, leak) {
			t.Errorf("脱敏后仍含 %q：%s", leak, out)
		}
	}
	if !strings.Contains(out, TokenSecret) || !strings.Contains(out, TokenEmail) || !strings.Contains(out, TokenIP) {
		t.Errorf("占位令牌缺失：%s", out)
	}
	// 内核版本号不应被当成 IP 抹掉。
	if !strings.Contains(out, "6.18.54.1-microsoft") {
		t.Errorf("内核版本被误伤：%s", out)
	}
}

func TestFindLeaksDetectsHomeAndDSN(t *testing.T) {
	leaks := FindLeaks(`{"home":"/home/ys/secret","dsn":"https://9f3a@o1.ingest.example.com/456"}`)
	kinds := map[LeakKind]int{}
	for _, l := range leaks {
		kinds[l.Kind]++
	}
	if kinds[LeakHomePath] == 0 {
		t.Fatal("应检出 home 路径")
	}
	if kinds[LeakDSN] == 0 {
		t.Fatal("应检出 DSN 凭据")
	}
}

func TestPseudonymStableAndDistinct(t *testing.T) {
	a := Pseudonym("device-1", "salt")
	b := Pseudonym("device-1", "salt")
	c := Pseudonym("device-2", "salt")
	if a != b || !strings.HasPrefix(a, "u_") {
		t.Fatalf("假名应稳定且带前缀：%q %q", a, b)
	}
	if a == c {
		t.Fatal("不同原值应得到不同假名")
	}
}
