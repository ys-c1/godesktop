package autostart

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestMustNotifySetIsClosed(t *testing.T) {
	want := map[Scenario]bool{
		ScnEnableWriteFailed:  true,
		ScnDisableWriteFailed: true,
		ScnSystemDisabled:     true,
		ScnDriftUnrepaired:    true,
		ScnStateUnknownSticky: true,
		ScnBackendUnavailable: true,
	}
	if len(MustNotifySet) != len(want) {
		t.Fatalf("必须提示集合应为 %d 个，实为 %d：%v", len(want), len(MustNotifySet), MustNotifySet)
	}
	for s := range want {
		if !MustNotify(s) {
			t.Fatalf("%s 应在必须提示集合内", s)
		}
	}
	for s := range MustNotifySet {
		if !want[s] {
			t.Fatalf("集合外混入了 %s", s)
		}
	}
	// 所有集合外场景都必须裁决为不提示。
	outside := []Scenario{
		ScnEnableOK, ScnDisableOK, ScnIdempotent, ScnTransientRetryOK,
		ScnHealedDrift, ScnAckedStable, ScnReadTransient, ScnRenderOnly,
	}
	p := NewPolicy()
	for _, s := range outside {
		d := p.Decide(s, true, SystemState{ReadOK: true, Entry: true}, time.Now())
		if d.Notify {
			t.Fatalf("集合外场景 %s 不应产生通知", s)
		}
	}
}

func TestPolicyEpisodeDedupAndReopen(t *testing.T) {
	p := NewPolicy()
	sys := SystemState{ReadOK: true, Entry: true, Disabled: true, Source: "/tmp/godesktop.desktop"}
	now := time.Unix(1000, 0)

	d1 := p.Decide(ScnSystemDisabled, true, sys, now)
	if !d1.Notify || d1.Notification.Action != "open_system_settings" {
		t.Fatalf("首次系统禁用必须提示并引导系统设置：%+v", d1)
	}
	d2 := p.Decide(ScnSystemDisabled, true, sys, now.Add(time.Hour))
	if d2.Notify {
		t.Fatal("同一指纹的重复观测不应再次打断")
	}
	if p.NotifiedCount(d1.Fingerprint) != 2 {
		t.Fatal("指纹裁决计数应累计为 2")
	}
	// episode 解除（用户在系统设置中恢复）后 Close 指纹；同一禁用态日后复发
	// 必须作为新 episode 再次提示，而不是被历史去重永久抑制。
	p.Close(d1.Fingerprint)
	d3 := p.Decide(ScnSystemDisabled, true, sys, now.Add(24*time.Hour))
	if !d3.Notify {
		t.Fatal("episode 关闭后相同状态复发应再次提示")
	}
	// 指纹的构成字段变化（来源/条目/禁用位）也视为新 episode。
	d4 := p.Decide(ScnSystemDisabled, true, SystemState{ReadOK: true, Entry: true, Disabled: true, Source: "/etc/xdg/autostart/godesktop.desktop"}, now.Add(25*time.Hour))
	if !d4.Notify {
		t.Fatal("来源变化产生的新指纹应提示")
	}
}

func TestClassifyUsesVerifiedState(t *testing.T) {
	okOn := SystemState{ReadOK: true, Entry: true}
	offMissing := SystemState{ReadOK: true, Entry: false}
	disabled := SystemState{ReadOK: true, Entry: true, Disabled: true}
	readBad := SystemState{ReadOK: false}

	cases := []struct {
		name       string
		wanted     bool
		op         Op
		applyErr   error
		sys        SystemState
		readErr    error
		recovered  bool
		want       Scenario
		mustNotify bool
	}{
		{"开启成功", true, OpSet, nil, okOn, nil, false, ScnEnableOK, false},
		{"关闭成功", false, OpSet, nil, SystemState{ReadOK: true, Entry: false}, nil, false, ScnDisableOK, false},
		{"瞬时写重试成功", true, OpSet, nil, okOn, nil, true, ScnTransientRetryOK, false},
		{"显式开启写失败且条目缺失", true, OpSet, errors.New("denied"), offMissing, nil, false, ScnEnableWriteFailed, true},
		{"启动漂移缺失修复失败", true, OpObserve, errors.New("denied"), offMissing, nil, false, ScnDriftUnrepaired, true},
		{"系统禁用", true, OpObserve, nil, disabled, nil, false, ScnSystemDisabled, true},
		{"关闭未生效", false, OpSet, errors.New("denied"), okOn, nil, false, ScnDisableWriteFailed, true},
		{"读失败", true, OpObserve, nil, readBad, errors.New("io"), false, ScnStateUnknownSticky, true},
		{"后端不支持", true, OpSet, ErrUnsupported, readBad, ErrUnsupported, false, ScnBackendUnavailable, true},
		{"写入报错但读回已一致不算失败", true, OpSet, errors.New("ambiguous"), okOn, nil, false, ScnEnableOK, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := Classify(c.wanted, c.op, c.applyErr, c.sys, c.readErr, c.recovered)
			if got != c.want {
				t.Fatalf("Classify=%s， want %s", got, c.want)
			}
			if MustNotify(got) != c.mustNotify {
				t.Fatalf("场景 %s 的提示属性应为 must=%v", got, c.mustNotify)
			}
		})
	}
}

