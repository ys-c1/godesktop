package association

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"godesktop/internal/model"
	"godesktop/internal/window"
)

// ---- 场景夹具：Windows PDF 关联链上的三个角色 ----

const testPDF = ".pdf"

func mustBinding(layer LayerID, owner, progID, exe, windowKind string) Binding {
	cmd := `"` + exe + `" "%1"`
	exeGot, args := ParseCommand(cmd)
	if exeGot != exe {
		panic("夹具命令解析错误: " + cmd)
	}
	return Binding{
		Layer:   layer,
		Ext:     testPDF,
		ProgID:  progID,
		Owner:   owner,
		Process: ProcessBinding{Command: cmd, Exe: exeGot, Args: args},
		Window:  WindowBinding{Kind: windowKind},
	}
}

// 本应用（godesktop 的 PDF 模块）的候选关联：进程与窗口都就绪。
var candOurs = mustBinding(LayerUserClasses, "godesktop", "Godesktop.PDF",
	`C:\Program Files\Godesktop\bin\godesktop.exe`, "pdf-viewer")

// 系统级自带 PDF 阅读器：HKLM\Software\Classes\.pdf。
var sysReader = mustBinding(LayerMachineClasses, "sys-pdf", "SysPDF.Document",
	`C:\Program Files\SysPDF\pdfreader.exe`, "sys-pdf-main")

// 用户后来安装的阅读器：占据受保护的 UserChoice。
var userReader = mustBinding(LayerUserChoice, "reader", "Reader.PDF",
	`C:\Program Files\Reader\Reader.exe`, "reader-main")

func winProbe() StaticProbe {
	return StaticProbe{
		Files: map[string]bool{
			candOurs.Process.Exe:   true,
			sysReader.Process.Exe:  true,
			userReader.Process.Exe: true,
		},
		Windows: map[string]bool{
			candOurs.Window.Kind:   true,
			sysReader.Window.Kind:  true,
			userReader.Window.Kind: true,
		},
	}
}

func seedStore(bs ...Binding) *MemoryStore {
	m := NewMemoryStore()
	for _, b := range bs {
		m.Seed(b)
	}
	return m
}

func callsContain(calls []string, want string) bool {
	for _, c := range calls {
		if c == want {
			return true
		}
	}
	return false
}

// ---- 1. 判定集合的圈定 ----

func TestPrioritySetWindowsOrderAndLayers(t *testing.T) {
	ws := WindowsLayers()
	if len(ws) != 3 {
		t.Fatalf("Windows 判定集合应为 3 个直接映射层，实际 %d", len(ws))
	}
	for i := 1; i < len(ws); i++ {
		if ws[i-1].Rank <= ws[i].Rank {
			t.Fatalf("判定集合必须按 Rank 严格降序：%+v", ws)
		}
	}
	if ws[0].ID != LayerUserChoice || !ws[0].Protected {
		t.Fatalf("最高优先级应是受保护的 UserChoice：%+v", ws[0])
	}
	if ws[1].ID != LayerUserClasses || ws[1].Scope != ScopeUser {
		t.Fatalf("第二层应为用户级 HKCU Classes：%+v", ws[1])
	}
	sys, ok := LayerByID(ws, LayerMachineClasses)
	if !ok || sys.Scope != ScopeSystem || sys.Rank != 60 {
		t.Fatalf("必须圈定系统级关联层 machine-classes：%+v ok=%v", sys, ok)
	}
	if !strings.Contains(sys.WindowsKey, `HKLM\Software\Classes\.pdf`) {
		t.Fatalf("系统级层落点不对：%s", sys.WindowsKey)
	}
	if PrioritySet(PlatformWindows)[2].ID != LayerMachineClasses {
		t.Fatal("PrioritySet(windows) 应返回 Windows 集合")
	}
	if PrioritySet("")[0].ID != LayerUserChoice {
		t.Fatal("空平台应默认 Windows 集合")
	}
}

