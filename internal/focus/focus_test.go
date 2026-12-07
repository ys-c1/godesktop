package focus

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"godesktop/internal/model"
)

func registerAll(t *testing.T, m *Manager, targets ...Target) {
	t.Helper()
	for _, tg := range targets {
		if err := m.Register(tg); err != nil {
			t.Fatalf("登记 %s 失败：%v", tg.ID, err)
		}
	}
}

func mainWindow(extra ...Target) []Target {
	base := []Target{
		{ID: "titlebar", Role: RoleTitleBar, Name: "主页 - 标题栏", Window: "main"},
		{ID: "form-root", Role: RoleContent, Name: "表单", Window: "main"},
		{ID: "save", Role: RoleButton, Name: "保存", Window: "main"},
		{ID: "field-1", Role: RoleTextbox, Name: "字段1", Window: "main"},
		{ID: "field-2", Role: RoleTextbox, Name: "字段2", Window: "main"},
	}
	return append(base, extra...)
}

func renameModal() Modal {
	return Modal{
		ID: "dlg-rename", Name: "重命名", Window: "main",
		Initial:  "dlg-name",
		Controls: []string{"dlg-name", "dlg-note", "dlg-ok", "dlg-cancel"},
		Trigger:  "save",
		Fallback: "form-root",
	}
}

func renameControls() []Target {
	return []Target{
		{ID: "dlg-name", Role: RoleTextbox, Name: "名称", Window: "main"},
		{ID: "dlg-note", Role: RoleTextbox, Name: "备注", Window: "main"},
		{ID: "dlg-ok", Role: RoleButton, Name: "确定", Window: "main"},
		{ID: "dlg-cancel", Role: RoleButton, Name: "取消", Window: "main"},
	}
}

func newRenameManager(p Policy) *Manager {
	m := New(p)
	for _, t := range append(mainWindow(), renameControls()...) {
		_ = m.Register(t)
	}
	return m
}

// 进入时机：打开弹窗必须捕获焦点，并让读屏先播报弹窗名、再播报初始控件。
func TestTimingEnterCapturesFocus(t *testing.T) {
	m := newRenameManager(TransferPolicy)
	if err := m.Focus("field-2"); err != nil {
		t.Fatal(err)
	}
	if err := m.OpenModal(renameModal()); err != nil {
		t.Fatal(err)
	}
	if got := m.FocusedID(); got != "dlg-name" {
		t.Fatalf("打开后焦点应在弹窗初始控件，实为 %q", got)
	}
	evs := m.Events()
	if len(evs) != 2 || evs[0].Timing != TimingEnter || evs[0].Text != "对话框：重命名" || evs[1].Target != "dlg-name" {
		t.Fatalf("进入时机的播报不对：%+v", evs)
	}
}

// 存续时机：越界焦点请求被拒，Tab 在弹窗内循环，按键只落到弹窗内。
func TestTimingSustainTrapsFocus(t *testing.T) {
	m := newRenameManager(TransferPolicy)
	if err := m.Focus("field-2"); err != nil {
		t.Fatal(err)
	}
	if err := m.OpenModal(renameModal()); err != nil {
		t.Fatal(err)
	}
	if err := m.Focus("field-1"); !errors.Is(err, ErrFocusBlocked) {
		t.Fatalf("弹窗外焦点应被拦下，实为 %v", err)
	}

	steps := []struct {
		back bool
		want string
	}{
		{false, "dlg-note"},
		{false, "dlg-ok"},
		{false, "dlg-cancel"},
		{false, "dlg-name"},  // 从末尾绕回开头，不越出弹窗
		{true, "dlg-cancel"}, // 反向绕回末尾
	}
	for _, s := range steps {
		got, err := m.Tab(s.back)
		if err != nil {
			t.Fatal(err)
		}
		if got != s.want {
			t.Fatalf("Tab(back=%v) 落点应为 %s，实为 %s", s.back, s.want, got)
		}
		if !m.topHasFocus() {
			t.Fatalf("Tab 后焦点越出了弹窗：%s", got)
		}
	}
	if got := m.RouteKey("x"); got != m.FocusedID() {
		t.Fatalf("按键应路由到弹窗内控件，实为 %s", got)
	}
	if m.Focused().Role == RoleTitleBar {
		t.Fatal("焦点不能落到标题栏")
	}
}

