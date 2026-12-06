package installer

import "testing"

func TestChecklistListsDowngradePaths(t *testing.T) {
	paths, err := Checklist(Linux, "/home/u", "demo")
	if err != nil {
		t.Fatal(err)
	}
	if len(paths) != 3 {
		t.Fatalf("默认清单应有三条机器级路径需要降级，实为 %d：%+v", len(paths), paths)
	}
	for _, p := range paths {
		if !p.NeedsElevation || !p.Downgraded || p.To == p.From {
			t.Fatalf("清单项应带降级目标：%+v", p)
		}
	}
}

// 旧实现：无论账户都直接写机器级路径，提权无回执时没有任何记录。
func legacyInstall(a Account, failures map[string]bool, paths []string) []Result {
	var results []Result
	for _, p := range paths {
		res := Result{Steps: []Step{{Wing: WingElevated, Target: p}}}
		if failures[p] {
			res.Steps[0].Elevation = &Receipt{Wing: WingElevated, Silent: true}
		} else {
			res.Steps[0].Installed = true
		}
		results = append(results, res)
	}
	_ = a
	return results
}

func TestSilentFailuresConcentrateOnStandardAccount(t *testing.T) {
	paths, err := DefaultPaths(Linux, "/home/u", "demo")
	if err != nil {
		t.Fatal(err)
	}
	// 25% 静默失败：机器级路径中有一条写不进去，管理员全部成功。
	var before []Result
	machine := paths[:3]
	for i := 0; i < 12; i++ {
		if i < 3 {
			before = append(before, legacyInstall(Admin, nil, machine)...)
			continue
		}
		fail := map[string]bool{}
		if i == 3 {
			fail[machine[0]] = true
		}
		before = append(before, legacyInstall(Standard, fail, machine)...)
	}
	b := Tallies(before)
	if b.Total().SilentPercent() != float64(b.Total().Silent)*100/float64(b.Total().Total) {
		t.Fatal("统计实现有误")
	}
	if b.Standard.Silent == 0 || b.Admin.Silent != 0 {
		t.Fatalf("静默失败应只在非管理员账户：%+v", b)
	}

	plans, err := PlanPaths(paths, Linux, "/home/u", "demo")
	if err != nil {
		t.Fatal(err)
	}
	var after []Result
	for i := 0; i < 12; i++ {
		acct := Standard
		if i < 3 {
			acct = Admin
		}
		after = append(after, (&Installer{Account: acct, Elevator: nil, Run: failAll}).Install("/nonexistent", "", -1, plans))
	}
	c := Compare(before, after)
	if !c.SilentOnlyFromStd {
		t.Fatalf("降级前应证明静默失败集中在普通账户：%+v", c)
	}
	if c.SilentBeforePercent <= 0 || c.SilentBeforePercent != b.Total().SilentPercent() {
		t.Fatalf("降级前静默占比不对：%+v", c)
	}
}

func TestDowngradeRemovesSilentFailures(t *testing.T) {
	p, want := writePkg(t, "payload")
	paths, err := DefaultPaths(Linux, "/home/u", "demo")
	if err != nil {
		t.Fatal(err)
	}
	plans, err := PlanPaths(paths, Linux, "/home/u", "demo")
	if err != nil {
		t.Fatal(err)
	}
	var before, after []Result
	// 普通账户在机器级路径上全部静默失败。
	for i := 0; i < 4; i++ {
		before = append(before, legacyInstall(Standard, map[string]bool{
			"/opt/demo": true, "/usr/local/bin/demo": true, "/usr/share/applications/demo.desktop": true,
		}, paths[:3])...)
	}
	for i := 0; i < 4; i++ {
		after = append(after, (&Installer{Account: Standard, Elevator: nil, Run: func(PathPlan) error { return nil }}).Install(p, want.SHA256, want.Size, plans))
	}
	c := Compare(before, after)
	if c.SilentBeforePercent != 100 || c.SilentAfterPercent != 0 {
		t.Fatalf("降级后静默占比应清零：%+v", c)
	}
	if c.FailedAfterPercent != 0 {
		t.Fatalf("降级后应无失败：%+v", c)
	}
}