func TestPrioritySetLinuxAndMacOS(t *testing.T) {
	ls := LinuxLayers()
	if len(ls) != 4 {
		t.Fatalf("Linux 判定集合应为 4 个 mimeapps 层，实际 %d", len(ls))
	}
	for i := 1; i < len(ls); i++ {
		if ls[i-1].Rank <= ls[i].Rank {
			t.Fatalf("Linux 集合必须严格降序：%+v", ls)
		}
	}
	cfg, _ := LayerByID(ls, LayerSystemMimeConfig)
	if cfg.Scope != ScopeSystem || !strings.Contains(cfg.LinuxPath, "/etc/xdg/mimeapps.list") {
		t.Fatalf("系统管理员层圈定错误：%+v", cfg)
	}
	data, _ := LayerByID(ls, LayerSystemMimeData)
	if data.Scope != ScopeSystem || !strings.Contains(data.LinuxPath, "/usr/share/applications/mimeapps.list") {
		t.Fatalf("系统厂商层圈定错误：%+v", data)
	}
	uc, _ := LayerByID(ls, LayerUserMimeConfig)
	if !strings.Contains(uc.LinuxPath, ".config/mimeapps.list") {
		t.Fatalf("用户层落点错误：%s", uc.LinuxPath)
	}
	ms := MacOSLayers()
	if ms[0].ID != LayerUserLaunchServices || ms[1].ID != LayerSystemInfoPlist || ms[1].Scope != ScopeSystem {
		t.Fatalf("macOS 判定集合错误：%+v", ms)
	}
	if PrioritySet(PlatformLinux)[2].ID != LayerSystemMimeConfig ||
		PrioritySet(PlatformMacOS)[1].ID != LayerSystemInfoPlist {
		t.Fatal("PrioritySet 平台分派错误")
	}
}

func TestDefaultTargetSkipsProtectedLayer(t *testing.T) {
	if got := DefaultTarget(WindowsLayers()); got != LayerUserClasses {
		t.Fatalf("默认写入层应跳过受保护 UserChoice 落到 user-classes，实际 %s", got)
	}
	if got := DefaultTarget(LinuxLayers()); got != LayerUserMimeConfig {
		t.Fatalf("Linux 默认写入层应为用户 mimeapps 配置，实际 %s", got)
	}
}

// ---- 2. 命令行解析与双核对 ----

func TestParseCommand(t *testing.T) {
	cases := []struct {
		cmd      string
		wantExe  string
		wantArgs string
	}{
		{`"C:\Program Files\Godesktop\godesktop.exe" --pdf "%1"`,
			`C:\Program Files\Godesktop\godesktop.exe`, `--pdf "%1"`},
		{`/usr/bin/godesktop %1`, `/usr/bin/godesktop`, `%1`},
		{`"/opt/My App/bin/app" "%1"`, `/opt/My App/bin/app`, `"%1"`},
		{`godesktop.exe`, `godesktop.exe`, ``},
		{``, ``, ``},
	}
	for _, c := range cases {
		exe, args := ParseCommand(c.cmd)
		if exe != c.wantExe || args != c.wantArgs {
			t.Fatalf("ParseCommand(%q) = (%q,%q)，想要 (%q,%q)", c.cmd, exe, args, c.wantExe, c.wantArgs)
		}
	}
}

func TestPDFCandidateCarriesParsedTargets(t *testing.T) {
	b := PDFCandidate("godesktop", "Godesktop.PDF", `/opt/godesktop/bin/godesktop`, "pdf-viewer")
	if b.Ext != PDFExt || b.Process.Exe != `/opt/godesktop/bin/godesktop` {
		t.Fatalf("PDFCandidate 构造错误：%+v", b)
	}
	if issues := Verify(b, StaticProbe{
		Files:   map[string]bool{b.Process.Exe: true},
		Windows: map[string]bool{b.Window.Kind: true},
	}); len(issues) != 0 {
		t.Fatalf("有效候选不应有问题：%+v", issues)
	}
}