// 窗口重新激活后焦点漂到背景时，存续时机要把它拉回弹窗。
func TestTimingSustainPullsBackOnReactivate(t *testing.T) {
	m := newRenameManager(TransferPolicy)
	_ = m.Focus("field-2")
	if err := m.OpenModal(renameModal()); err != nil {
		t.Fatal(err)
	}
	_ = m.Focus("dlg-note")
	// 模拟系统把焦点给了背景控件（绕过 Focus 的拦截）。
	m.focused = "field-1"
	m.Refocus()
	if m.FocusedID() != "dlg-note" {
		t.Fatalf("重新激活应回到最近使用的弹窗控件，实为 %s", m.FocusedID())
	}
	if !m.topHasFocus() {
		t.Fatal("焦点仍在弹窗外")
	}
}

// 离开时机：关闭后焦点回到触发按钮，而不是窗口左上角。
func TestTimingLeaveReturnsToTrigger(t *testing.T) {
	m := newRenameManager(TransferPolicy)
	_ = m.Focus("field-2")
	if err := m.OpenModal(renameModal()); err != nil {
		t.Fatal(err)
	}
	got, err := m.CloseModal("dlg-rename")
	if err != nil {
		t.Fatal(err)
	}
	if got != "save" || m.FocusedID() != "save" {
		t.Fatalf("关闭后应还给触发按钮 save，实为 %q / %q", got, m.FocusedID())
	}
	if m.Focused().Role == RoleTitleBar {
		t.Fatal("焦点落在了标题栏")
	}
	last := m.Events()[len(m.Events())-1]
	if last.Timing != TimingLeave || last.Target != "save" {
		t.Fatalf("离开时机应播报归还目标，实为 %+v", last)
	}
}

// 触发按钮已被销毁时逐级回退：先回退点，再回到内容根，绝不落到标题栏。
func TestTimingLeaveFallbackNeverTitleBar(t *testing.T) {
	m := newRenameManager(TransferPolicy)
	_ = m.Focus("field-2")
	if err := m.OpenModal(renameModal()); err != nil {
		t.Fatal(err)
	}
	m.Unregister("save")
	got, err := m.CloseModal("dlg-rename")
	if err != nil {
		t.Fatal(err)
	}
	if got != "form-root" {
		t.Fatalf("触发按钮消失后应回退到内容根，实为 %q", got)
	}
	if m.FocusedID() == "titlebar" || m.Focused().Role == RoleTitleBar {
		t.Fatal("焦点落在了标题栏")
	}
}

// 来处全失效时宁可清空，也不把焦点交给标题栏。
func TestTimingLeaveClearsRatherThanTitleBar(t *testing.T) {
	m := newRenameManager(TransferPolicy)
	_ = m.Focus("field-2")
	mod := renameModal()
	mod.Trigger = "titlebar" // 显式把标题栏当来处，也必须被拒绝
	mod.Fallback = "titlebar"
	if err := m.OpenModal(mod); err != nil {
		t.Fatal(err)
	}
	m.Unregister("save")
	m.Unregister("form-root")
	m.Unregister("field-1")
	m.Unregister("field-2")
	if _, err := m.CloseModal("dlg-rename"); err != nil {
		t.Fatal(err)
	}
	if m.FocusedID() != "" {
		t.Fatalf("没有可归还目标时应清空焦点，实为 %q", m.FocusedID())
	}
	if m.Focused().Role == RoleTitleBar {
		t.Fatal("焦点落在了标题栏")
	}
}

