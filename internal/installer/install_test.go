package installer

import (
	"errors"
	"testing"
)

type fakeElevator struct{ receipt Receipt }

func (f fakeElevator) Ask(ElevationRequest) Receipt { return f.receipt }

func adminOK() Elevator {
	return fakeElevator{receipt: Receipt{Attempted: true, Granted: true}}
}

func adminDenied() Elevator {
	return fakeElevator{receipt: Receipt{Attempted: true, Denied: true}}
}

func noReceipt() Elevator { return fakeElevator{receipt: Receipt{Attempted: true}} }

func silent() Elevator { return fakeElevator{} }

func TestInstallRefusesCorruptPackage(t *testing.T) {
	p, want := writePkg(t, "payload-v1")
	plans := mustPlan(t, []string{"/usr/local/bin/demo"}, Linux, "/home/u", "demo")
	ran := 0
	in := &Installer{
		Account:  Standard,
		Elevator: adminDenied(),
		Run:      func(PathPlan) error { ran++; return nil },
	}
	res := in.Install(p, hashHex([]byte("payload-v2")), want.Size, plans)
	if !res.Refused || ran != 0 {
		t.Fatalf("损坏包不应执行任何安装：refused=%v ran=%d", res.Refused, ran)
	}
	if !res.Refresh.Retry || !res.Refresh.Reinstall || res.Refresh.Message != RetryPrompt {
		t.Fatalf("应提示重下：%+v", res.Refresh)
	}
}

func TestStandardUserDowngradesToUserDir(t *testing.T) {
	p, want := writePkg(t, "payload")
	plans := mustPlan(t, []string{"/usr/local/bin/demo", "/opt/demo"}, Linux, "/home/u", "demo")
	var targets []string
	in := &Installer{
		Account:  Standard,
		Elevator: adminDenied(),
		Run:      func(plan PathPlan) error { targets = append(targets, plan.To); return nil },
	}
	res := in.Install(p, want.SHA256, want.Size, plans)
	if len(res.Installed) != 2 {
		t.Fatalf("两条机器级路径都应降级成功：%+v", res)
	}
	if !res.Restart || res.Prompt != RestartPrompt {
		t.Fatalf("降级安装完成后应提示重启：%+v", res)
	}
	for _, s := range res.Steps {
		if s.Wing != WingUser || !s.Installed {
			t.Fatalf("降级后应走用户路径：%+v", s)
		}
		if s.Elevation == nil || !s.Elevation.Denied || s.Receipt.Message != "提权请求被拒绝" {
			t.Fatalf("应保留提权被拒回执：%+v", s)
		}
	}
}

func TestAdminInstallsMachinePath(t *testing.T) {
	p, want := writePkg(t, "payload")
	plans := mustPlan(t, []string{"/usr/local/bin/demo"}, Linux, "/home/u", "demo")
	var got PathPlan
	in := &Installer{
		Account:  Admin,
		Elevator: adminOK(),
		Run:      func(plan PathPlan) error { got = plan; return nil },
	}
	res := in.Install(p, want.SHA256, want.Size, plans)
	if len(res.Installed) != 1 || res.Installed[0] != "/usr/local/bin/demo" {
		t.Fatalf("管理员应直接装到机器级路径：%+v", res)
	}
	if res.Restart || res.Steps[0].Wing != WingElevated || got.To != got.From {
		t.Fatalf("管理员安装不应降级或重启：%+v", res)
	}
	if !res.Steps[0].Receipt.Responded() {
		t.Fatalf("提权成功也应有回执：%+v", res.Steps[0].Receipt)
	}
}

func TestNoReceiptCountsSilentAndDowngrades(t *testing.T) {
	p, want := writePkg(t, "payload")
	plans := mustPlan(t, []string{"/usr/local/bin/demo"}, Linux, "/home/u", "demo")
	for name, el := range map[string]Elevator{
		"zero":       silent(),
		"no-answer":  noReceipt(),
		"no-channel": nil,
	} {
		in := &Installer{Account: Standard, Elevator: el, Run: func(PathPlan) error { return nil }}
		res := in.Install(p, want.SHA256, want.Size, plans)
		if len(res.Installed) != 1 {
			t.Fatalf("%s：无回执应降级并安装成功：%+v", name, res)
		}
		if !res.Steps[0].Elevation.Silent {
			t.Fatalf("%s：无回执应标记为静默：%+v", name, res.Steps[0])
		}
		if res.Steps[0].Elevation.Message != NoReceiptMessage || res.Steps[0].Receipt.Message != NoReceiptMessage {
			t.Fatalf("%s：应给出说明：%+v", name, res.Steps[0])
		}
	}
}

func TestNoDowngradeTargetReportsElevationFailure(t *testing.T) {
	p, want := writePkg(t, "payload")
	plan := PathPlan{From: "/mnt/app", To: "/mnt/app", Scope: ScopeMachine, NeedsElevation: true, Downgraded: false}
	in := &Installer{Account: Standard, Elevator: adminDenied(), Run: func(PathPlan) error { return nil }}
	res := in.Install(p, want.SHA256, want.Size, []PathPlan{plan})
	if len(res.Installed) != 0 {
		t.Fatalf("无可降级目标不应安装：%+v", res)
	}
	if !errors.Is(res.Steps[0].Err, ErrElevationUnavailable) || !res.Steps[0].Elevation.Denied {
		t.Fatalf("应回报提权被拒：%+v", res.Steps[0])
	}
}

func TestUserPathFailureIsNotSilent(t *testing.T) {
	p, want := writePkg(t, "payload")
	plans := mustPlan(t, []string{"/home/u/.local/bin/demo"}, Linux, "/home/u", "demo")
	in := &Installer{Account: Standard, Run: func(PathPlan) error { return errors.New("磁盘满") }}
	res := in.Install(p, want.SHA256, want.Size, plans)
	if res.Steps[0].Installed || res.Steps[0].Err == nil {
		t.Fatalf("用户路径失败应回报错误：%+v", res.Steps[0])
	}
	m := Tallies([]Result{res})
	if m.Standard.Silent != 0 || m.Standard.Failed != 1 {
		t.Fatalf("用户路径失败不属于静默失败：%+v", m)
	}
}

func TestMetricsSeparateAccountAndWing(t *testing.T) {
	p, want := writePkg(t, "payload")
	plans := mustPlan(t, []string{"/usr/local/bin/demo", "/home/u/.local/bin/demo"}, Linux, "/home/u", "demo")
	results := []Result{
		(&Installer{Account: Admin, Elevator: adminDenied(), Run: failAll}).Install(p, want.SHA256, want.Size, plans),
		(&Installer{Account: Standard, Elevator: adminOK(), Run: failAll}).Install(p, want.SHA256, want.Size, plans),
	}
	m := Tallies(results)
	if m.Total().Total != 4 {
		t.Fatalf("应有四次尝试：%+v", m)
	}
	if m.Standard.Failed != 2 || m.Admin.Failed != 2 {
		t.Fatalf("统计不对：%+v", m)
	}
	if m.Standard.Elevated != 1 || m.Standard.User != 1 {
		t.Fatalf("两条权限路径应各计一次：%+v", m.Standard)
	}
	if m.Standard.Silent != 0 {
		t.Fatalf("有回执的失败不算静默：%+v", m.Standard)
	}
}

func failAll(PathPlan) error { return errors.New("写入失败") }