func TestVerifyWindowAndProcessBothChecked(t *testing.T) {
	p := winProbe()
	if issues := Verify(candOurs, p); len(issues) != 0 {
		t.Fatalf("夹具候选应双核对通过：%+v", issues)
	}

	dangling := candOurs
	dangling.Process.Exe = `C:\Program Files\Godesktop\gone.exe`
	dangling.Process.Command = `"` + dangling.Process.Exe + `" "%1"`
	issues := Verify(dangling, p)
	if !HasIssue(issues, IssueDanglingProcess) {
		t.Fatalf("进程目标不存在必须报空指向：%+v", issues)
	}

	noWindow := candOurs
	noWindow.Window.Kind = "ghost-window"
	if issues := Verify(noWindow, p); !HasIssue(issues, IssueMissingWindow) {
		t.Fatalf("窗口 Kind 未就绪必须报窗口关联缺失：%+v", issues)
	}

	emptyCmd := candOurs
	emptyCmd.Process = ProcessBinding{}
	if issues := Verify(emptyCmd, p); !HasIssue(issues, IssueEmptyCommand) {
		t.Fatalf("空命令必须报错：%+v", issues)
	}

	// 两条问题同时出现时都要报出。
	both := candOurs
	both.Process.Exe = `/no/such/exe`
	both.Process.Command = `"/no/such/exe" "%1"`
	both.Window.Kind = "ghost"
	issues = Verify(both, p)
	if !HasIssue(issues, IssueDanglingProcess) || !HasIssue(issues, IssueMissingWindow) {
		t.Fatalf("进程与窗口问题应同时核对出来：%+v", issues)
	}
}

// ---- 3. 注册前通读：顺序与系统层读取 ----

func TestSnapshotReadsEveryLayerInSetOrder(t *testing.T) {
	s := seedStore(sysReader)
	states, err := Snapshot(WindowsLayers(), testPDF, s, winProbe())
	if err != nil {
		t.Fatal(err)
	}
	wantCalls := []string{"read:user-choice", "read:user-classes", "read:machine-classes"}
	if strings.Join(s.Calls, ",") != strings.Join(wantCalls, ",") {
		t.Fatalf("必须按判定集合顺序逐层读一遍，实际调用：%v", s.Calls)
	}
	sys := StateByID(states, LayerMachineClasses)
	if sys == nil || !sys.Present || !sys.Valid || sys.Binding.Owner != "sys-pdf" {
		t.Fatalf("系统级关联必须被读到且核对有效：%+v", sys)
	}
	// 空层也被读过（UserChoice/UserClasses 无记录）。
	if !StateByID(states, LayerUserChoice).Layer.Protected {
		t.Fatal("快照应保留层元数据")
	}
}

