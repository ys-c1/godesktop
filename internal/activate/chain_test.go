package activate

import (
	"errors"
	"testing"
)

// fakeStack 是可注入故障的窗口栈。
type fakeStack struct {
	showErr  error
	focusErr error
	shown    []string
	focused  []string
}

func (f *fakeStack) Show(id string) error {
	f.shown = append(f.shown, id)
	return f.showErr
}

func (f *fakeStack) Focus(id string) (string, error) {
	f.focused = append(f.focused, id)
	if f.focusErr != nil {
		return "", f.focusErr
	}
	return id, nil
}

// fakeOS 是可脚本化的窗口系统端口。
type fakeOS struct {
	activateErr error
	deny        bool
	foreground  string
	flashes     []string
	activates   []string
}

func (o *fakeOS) Activate(id string) error {
	o.activates = append(o.activates, id)
	if o.activateErr != nil {
		return o.activateErr
	}
	if o.deny {
		return nil // WM 拒绝授予前台
	}
	o.foreground = id
	return nil
}

func (o *fakeOS) Foreground() string { return o.foreground }

func (o *fakeOS) Flash(id string) { o.flashes = append(o.flashes, id) }

func TestOrderIsFixed(t *testing.T) {
	got := Order()
	want := []string{StepShow, StepRaise, StepActivate, StepVerify, StepAttend}
	if len(got) != len(want) {
		t.Fatalf("链长度不对：%v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("第 %d 环应为 %s，实为 %s；完整顺序 %v", i, want[i], got[i], got)
		}
	}
}

func TestChainFullSuccessOrderAndTrace(t *testing.T) {
	st := &fakeStack{}
	os := &fakeOS{}
	c := New(st, os)

	res := c.Run("main", Source{Kind: SourceMenu, ID: "open"})

	if len(res.Steps) != 5 {
		t.Fatalf("应有 5 条步骤记录，实为 %d：%+v", len(res.Steps), res.Steps)
	}
	for i, name := range Order() {
		if res.Steps[i].Name != name {
			t.Fatalf("步骤顺序错误：第 %d 条 %s != %s", i, res.Steps[i].Name, name)
		}
		if !res.Steps[i].OK {
			t.Fatalf("步骤 %s 应成功：%v", name, res.Steps[i].Err)
		}
	}
	if !res.BroughtFront || res.Foreground != "main" {
		t.Fatalf("应核验到 main 已前置：%+v", res)
	}
	if res.Flashed || len(os.flashes) != 0 {
		t.Fatalf("已前置时不应闪烁：%+v", os.flashes)
	}
	if len(st.shown) != 1 || st.shown[0] != "main" {
		t.Fatalf("show 应作用于 main：%v", st.shown)
	}
	if len(st.focused) != 1 || st.focused[0] != "main" {
		t.Fatalf("raise 应作用于 main：%v", st.focused)
	}
	if len(os.activates) != 1 || os.activates[0] != "main" {
		t.Fatalf("activate 应请求 main：%v", os.activates)
	}
	if c.Count() != 1 || len(c.Runs()) != 1 {
		t.Fatal("审计日志应记录一次运行")
	}
	runs := c.Runs()
	if runs[0].Source != (Source{Kind: SourceMenu, ID: "open"}) {
		t.Fatalf("来源应被记录：%+v", runs[0].Source)
	}
}

func TestChainActivateDeniedFlashesFallback(t *testing.T) {
	st := &fakeStack{}
	os := &fakeOS{deny: true, foreground: "other-app"}
	c := New(st, os)

	res := c.Run("main", Source{Kind: SourceBalloon, ID: "B-0007"})

	if res.BroughtFront {
		t.Fatal("WM 拒绝后不应判定前置成功")
	}
	if res.Foreground != "other-app" {
		t.Fatalf("应回读到旧前台 other-app，实为 %q", res.Foreground)
	}
	if !res.Flashed || len(os.flashes) != 1 || os.flashes[0] != "main" {
		t.Fatalf("核对失败应闪烁 main 兜底：flashes=%v res=%+v", os.flashes, res)
	}
	attend := res.Steps[4]
	if attend.Name != StepAttend || !attend.OK || attend.Note == "" {
		t.Fatalf("attend 记录不对：%+v", attend)
	}
	verify := res.Steps[3]
	if verify.OK != true || verify.Note == "" {
		t.Fatalf("verify 应记录未前置原因：%+v", verify)
	}
}

func TestChainMissingWindowRecordsEveryLink(t *testing.T) {
	notFound := errors.New("对象不存在")
	st := &fakeStack{showErr: notFound, focusErr: notFound}
	os := &fakeOS{activateErr: notFound}
	c := New(st, os)

	// 链不应因单步错误中断或 panic，而是留全链路记录。
	res := c.Run("main", Source{Kind: SourceBalloon, ID: "B-0001"})

	if res.BroughtFront {
		t.Fatal("窗口与激活都失败时不应前置")
	}
	bad := map[string]bool{}
	for _, s := range res.Steps {
		if s.Name == StepShow || s.Name == StepRaise || s.Name == StepActivate {
			if s.OK || s.Err == "" {
				bad[s.Name] = true
			}
		}
	}
	if len(bad) != 0 {
		t.Fatalf("show/raise/activate 应各自记录失败：%v", bad)
	}
	if !res.Flashed {
		t.Fatal("最终未前置应走闪烁兜底")
	}
}

func TestChainAuditKeepsSources(t *testing.T) {
	c := New(&fakeStack{}, &fakeOS{})
	c.Run("main", Source{Kind: SourceMenu, ID: "open"})
	c.Run("main", Source{Kind: SourceBalloon, ID: "B-0001"})
	c.Run("main", Source{Kind: SourceBalloon, ID: "B-0002"})

	runs := c.Runs()
	if len(runs) != 3 {
		t.Fatalf("应有 3 条审计记录，实为 %d", len(runs))
	}
	want := []Source{
		{Kind: SourceMenu, ID: "open"},
		{Kind: SourceBalloon, ID: "B-0001"},
		{Kind: SourceBalloon, ID: "B-0002"},
	}
	for i, w := range want {
		if runs[i].Source != w {
			t.Fatalf("第 %d 条来源应为 %+v，实为 %+v", i, w, runs[i].Source)
		}
	}
}

func TestMemoryOSGrantAndDeny(t *testing.T) {
	os := NewMemoryOS()
	if err := os.Activate("main"); err != nil {
		t.Fatal(err)
	}
	if os.Foreground() != "main" {
		t.Fatal("默认应放行")
	}
	os.Flash("main")
	if os.FlashCount("main") != 1 {
		t.Fatal("闪烁计数不对")
	}

	denied := NewMemoryOS()
	denied.Deny = true
	if err := denied.Activate("main"); err != nil {
		t.Fatal(err)
	}
	if denied.Foreground() != "" {
		t.Fatal("Deny 时不应设置前台")
	}
}