// 嵌套弹窗：内层还给外层里的触发控件，外层再还给主窗口按钮。
func TestNestedModalsRestoreEachLayer(t *testing.T) {
	m := newRenameManager(TransferPolicy)
	_ = m.Focus("field-2")
	if err := m.OpenModal(renameModal()); err != nil {
		t.Fatal(err)
	}
	_ = m.Register(Target{ID: "dlg-yes", Role: RoleButton, Name: "是", Window: "main"})
	_ = m.Register(Target{ID: "dlg-no", Role: RoleButton, Name: "否", Window: "main"})
	if err := m.OpenModal(Modal{
		ID: "dlg-confirm", Name: "确认覆盖", Window: "main",
		Controls: []string{"dlg-yes", "dlg-no"},
		Trigger:  "dlg-ok", Fallback: "dlg-cancel",
	}); err != nil {
		t.Fatal(err)
	}
	if m.Depth() != 2 {
		t.Fatalf("应有 2 层弹窗，实为 %d", m.Depth())
	}
	m.Unregister("dlg-yes") // 关闭信息框后焦点要还给外层
	got, err := m.CloseModal("dlg-confirm")
	if err != nil {
		t.Fatal(err)
	}
	if got != "dlg-ok" {
		t.Fatalf("内层关闭应还给外层触发控件 dlg-ok，实为 %q", got)
	}
	got, err = m.CloseModal("dlg-rename")
	if err != nil {
		t.Fatal(err)
	}
	if got != "save" {
		t.Fatalf("外层关闭应还给 save，实为 %q", got)
	}
}