func TestRegisterReadsBeforeAnyWrite(t *testing.T) {
	s := NewMemoryStore()
	res, err := Register(Request{
		Ext: testPDF, Owner: "godesktop", Candidate: candOurs, Store: s, Probe: winProbe(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Action != ActionRegister {
		t.Fatalf("空存储应注册，实际 %s：%v", res.Action, res.Reasons)
	}
	firstPut := -1
	for i, c := range s.Calls {
		if strings.HasPrefix(c, "put:") {
			firstPut = i
			break
		}
	}
	if firstPut < 0 {
		t.Fatal("应有一次 put")
	}
	for i := 0; i < firstPut; i++ {
		if !strings.HasPrefix(s.Calls[i], "read:") {
			t.Fatalf("第一次写之前必须全部是读操作，位置 %d 是 %s", i, s.Calls[i])
		}
	}
	if !callsContain(s.Calls, "read:machine-classes") {
		t.Fatal("注册前必须读系统级关联层")
	}
	if got, ok := s.Get(LayerUserClasses, testPDF); !ok || got.ProgID != candOurs.ProgID {
		t.Fatalf("候选应写入默认用户层：%+v ok=%v", got, ok)
	}
}

// ---- 4. 新版优先级闸门 ----

func TestRegisterIdempotentWhenOursIsEffective(t *testing.T) {
	s := seedStore(candOurs)
	res, err := Register(Request{
		Ext: testPDF, Owner: "godesktop", Candidate: candOurs, Store: s, Probe: winProbe(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Action != ActionIdempotent {
		t.Fatalf("同一有效关联应幂等：%s %v", res.Action, res.Reasons)
	}
	for _, c := range s.Calls {
		if strings.HasPrefix(c, "put:") || strings.HasPrefix(c, "remove:") {
			t.Fatalf("幂等注册不应产生写/删：%v", s.Calls)
		}
	}
}

func TestRegisterYieldsToHigherPriorityReader(t *testing.T) {
	// 时间线：用户装了阅读器并占据 UserChoice（Rank 100）。
	s := seedStore(userReader)
	res, err := Register(Request{
		Ext: testPDF, Owner: "godesktop", Candidate: candOurs, Store: s, Probe: winProbe(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Action != ActionSkip {
		t.Fatalf("存在更高优先级有效关联必须让位：%s %v", res.Action, res.Reasons)
	}
	if res.Winner == nil || res.Winner.Layer.ID != LayerUserChoice {
		t.Fatalf("判定赢家应为 UserChoice：%+v", res.Winner)
	}
	for _, c := range s.Calls {
		if strings.HasPrefix(c, "put:") || strings.HasPrefix(c, "remove:") {
			t.Fatalf("让位时不得写存储：%v", s.Calls)
		}
	}
	if got, _ := s.Get(LayerUserChoice, testPDF); got.Owner != "reader" {
		t.Fatalf("阅读器的 UserChoice 必须原样保留：%+v", got)
	}
	if _, ok := s.Get(LayerUserClasses, testPDF); ok {
		t.Fatal("让位时不应写入自己的用户层关联")
	}
}

func TestRegisterYieldsToSystemLevelAssociation(t *testing.T) {
	// 机器上只有系统级 PDF 阅读器（HKLM）有效：新版同样不抢系统关联。
	s := seedStore(sysReader)
	res, err := Register(Request{
		Ext: testPDF, Owner: "godesktop", Candidate: candOurs, Store: s, Probe: winProbe(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Action != ActionSkip {
		t.Fatalf("系统级有效关联存在时应让位：%s %v", res.Action, res.Reasons)
	}
	if got, _ := s.Get(LayerMachineClasses, testPDF); got.ProgID != sysReader.ProgID {
		t.Fatalf("系统级关联不得被覆盖：%+v", got)
	}
}

func TestRegisterRepairsDanglingAtTargetLayer(t *testing.T) {
	stale := mustBinding(LayerUserClasses, "old-app", "Old.PDF",
		`C:\Program Files\OldReader\oldreader.exe`, "old-reader-main")
	p := winProbe() // old 的进程与窗口都不在就绪表中
	s := seedStore(stale)

	res, err := Register(Request{
		Ext: testPDF, Owner: "godesktop", Candidate: candOurs, Store: s, Probe: p,
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Action != ActionRepair {
		t.Fatalf("目标层是空指向时应修复注册：%s %v", res.Action, res.Reasons)
	}
	got, ok := s.Get(LayerUserClasses, testPDF)
	if !ok || got.Owner != "godesktop" || got.ProgID != candOurs.ProgID {
		t.Fatalf("空指向旧记录应被本应用有效记录替换：%+v ok=%v", got, ok)
	}
}

func TestRegisterCleansOwnDanglingSystemResidue(t *testing.T) {
	// 旧版本曾以管理员身份把自己写到系统层，卸载后进程已不存在（空指向残留）。
	oldSystemOurs := mustBinding(LayerMachineClasses, "godesktop", "Godesktop.Legacy",
		`C:\Program Files\Godesktop\bin\old-godesktop.exe`, "pdf-viewer")
	p := winProbe() // 窗口 Kind 仍在，但旧 exe 不在文件表中 → 进程空指向
	s := seedStore(oldSystemOurs)

	res, err := Register(Request{
		Ext: testPDF, Owner: "godesktop", Candidate: candOurs, Store: s, Probe: p,
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Action != ActionRepair {
		t.Fatalf("应识别并修复自有系统层残留：%s %v", res.Action, res.Reasons)
	}
	if _, ok := s.Get(LayerMachineClasses, testPDF); ok {
		t.Fatal("本应用在系统层的空指向残留应被清除")
	}
	got, ok := s.Get(LayerUserClasses, testPDF)
	if !ok || got.ProgID != candOurs.ProgID {
		t.Fatalf("有效候选应注册到用户层：%+v ok=%v", got, ok)
	}
}

func TestRegisterRejectsSelfDanglingCandidate(t *testing.T) {
	bad := candOurs
	bad.Process.Exe = `C:\Program Files\Godesktop\missing.exe`
	bad.Process.Command = `"` + bad.Process.Exe + `" "%1"`
	s := seedStore()
	res, err := Register(Request{
		Ext: testPDF, Owner: "godesktop", Candidate: bad, Store: s, Probe: winProbe(),
	})
	if !errors.Is(err, ErrInvalidCandidate) {
		t.Fatalf("候选进程不存在应返回 ErrInvalidCandidate，实际 err=%v", err)
	}
	if res == nil || res.Action != ActionReject {
		t.Fatalf("应给出 reject 结论：%+v", res)
	}
	for _, c := range s.Calls {
		if strings.HasPrefix(c, "put:") {
			t.Fatalf("候选核对不过不得写入：%v", s.Calls)
		}
	}

	badWindow := candOurs
	badWindow.Window.Kind = "not-registered-window"
	s2 := NewMemoryStore()
	_, err = Register(Request{
		Ext: testPDF, Owner: "godesktop", Candidate: badWindow, Store: s2, Probe: winProbe(),
	})
	if !errors.Is(err, ErrInvalidCandidate) {
		t.Fatalf("候选窗口未就绪也应拒绝：%v", err)
	}
}

func TestRegisterRefusesProtectedUserChoice(t *testing.T) {
	protected := candOurs
	protected.Layer = LayerUserChoice // 即使候选本身有效，也不能直接写 Hash 保护层
	s := seedStore()
	res, err := Register(Request{
		Ext: testPDF, Owner: "godesktop", Candidate: protected, Store: s, Probe: winProbe(),
	})
	if !errors.Is(err, ErrProtectedLayer) {
		t.Fatalf("写 UserChoice 应返回 ErrProtectedLayer：%v", err)
	}
	if res == nil || res.Action != ActionProtected {
		t.Fatalf("应给出 protected 结论：%+v", res)
	}
	for _, c := range s.Calls {
		if strings.HasPrefix(c, "put:") {
			t.Fatalf("保护层不得直接写入：%v", s.Calls)
		}
	}
}

// ---- 5. 核心证明：判定顺序反了 → 系统级关联被覆盖 ----

func TestOrderReversalProofOverwritesSystemLayer(t *testing.T) {
	// 同一状态：阅读器占 UserChoice（高），系统阅读器占 MachineClasses（低/系统级）。
	s := seedStore(userReader, sysReader)
	states, err := Snapshot(WindowsLayers(), testPDF, s, winProbe())
	if err != nil {
		t.Fatal(err)
	}

	// 正序判定：第一个命中的是最高优先级 UserChoice。
	planHi, hi := FirstHitSlot(states, candOurs, OrderPrecedence)
	if hi.Layer.ID != LayerUserChoice || planHi.Layer != LayerUserChoice {
		t.Fatalf("正序第一个命中应为 UserChoice：hit=%s plan=%s", hi.Layer.ID, planHi.Layer)
	}

	// 反序判定：第一个命中的是最低优先级的系统级 MachineClasses。
	planRev, rev := FirstHitSlot(states, candOurs, OrderReversed)
	if rev.Layer.ID != LayerMachineClasses {
		t.Fatalf("反序第一个命中必须是系统级 machine-classes，实际 %s（Rank=%d）",
			rev.Layer.ID, rev.Layer.Rank)
	}
	if planRev.Layer != LayerMachineClasses || planRev.Op != "put" {
		t.Fatalf("反序生成的计划应是覆盖系统层的 put：%+v", planRev)
	}

	// 把反序计划落到存储：系统级关联被覆盖——证明仅由判定顺序反向导致。
	before, _ := s.Get(LayerMachineClasses, testPDF)
	if err := s.Put(planRev.Binding); err != nil {
		t.Fatal(err)
	}
	after, ok := s.Get(LayerMachineClasses, testPDF)
	if !ok {
		t.Fatal("系统层记录应存在")
	}
	if before.ProgID != sysReader.ProgID || after.ProgID != candOurs.ProgID {
		t.Fatalf("系统级关联未被反序写覆盖：before=%s after=%s", before.ProgID, after.ProgID)
	}
	if after.Owner != "godesktop" {
		t.Fatalf("覆盖后系统层 Owner 应为本应用：%+v", after)
	}

	// 对照：新版注册在同一原始状态上只做正序判定 + 优先级闸门，零写入。
	safe := seedStore(userReader, sysReader)
	res, err := Register(Request{
		Ext: testPDF, Owner: "godesktop", Candidate: candOurs, Store: safe, Probe: winProbe(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Action != ActionSkip {
		t.Fatalf("新版应让位：%s", res.Action)
	}
	if got, _ := safe.Get(LayerMachineClasses, testPDF); got.ProgID != sysReader.ProgID {
		t.Fatal("新版路径下系统级关联必须保持不变")
	}
	if got, _ := safe.Get(LayerUserChoice, testPDF); got.Owner != "reader" {
		t.Fatal("新版路径下阅读器 UserChoice 必须保持不变")
	}
	for _, c := range safe.Calls {
		if strings.HasPrefix(c, "put:") || strings.HasPrefix(c, "remove:") {
			t.Fatalf("新版让位路径不得有写操作：%v", safe.Calls)
		}
	}
}

// 代数化推广：集合中每一层都有有效记录时，正序选出 Rank 最大者，
// 反序选出 Rank 最小者——顺序结论不依赖具体夹具。
func TestResolveOrderIsMaxMinRank(t *testing.T) {
	s := seedStore(userReader, candOurs, sysReader)
	states, err := Snapshot(WindowsLayers(), testPDF, s, winProbe())
	if err != nil {
		t.Fatal(err)
	}
	if w := Resolve(states, OrderPrecedence); w.Layer.ID != LayerUserChoice {
		t.Fatalf("正序应选最高 Rank=100 的 UserChoice，实际 %s", w.Layer.ID)
	}
	if w := Resolve(states, OrderReversed); w.Layer.ID != LayerMachineClasses {
		t.Fatalf("反序应选最低 Rank=60 的 MachineClasses（系统级），实际 %s", w.Layer.ID)
	}

	// Linux 集合同理：反序落到系统/厂商层。
	linuxUser := mustBinding(LayerUserMimeConfig, "user-reader", "user-reader.desktop",
		"/usr/bin/user-reader", "user-reader")
	linuxSys := mustBinding(LayerSystemMimeData, "vendor", "vendor-pdf.desktop",
		"/usr/bin/vendor-pdf", "vendor-pdf")
	lp := StaticProbe{
		Files:   map[string]bool{linuxUser.Process.Exe: true, linuxSys.Process.Exe: true},
		Windows: map[string]bool{linuxUser.Window.Kind: true, linuxSys.Window.Kind: true},
	}
	ls := seedStore(linuxUser, linuxSys)
	lstates, err := Snapshot(LinuxLayers(), testPDF, ls, lp)
	if err != nil {
		t.Fatal(err)
	}
	if w := Resolve(lstates, OrderPrecedence); w.Layer.ID != LayerUserMimeConfig {
		t.Fatalf("Linux 正序应选用户配置层：%s", w.Layer.ID)
	}
	if w := Resolve(lstates, OrderReversed); w.Layer.ID != LayerSystemMimeData || w.Layer.Scope != ScopeSystem {
		t.Fatalf("Linux 反序应选系统厂商层：%+v", w)
	}
}

// ---- 6. 旧版两宗罪的对照复现 ----

func TestLegacyBlindWriteIsShadowedByOldHigherValue(t *testing.T) {
	// 旧版不读优先级，把自己写到用户层；UserChoice 里的旧阅读器仍在。
	s := seedStore(userReader)
	if err := LegacyRegister(s, testPDF, candOurs); err != nil {
		t.Fatal(err)
	}
	// 我们的记录确实写进去了……
	if got, _ := s.Get(LayerUserClasses, testPDF); got.Owner != "godesktop" {
		t.Fatalf("旧版应已写入用户层：%+v", got)
	}
	// ……但按真实优先级解析，生效的仍是旧的高优先级值——后装者总被旧值覆盖。
	states, _ := Snapshot(WindowsLayers(), testPDF, s, winProbe())
	w := Resolve(states, OrderPrecedence)
	if w.Binding.Owner == "godesktop" {
		t.Fatal("盲写不应成为生效默认：高优先级旧值必须压过新写")
	}
	if w.Binding.Owner != "reader" {
		t.Fatalf("生效关联应为旧阅读器，实际 Owner=%s", w.Binding.Owner)
	}
}

func TestLegacyRegisterOverwritesSystemLayer(t *testing.T) {
	s := seedStore(sysReader)
	legacy := candOurs
	legacy.Layer = LayerMachineClasses // 旧安装器固定写系统层
	if err := LegacyRegister(s, testPDF, legacy); err != nil {
		t.Fatal(err)
	}
	got, _ := s.Get(LayerMachineClasses, testPDF)
	if got.ProgID != candOurs.ProgID {
		t.Fatalf("旧版盲写应直接覆盖系统级关联：%+v", got)
	}
}

// ---- 7. 卸载：归属安全 + 空指向复现 ----

func TestUninstallRemovesOnlyOwnedRecords(t *testing.T) {
	s := seedStore(candOurs, userReader)
	plans, err := Uninstall(WindowsLayers(), testPDF, "godesktop", s)
	if err != nil {
		t.Fatal(err)
	}
	if len(plans) != 1 || plans[0].Layer != LayerUserClasses {
		t.Fatalf("应只删除本应用拥有的用户层记录：%+v", plans)
	}
	if _, ok := s.Get(LayerUserClasses, testPDF); ok {
		t.Fatal("自有关联记录应已删除")
	}
	if got, ok := s.Get(LayerUserChoice, testPDF); !ok || got.Owner != "reader" {
		t.Fatalf("阅读器的关联（Owner 不同）必须保留：%+v ok=%v", got, ok)
	}
}

func TestLegacyUninstallLeavesDanglingPointer(t *testing.T) {
	p := winProbe()
	s := seedStore(candOurs)

	// 旧版卸载器删除了程序文件，却没有清理关联键。
	delete(p.Files, candOurs.Process.Exe)

	states, err := Snapshot(WindowsLayers(), testPDF, s, p)
	if err != nil {
		t.Fatal(err)
	}
	st := StateByID(states, LayerUserClasses)
	if st == nil || st.Valid {
		t.Fatalf("程序文件删除后关联应判为无效空指向：%+v", st)
	}
	if !HasIssue(st.Issues, IssueDanglingProcess) {
		t.Fatalf("必须报 dangling-process：%+v", st.Issues)
	}

	// 新版卸载按 Owner 把残留记录清掉，空指向不再留在系统里。
	plans, err := Uninstall(WindowsLayers(), testPDF, "godesktop", s)
	if err != nil || len(plans) != 1 {
		t.Fatalf("新版卸载应清理一条自有记录：plans=%+v err=%v", plans, err)
	}
	if _, ok := s.Get(LayerUserClasses, testPDF); ok {
		t.Fatal("卸载后不应残留本应用关联")
	}
}

// ---- 8. 观测比率与新旧两版规模对照 ----

func TestObservedRatesCounts(t *testing.T) {
	if ObservedHijackFailRate != 0.12 || ObservedDanglingRate != 0.04 {
		t.Fatal("观测比率常量被改动")
	}
	if h, d := ExpectedCounts(1000); h != 120 || d != 40 {
		t.Fatalf("每千样本期望 120/40，实际 %d/%d", h, d)
	}
	if h, d := ExpectedCounts(10000); h != 1200 || d != 400 {
		t.Fatalf("每万样本期望 1200/400，实际 %d/%d", h, d)
	}
}

// TestOldNewVersionContrast 用 1000 个确定性安装案例把两版摆开：
// 前 120 个是“抢关联失败”型（阅读器已占高优先级），接下来 40 个是“空指向”型
// （旧卸载删文件留键），其余 840 个是正常空位。统计旧版复现的故障数与
// 新版路径的坏结果数——新版对 160 个故障案例全部安全处置。
func TestOldNewVersionContrast(t *testing.T) {
	const n = 1000
	hijackN, danglingN := ExpectedCounts(n)
	if hijackN != 120 || danglingN != 40 {
		t.Fatal("比率换算基线不对")
	}

	legacyHijackFail, legacyDangling := 0, 0
	newBad := 0

	for i := 0; i < n; i++ {
		switch {
		case i < hijackN:
			// A. 抢关联失败型：旧版盲写被 UserChoice 旧值压过。
			legacyStore := seedStore(userReader)
			if err := LegacyRegister(legacyStore, testPDF, candOurs); err != nil {
				t.Fatal(err)
			}
			states, _ := Snapshot(WindowsLayers(), testPDF, legacyStore, winProbe())
			if w := Resolve(states, OrderPrecedence); w.Binding.Owner != "godesktop" {
				legacyHijackFail++
			}
			// 新版：读优先级后让位，不产生写。
			newStore := seedStore(userReader)
			res, err := Register(Request{
				Ext: testPDF, Owner: "godesktop", Candidate: candOurs,
				Store: newStore, Probe: winProbe(),
			})
			if err != nil || res.Action != ActionSkip {
				newBad++
			}

		case i < hijackN+danglingN:
			// B. 空指向型：旧卸载删程序文件但留关联。
			p := winProbe()
			legacyStore := seedStore(candOurs)
			delete(p.Files, candOurs.Process.Exe)
			states, _ := Snapshot(WindowsLayers(), testPDF, legacyStore, p)
			if st := StateByID(states, LayerUserClasses); st != nil && !st.Valid {
				legacyDangling++
			}
			// 新版卸载按 Owner 清理，不留空指向。
			plans, err := Uninstall(WindowsLayers(), testPDF, "godesktop", legacyStore)
			if err != nil || len(plans) != 1 {
				newBad++
			}

		default:
			// C. 正常空位：两版都能写入；新版走完整读校验后注册。
			s := NewMemoryStore()
			res, err := Register(Request{
				Ext: testPDF, Owner: "godesktop", Candidate: candOurs, Store: s, Probe: winProbe(),
			})
			if err != nil || res.Action != ActionRegister {
				newBad++
			}
		}
	}

	if legacyHijackFail != hijackN {
		t.Fatalf("旧版抢关联失败应复现 %d 例（12%%），实际 %d", hijackN, legacyHijackFail)
	}
	if legacyDangling != danglingN {
		t.Fatalf("旧版空指向应复现 %d 例（4%%），实际 %d", danglingN, legacyDangling)
	}
	if newBad != 0 {
		t.Fatalf("新版路径在 %d 个案例上出现 %d 个坏结果", n, newBad)
	}
}

// ---- 9. 与真实窗口栈、文件系统探针的接线 ----

func TestManagerWindowCheckerAndOSProbe(t *testing.T) {
	m := window.New(model.Rect{X: 0, Y: 0, W: 1920, H: 1080})
	m.Open(model.Window{
		ID: "pdf-main", Title: "PDF 查看器", Kind: "pdf-viewer", Visible: true,
		Bounds: model.Rect{X: 100, Y: 100, W: 800, H: 600},
	})
	wc := ManagerWindowChecker{M: m}
	if !wc.WindowKindReady("pdf-viewer") {
		t.Fatal("窗口栈中可见的 pdf-viewer 应核对为就绪")
	}
	if wc.WindowKindReady("never-opened") {
		t.Fatal("未打开的窗口 Kind 不应就绪")
	}
	if err := m.Close("pdf-main"); err != nil {
		t.Fatal(err)
	}
	if wc.WindowKindReady("pdf-viewer") {
		t.Fatal("窗口关闭后窗口关联应不再就绪")
	}

	dir := t.TempDir()
	exe := filepath.Join(dir, "godesktop")
	if err := os.WriteFile(exe, []byte("fake-binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	op := OSProbe{Window: wc}
	if !op.FileExists(exe) {
		t.Fatal("临时可执行文件应被 OSProbe 判定存在")
	}
	if op.FileExists(filepath.Join(dir, "missing")) {
		t.Fatal("不存在的路径应判定为空指向")
	}
	if op.WindowKindReady("pdf-viewer") {
		t.Fatal("OSProbe 的窗口核对应委托给窗口检查器（窗口已关）")
	}

	// 用真实文件探针核对一条 Linux 候选：进程文件在临时目录中真实存在。
	b := PDFCandidate("godesktop", "godesktop-pdf.desktop", exe, "pdf-viewer")
	if issues := Verify(b, op); len(issues) != 1 || !HasIssue(issues, IssueMissingWindow) {
		t.Fatalf("进程存在但窗口已关，应只报窗口问题：%+v", issues)
	}
}

func TestRegisterRequiresStore(t *testing.T) {
	if _, err := Register(Request{Candidate: candOurs, Probe: winProbe()}); !errors.Is(err, ErrNoStore) {
		t.Fatalf("缺 Store 应返回 ErrNoStore：%v", err)
	}
	if _, err := Uninstall(nil, testPDF, "godesktop", nil); !errors.Is(err, ErrNoStore) {
		t.Fatalf("Uninstall 缺 Store 应返回 ErrNoStore：%v", err)
	}
}