func TestXDGBackendRealFileCycle(t *testing.T) {
	root := t.TempDir()
	b := NewXDG("godesktop", root)
	path := b.Path()
	if !strings.HasSuffix(path, filepath.Join("autostart", "godesktop.desktop")) {
		t.Fatalf("路径不符合 XDG 约定：%s", path)
	}

	if _, err := b.Read(); err != nil {
		t.Fatal(err)
	}
	st, err := b.Read()
	if err != nil || st.Entry || !st.ReadOK {
		t.Fatalf("初始应为条目缺失但读取可信：%+v %v", st, err)
	}
	if err := b.Apply(true); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "[Desktop Entry]") || !strings.Contains(string(data), "X-GNOME-Autostart-enabled=true") {
		t.Fatalf("desktop 内容缺少必要键：\n%s", data)
	}
	st, err = b.Read()
	if err != nil || !st.EffectiveOn() {
		t.Fatalf("写入后应生效：%+v %v", st, err)
	}

	// 模拟系统设置把同一启动项禁用：追加禁用键（重复键取最后值）。
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString("Hidden=true\nX-GNOME-Autostart-enabled=false\n"); err != nil {
		t.Fatal(err)
	}
	f.Close()
	st, err = b.Read()
	if err != nil {
		t.Fatal(err)
	}
	if !st.Entry || !st.Disabled || st.EffectiveOn() {
		t.Fatalf("系统禁用后应 Entry+Disabled 且不生效：%+v", st)
	}
	if !strings.Contains(st.Detail, "Hidden=true") {
		t.Fatalf("应解析出禁用依据：%s", st.Detail)
	}

	if err := b.Apply(false); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("关闭后应删除 desktop 文件，stat err=%v", err)
	}
	if err := b.Apply(false); err != nil {
		t.Fatalf("重复删除应幂等成功：%v", err)
	}
}