// 只关最上层：试图跳过层序关闭应被拒绝。
func TestCloseOnlyTopModal(t *testing.T) {
	m := newRenameManager(TransferPolicy)
	_ = m.Focus("field-2")
	if err := m.OpenModal(renameModal()); err != nil {
		t.Fatal(err)
	}
	_ = m.Register(Target{ID: "dlg-yes", Role: RoleButton, Name: "是", Window: "main"})
	_ = m.Register(Target{ID: "dlg-no", Role: RoleButton, Name: "否", Window: "main"})
	if err := m.OpenModal(Modal{ID: "dlg-confirm", Name: "确认", Window: "main", Controls: []string{"dlg-yes", "dlg-no"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.CloseModal("dlg-rename"); !errors.Is(err, model.ErrBadOption) {
		t.Fatalf("应拒绝关闭非最上层弹窗，实为 %v", err)
	}
}

// 对照版：同样的脚本，误输入与漏读都复现出来。
func TestLegacyPolicyReproducesMisdirection(t *testing.T) {
	r, err := RunSession(LegacyPolicy, "legacy", DefaultIntent())
	if err != nil {
		t.Fatal(err)
	}
	if r.DialogKeys != 19 || r.TotalKeys != 50 {
		t.Fatalf("脚本按键数不对：弹窗内 %d / 总数 %d", r.DialogKeys, r.TotalKeys)
	}
	if r.Misdirected != 19 || r.Ratio() < 0.379 || r.Ratio() > 0.381 {
		t.Fatalf("误输入应为 19/50≈38%%，实为 %d/%d=%.3f", r.Misdirected, r.TotalKeys, r.Ratio())
	}
	if r.Reads != 0 || r.MissedReads != 6 {
		t.Fatalf("对照版应六类必读全漏，实为 %d/%d", r.Reads, r.MissedReads)
	}
	if !r.PostCloseMismatched || r.PostCloseGot != "" {
		t.Fatalf("对照版关闭后应没有归还目标，实为 %q", r.PostCloseGot)
	}
}

// 转移版：同一脚本，误输入为 0，六类必读全到，归还到触发按钮。
func TestTransferPolicyEliminatesMisdirection(t *testing.T) {
	r, err := RunSession(TransferPolicy, "transfer", DefaultIntent())
	if err != nil {
		t.Fatal(err)
	}
	if r.Misdirected != 0 {
		t.Fatalf("转移版误输入应为 0，实为 %d", r.Misdirected)
	}
	if r.Reads != 6 || r.MissedReads != 0 {
		t.Fatalf("转移版六类必读应全到，实为 %d/%d", r.Reads, r.MissedReads)
	}
	if r.PostCloseGot != "save" || r.PostCloseMismatched {
		t.Fatalf("转移版应归还 save，实为 %q", r.PostCloseGot)
	}
}

func TestFocusableRules(t *testing.T) {
	if (Target{ID: "t", Role: RoleTitleBar, Name: "标题栏"}).Focusable() {
		t.Fatal("标题栏不应可聚焦")
	}
	if (Target{ID: "t", Role: RoleButton, Name: "  "}).Focusable() {
		t.Fatal("无名控件不应可聚焦")
	}
	if !(Target{ID: "ok", Role: RoleButton, Name: "确定"}).Focusable() {
		t.Fatal("有名按钮应可聚焦")
	}
}

// 每次 Tab 都播报一次，计数时报“应当播报的时机”而不是逐键播报，避免把按键数当成播报数。
func TestSustainReadsOnlyOnFocusMove(t *testing.T) {
	m := newRenameManager(TransferPolicy)
	_ = m.Focus("field-2")
	if err := m.OpenModal(renameModal()); err != nil {
		t.Fatal(err)
	}
	before := len(m.Events())
	_ = m.RouteKey("char")
	if len(m.Events()) != before {
		t.Fatalf("字符按键不应新增播报，实增 %d 条", len(m.Events())-before)
	}
	_, _ = m.Tab(false)
	if len(m.Events()) != before+1 {
		t.Fatalf("Tab 后应恰好新增一条播报，实增 %d 条", len(m.Events())-before)
	}
	last := m.Events()[len(m.Events())-1]
	if last.Timing != TimingSustain || last.Target != "dlg-note" {
		t.Fatalf("Tab 播报应为存续时机、目标 dlg-note，实为 %+v", last)
	}
}

// 两版在同一脚本上的计数必须自洽，且能与现场数字对上。
func TestReportsVerify(t *testing.T) {
	legacy, err := RunSession(LegacyPolicy, "legacy", DefaultIntent())
	if err != nil {
		t.Fatal(err)
	}
	transfer, err := RunSession(TransferPolicy, "transfer", DefaultIntent())
	if err != nil {
		t.Fatal(err)
	}
	if err := Verify(legacy); err != nil {
		t.Fatal(err)
	}
	if err := Verify(transfer); err != nil {
		t.Fatal(err)
	}

	var buf bytes.Buffer
	if err := Table(&buf, legacy, transfer); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	lines := map[string][]string{}
	for _, ln := range strings.Split(out, "\n") {
		f := strings.Fields(ln)
		if len(f) > 0 {
			lines[f[0]] = f
		}
	}
	cases := []struct {
		label string
		want  []string
	}{
		{"误输入占比", []string{"误输入占比", "38.0%", "0.0%"}},
		{"读屏漏读次数", []string{"读屏漏读次数", "6", "0"}},
		{"关闭后归还目标", []string{"关闭后归还目标", "（无）", "save"}},
	}
	for _, c := range cases {
		if got := lines[c.label]; strings.Join(got, "|") != strings.Join(c.want, "|") {
			t.Fatalf("%s 一行应为 %v，实为 %v：\n%s", c.label, c.want, got, out)
		}
	}
}

// 每个时机都被单独标注，事件序列里三类时机齐备。
func TestEventsCoverThreeTimings(t *testing.T) {
	m := newRenameManager(TransferPolicy)
	_ = m.Focus("field-2")
	if err := m.OpenModal(renameModal()); err != nil {
		t.Fatal(err)
	}
	_, _ = m.Tab(false)
	_, _ = m.CloseModal("dlg-rename")

	seen := map[Timing]bool{}
	for _, e := range m.Events() {
		seen[e.Timing] = true
		if e.Text == "" {
			t.Fatalf("有事件没有可播报文本：%+v", e)
		}
	}
	for _, tm := range []Timing{TimingEnter, TimingSustain, TimingLeave} {
		if !seen[tm] {
			t.Fatalf("缺少时机 %s 的事件", tm)
		}
	}
}
