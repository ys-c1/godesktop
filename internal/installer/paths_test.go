package installer

import "testing"

func mustPlan(t *testing.T, paths []string, platform Platform, home, app string) []PathPlan {
	t.Helper()
	plans, err := PlanPaths(paths, platform, home, app)
	if err != nil {
		t.Fatal(err)
	}
	return plans
}

func findPlan(plans []PathPlan, from string) PathPlan {
	for _, p := range plans {
		if p.From == from {
			return p
		}
	}
	return PathPlan{}
}

func TestUserDirPerPlatform(t *testing.T) {
	cases := []struct {
		platform Platform
		home     string
		want     string
	}{
		{Linux, "/home/u", "/home/u/.local/share/demo"},
		{Darwin, "/Users/u", "/Users/u/Library/Application Support/demo"},
		{Windows, `C:\Users\u`, `C:\Users\u\AppData\Local\Programs\demo`},
	}
	for _, c := range cases {
		got, err := UserDir(c.platform, c.home, "demo")
		if err != nil {
			t.Fatal(err)
		}
		if got != c.want {
			t.Fatalf("%s 用户目录不对：%q 期望 %q", c.platform, got, c.want)
		}
	}
	if _, err := UserDir(Linux, "relative", "demo"); err == nil {
		t.Fatal("相对用户目录应拒绝")
	}
}

func TestPlanPathsLinuxDowngrade(t *testing.T) {
	plans := mustPlan(t, []string{
		"/usr/local/bin/demo",
		"/opt/demo/demo",
		"/home/u/.local/bin/demo",
		"/etc/demo.conf",
	}, Linux, "/home/u", "demo")

	cases := []struct{ from, to string }{
		{"/usr/local/bin/demo", "/home/u/.local/bin/demo"},
		{"/opt/demo/demo", "/home/u/.local/share/demo/demo"},
		{"/home/u/.local/bin/demo", "/home/u/.local/bin/demo"},
		{"/etc/demo.conf", "/home/u/.config/demo.conf"},
	}
	for _, c := range cases {
		p := findPlan(plans, c.from)
		if p.To != c.to {
			t.Fatalf("%s 降级目标不对：%q 期望 %q", c.from, p.To, c.to)
		}
	}
	for _, p := range plans {
		userLevel := p.From == "/home/u/.local/bin/demo"
		if p.NeedsElevation && userLevel {
			t.Fatalf("用户级路径不应要求提权：%+v", p)
		}
		if !p.NeedsElevation && !userLevel {
			t.Fatalf("机器级路径应要求提权：%+v", p)
		}
	}
	if got := DowngradeSet(plans); len(got) != 3 {
		t.Fatalf("必须降级的路径应有 3 条，实为 %d", len(got))
	}
}

func TestPlanPathsWindowsDowngrade(t *testing.T) {
	plans := mustPlan(t, []string{
		`C:\Program Files\demo\demo.exe`,
		`C:\ProgramData\demo\demo.exe`,
		`C:\Users\u\AppData\Local\Programs\demo\demo.exe`,
	}, Windows, `C:\Users\u`, "demo")
	if plans[0].To != `C:\Users\u\AppData\Local\Programs\demo\demo.exe` {
		t.Fatalf("Program Files 降级不对：%q", plans[0].To)
	}
	if plans[1].To != `C:\Users\u\AppData\Local\ProgramData\demo\demo.exe` {
		t.Fatalf("ProgramData 降级不对：%q", plans[1].To)
	}
	if plans[2].NeedsElevation || plans[2].Downgraded {
		t.Fatalf("用户级路径判定不对：%+v", plans[2])
	}
}

func TestPlanPathsDarwinDowngrade(t *testing.T) {
	plans := mustPlan(t, []string{
		"/Applications/demo.app",
		"/Library/Application Support/demo",
		"/Users/u/Applications/demo.app",
	}, Darwin, "/Users/u", "demo")
	if plans[0].To != "/Users/u/Applications/demo.app" {
		t.Fatalf("Applications 降级不对：%q", plans[0].To)
	}
	if plans[1].To != "/Users/u/Library/Application Support/demo" {
		t.Fatalf("Library 降级不对：%q", plans[1].To)
	}
	if plans[2].NeedsElevation {
		t.Fatal("用户 Applications 不应要求提权")
	}
}

func TestPlanPathsRejectsRelative(t *testing.T) {
	if _, err := PlanPaths([]string{"demo"}, Linux, "/home/u", "demo"); err == nil {
		t.Fatal("相对路径应拒绝")
	}
	if _, err := PlanPaths([]string{"../../demo"}, Linux, "/home/u", "demo"); err == nil {
		t.Fatal("越级相对路径应拒绝")
	}
	if _, err := UserDir(Linux, "/home/u", "../x"); err == nil {
		t.Fatal("非法应用名应拒绝")
	}
}