// TestRebootSystemDisabledIsTheFifteenPercent 端到端复现题面主场景：
// 用户在应用内开启 → 重启（新 Manager、同一配置目录与意图文件）→
// 系统设置把启动项禁用（一成五）→ 对账必须给出且只给出一条回执；
// 托盘勾选位与设置快照读到同一状态；再次对账不重复打扰。
func TestRebootSystemDisabledIsTheFifteenPercent(t *testing.T) {
	root := t.TempDir()
	cfgRoot := filepath.Join(root, "config")
	intentPath := filepath.Join(root, "state", "intent.json")

	newMgr := func() (*Manager, *SliceNotifier) {
		note := &SliceNotifier{}
		m := New(Config{
			AppName:  "godesktop",
			Backend:  NewXDG("godesktop", cfgRoot),
			Store:    NewFileStore(intentPath),
			Notifier: note,
			Now:      func() time.Time { return time.Unix(1700000000, 0) },
		})
		return m, note
	}

	// 第一次运行：用户打开自启。
	m1, n1 := newMgr()
	res := m1.SetWanted(true)
	if res.Decision.Notify || !res.Status.EffectiveOn() {
		t.Fatalf("首次开启应成功且不提示：%+v", res.Decision)
	}
	if len(n1.All()) != 0 {
		t.Fatal("成功开启不应产生通知")
	}

	// 模拟重启：全新 Manager 从同一意图文件加载 Wanted=true。
	m2, n2 := newMgr()
	snap := m2.Snapshot()
	if !snap.Wanted {
		t.Fatal("重启后应从意图存储恢复 Wanted=true")
	}
	if notes := m2.Observe(); len(notes) != 0 {
		t.Fatalf("健康状态重启对账不应提示：%d 条", len(notes))
	}

	// 系统设置禁用同一启动项（与 XDG 后端读同一文件）。
	desk := filepath.Join(cfgRoot, "autostart", "godesktop.desktop")
	f, err := os.OpenFile(desk, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.WriteString("Hidden=true\n")
	f.Close()

	notes := m2.Observe()
	if len(notes) != 1 {
		t.Fatalf("系统禁用必须恰好提示一条，实为 %d：%+v", len(notes), n2.All())
	}
	nt := notes[0]
	if nt.Scenario != ScnSystemDisabled || nt.Action != "open_system_settings" {
		t.Fatalf("回执场景/动作不对：%+v", nt)
	}
	if len(n2.All()) != 1 {
		t.Fatalf("通知器应收到一条，实为 %d", len(n2.All()))
	}

	// 托盘菜单与设置快照必须读到同一状态：勾选位 false，状态行点明系统禁用。
	snap = m2.Snapshot()
	items := TrayItems(snap.Status)
	if items[0].Checked {
		t.Fatal("系统禁用时托盘勾选位必须为 false（与系统设置一致）")
	}
	if items[1].Label != StatusLabel(snap.Status) || !strings.Contains(items[1].Label, "系统设置禁用") {
		t.Fatalf("托盘状态行与快照文案不一致：%q vs %q", items[1].Label, snap.Label)
	}
	if items[0].Checked != snap.EffectiveOn() {
		t.Fatalf("托盘勾选位 %v 与设置快照生效态 %v 不同源", items[0].Checked, snap.EffectiveOn())
	}
	if snap.EffectiveOn() {
		t.Fatal("系统禁用时设置快照 effectiveOn 必须为 false")
	}

	// 同一 episode 再次对账：不重复打断，但状态仍可读。
	if notes := m2.Observe(); len(notes) != 0 {
		t.Fatalf("同一禁用 episode 不应重复提示，实为 %d", len(notes))
	}
	if got := m2.NotificationCount(); got != 1 {
		t.Fatalf("累计通知应为 1，实为 %d", got)
	}

	// 用户在托盘点击未勾选的开关 => Toggle 按实测态请求开启 => 后端清掉禁用键并修复。
	tr := m2.Toggle()
	if tr.Decision.Notify || !tr.Status.EffectiveOn() {
		t.Fatalf("托盘重试修复应成功且不提示：scn=%s notify=%v", tr.Status.Scenario, tr.Decision.Notify)
	}
	items = TrayItems(m2.Snapshot().Status)
	if !items[0].Checked {
		t.Fatal("修复后托盘勾选位应回到 checked")
	}

	// 复发：系统设置再次禁用同一启动项。上一 episode 已随修复 Close，
	// 相同指纹的新矛盾必须再给一条回执（累计 2 条），而不是被去重永久吞掉。
	f2, err := os.OpenFile(desk, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f2.WriteString("Hidden=true\n")
	f2.Close()
	recur := m2.Observe()
	if len(recur) != 1 || recur[0].Scenario != ScnSystemDisabled {
		t.Fatalf("复发的系统禁用应作为新 episode 提示一条：%+v", recur)
	}
	if got := m2.NotificationCount(); got != 2 {
		t.Fatalf("累计通知应为 2（首次+复发），实为 %d", got)
	}
}

func TestManagerFailurePaths(t *testing.T) {
	perm := errors.New("permission denied")

	t.Run("开启写入最终失败必须提示M1", func(t *testing.T) {
		note := &SliceNotifier{}
		m := New(Config{Backend: &MemoryBackend{ApplyErr: perm}, Store: NewMemoryStore(), Notifier: note})
		r := m.SetWanted(true)
		if r.Status.Scenario != ScnEnableWriteFailed || !r.Decision.Notify {
			t.Fatalf("应归类 M1 并提示：scn=%s decision=%+v", r.Status.Scenario, r.Decision)
		}
		if len(note.All()) != 1 || note.All()[0].Action != "retry" {
			t.Fatalf("应投递一条 retry 通知：%+v", note.All())
		}
		if m.Snapshot().Label == "" || !strings.Contains(m.Snapshot().Label, "启动项缺失") {
			t.Fatalf("状态行应如实反映缺失：%q", m.Snapshot().Label)
		}
	})

	t.Run("关闭删除失败必须提示M2", func(t *testing.T) {
		store := &MemoryStore{Wanted: true, Exists: true}
		be := &MemoryBackend{Entry: true, ApplyErr: perm}
		m := New(Config{Backend: be, Store: store, Notifier: &SliceNotifier{}})
		r := m.SetWanted(false)
		if r.Status.Scenario != ScnDisableWriteFailed || !r.Decision.Notify {
			t.Fatalf("应归类 M2 并提示：scn=%s", r.Status.Scenario)
		}
	})

	t.Run("启动漂移自愈成功静默", func(t *testing.T) {
		store := &MemoryStore{Wanted: true, Exists: true}
		be := &MemoryBackend{Entry: false} // Apply(true) 会重建
		note := &SliceNotifier{}
		m := New(Config{Backend: be, Store: store, Notifier: note})
		notes := m.Observe()
		if len(notes) != 0 || m.Snapshot().Scenario != ScnHealedDrift {
			t.Fatalf("自愈成功应静默且归类 healed：notes=%d scn=%s", len(notes), m.Snapshot().Scenario)
		}
	})

	t.Run("启动漂移修复失败提示M4", func(t *testing.T) {
		store := &MemoryStore{Wanted: true, Exists: true}
		be := &MemoryBackend{Entry: false, ApplyErr: perm}
		m := New(Config{Backend: be, Store: store, Notifier: &SliceNotifier{}})
		notes := m.Observe()
		if len(notes) != 1 || notes[0].Scenario != ScnDriftUnrepaired {
			t.Fatalf("应提示 M4：%+v", notes)
		}
	})

	t.Run("瞬时写错误重试成功不提示", func(t *testing.T) {
		be := &MemoryBackend{TransientApplyFailures: 2}
		m := New(Config{Backend: be, ApplyAttempts: 3, Notifier: &SliceNotifier{}})
		r := m.SetWanted(true)
		if r.Status.Scenario != ScnTransientRetryOK || r.Decision.Notify {
			t.Fatalf("重试成功应归集合外且不提示：scn=%s notify=%v", r.Status.Scenario, r.Decision.Notify)
		}
		if be.ApplyCalls != 3 {
			t.Fatalf("应重试到第 3 次成功，调用数=%d", be.ApplyCalls)
		}
	})

	t.Run("瞬时读错误恢复不提示并计数", func(t *testing.T) {
		store := &MemoryStore{Wanted: true, Exists: true}
		be := &MemoryBackend{Entry: true, TransientReadFailures: 2}
		m := New(Config{Backend: be, Store: store, ReadAttempts: 3, Notifier: &SliceNotifier{}})
		if notes := m.Observe(); len(notes) != 0 {
			t.Fatalf("读重试恢复后不应提示：%+v", notes)
		}
		if m.Metrics()[ScnReadTransient] != 1 {
			t.Fatalf("应记录一次读瞬时恢复观测：%v", m.Metrics())
		}
	})

	t.Run("持续读失败提示M5", func(t *testing.T) {
		be := &MemoryBackend{ReadErr: errors.New("io error")}
		m := New(Config{Backend: be, Notifier: &SliceNotifier{}})
		notes := m.Observe()
		if len(notes) != 1 || notes[0].Scenario != ScnStateUnknownSticky {
			t.Fatalf("持续读失败应提示 M5：%+v", notes)
		}
		if m.Snapshot().Label != StatusLabel(Status{Known: false}) {
			t.Fatalf("未知状态文案不对：%q", m.Snapshot().Label)
		}
	})

	t.Run("无后端提示M6", func(t *testing.T) {
		m := New(Config{Backend: &UnsupportedBackend{Reason: "test"}, Notifier: &SliceNotifier{}})
		r := m.SetWanted(true)
		if r.Status.Scenario != ScnBackendUnavailable || !r.Decision.Notify {
			t.Fatalf("应提示 M6：scn=%s", r.Status.Scenario)
		}
	})

	t.Run("重复设置同值归幂等且不提示", func(t *testing.T) {
		be := &MemoryBackend{Entry: true}
		m := New(Config{Backend: be, Notifier: &SliceNotifier{}})
		if r := m.SetWanted(true); r.Decision.Notify {
			t.Fatal("首次开启不应提示")
		}
		r2 := m.SetWanted(true)
		if r2.Status.Scenario != ScnIdempotent || r2.Decision.Notify {
			t.Fatalf("重复同值应幂等静默：scn=%s", r2.Status.Scenario)
		}
	})
}

func TestRefreshBeforeTrayReadsLatestSystemState(t *testing.T) {
	be := &MemoryBackend{Entry: true}
	store := &MemoryStore{Wanted: true, Exists: true}
	m := New(Config{Backend: be, Store: store})
	if s := m.Refresh(); !s.EffectiveOn() {
		t.Fatal("初始应读到生效")
	}
	// 外部（系统设置）禁用。
	be.mu.Lock()
	be.Disabled = true
	be.mu.Unlock()
	s := m.Refresh()
	if s.EffectiveOn() || !s.System.Disabled {
		t.Fatal("Refresh 应读到外部禁用后的最新真相")
	}
	items := TrayItems(m.Snapshot().Status)
	if items[0].Checked {
		t.Fatal("菜单勾选位必须随 Refresh 后的真相变 false")
	}
}
