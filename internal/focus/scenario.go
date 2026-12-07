package focus

import "strconv"

// Step 是会话中的一次输入。Key 为 open 或 close 时不计入按键数。
type Step struct {
	Key      string // open / close / char / tab / stabbage / enter
	Intended string // 意图落点
	InDialog bool   // 该按键意图落在弹窗内
}

// ReadPoint 是一个读屏必须播报的时机。
type ReadPoint string

const (
	ReadDialogOpen ReadPoint = "弹窗打开并播报弹窗名"
	ReadInitial    ReadPoint = "初始焦点控件"
	ReadMove1      ReadPoint = "第一次 Tab 后的控件"
	ReadMove2      ReadPoint = "第二次 Tab 后的控件"
	ReadMove3      ReadPoint = "Shift+Tab 后的控件"
	ReadReturn     ReadPoint = "关闭后归还的控件"
)

// RequiredReads 是六类必读时机的顺序。
var RequiredReads = []ReadPoint{ReadDialogOpen, ReadInitial, ReadMove1, ReadMove2, ReadMove3, ReadReturn}

// Report 是一次完整会话的计数结果。
type Report struct {
	Version             string
	Policy              Policy
	TotalKeys           int
	DialogKeys          int
	Misdirected         int
	RequiredReadCount   int
	Reads               int
	MissedReads         int
	PostCloseWant       string
	PostCloseGot        string
	PostCloseMismatched bool
	MisdirectedRatio    float64
}

// Ratio 返回误输入占比，范围 0..1。
func (r Report) Ratio() float64 { return r.MisdirectedRatio }

// Intent 是“打开弹窗→在弹窗里输入→关闭→继续输入”的一整段脚本。
type Intent struct {
	Dialog Modal
	Steps  []Step
}

// DefaultIntent 返回一段固定脚本：50 次按键，弹窗打开期间 19 次。
// 19/50 = 38%，与现场反馈的误输入占比一致，可逐键核对。
func DefaultIntent() Intent {
	var steps []Step
	for i := 0; i < 15; i++ {
		steps = append(steps, Step{Key: "char", Intended: "field-2"})
	}
	steps = append(steps, Step{Key: "open"})
	for i := 0; i < 5; i++ {
		steps = append(steps, Step{Key: "char", Intended: "dlg-name", InDialog: true})
	}
	steps = append(steps, Step{Key: "tab", Intended: "dlg-note", InDialog: true})
	for i := 0; i < 5; i++ {
		steps = append(steps, Step{Key: "char", Intended: "dlg-note", InDialog: true})
	}
	steps = append(steps, Step{Key: "tab", Intended: "dlg-ok", InDialog: true})
	steps = append(steps, Step{Key: "enter", Intended: "dlg-ok", InDialog: true})
	steps = append(steps, Step{Key: "stabbage", Intended: "dlg-note", InDialog: true})
	for i := 0; i < 5; i++ {
		steps = append(steps, Step{Key: "char", Intended: "dlg-note", InDialog: true})
	}
	steps = append(steps, Step{Key: "close"})
	steps = append(steps, Step{Key: "tab", Intended: "field-1"})
	for i := 0; i < 15; i++ {
		steps = append(steps, Step{Key: "char", Intended: "field-1"})
	}
	return Intent{
		Dialog: Modal{
			ID: "dlg-rename", Name: "重命名", Window: "main",
			Initial:  "dlg-name",
			Controls: []string{"dlg-name", "dlg-note", "dlg-ok", "dlg-cancel"},
			Trigger:  "save",
			Fallback: "form-root",
		},
		Steps: steps,
	}
}

// RunSession 用给定策略跑完整脚本并计数。
func RunSession(p Policy, version string, in Intent) (Report, error) {
	m := New(p)
	for _, t := range backgroundTargets() {
		if err := m.Register(t); err != nil {
			return Report{}, err
		}
	}
	for _, id := range in.Dialog.Controls {
		if err := m.Register(dialogTarget(id)); err != nil {
			return Report{}, err
		}
	}
	if err := m.Focus("field-2"); err != nil {
		return Report{}, err
	}

	r := Report{Version: version, Policy: p, PostCloseWant: "save", RequiredReadCount: len(RequiredReads)}
	var checkEnter, checkInitial, checkMove1, checkMove2, checkMove3, checkReturn bool
	var tabInDialog int

	for _, s := range in.Steps {
		switch s.Key {
		case "open":
			if err := m.OpenModal(in.Dialog); err != nil {
				return Report{}, err
			}
			checkEnter = hasEvent(m.Events(), TimingEnter, in.Dialog.ID)
			checkInitial = hasEvent(m.Events(), TimingEnter, m.initial(in.Dialog)) && m.FocusedID() == m.initial(in.Dialog)
		case "close":
			got, err := m.CloseModal(in.Dialog.ID)
			if err != nil {
				return Report{}, err
			}
			r.PostCloseGot = got
			r.PostCloseMismatched = got != r.PostCloseWant
			checkReturn = hasEvent(m.Events(), TimingLeave, r.PostCloseWant) && got == r.PostCloseWant
		default:
			r.TotalKeys++
			if s.InDialog {
				r.DialogKeys++
			}
			before := len(m.Events())
			route(m, s.Key)
			// 意图在弹窗内、落点却在弹窗外 → 误输入。
			if s.InDialog && !m.topHasFocus() {
				r.Misdirected++
			}
			if m.top() != nil {
				switch s.Key {
				case "tab":
					tabInDialog++
					if tabInDialog == 1 {
						checkMove1 = newEventSince(m.Events(), before, TimingSustain, "dlg-note")
					} else if tabInDialog == 2 {
						checkMove2 = newEventSince(m.Events(), before, TimingSustain, "dlg-ok")
					}
				case "stabbage":
					checkMove3 = newEventSince(m.Events(), before, TimingSustain, "dlg-note")
				}
			}
		}
	}

	for _, ok := range []bool{checkEnter, checkInitial, checkMove1, checkMove2, checkMove3, checkReturn} {
		if ok {
			r.Reads++
		}
	}
	r.MissedReads = r.RequiredReadCount - r.Reads
	if r.TotalKeys > 0 {
		r.MisdirectedRatio = float64(r.Misdirected) / float64(r.TotalKeys)
	}
	return r, nil
}

func route(m *Manager, key string) {
	switch key {
	case "tab":
		_, _ = m.Tab(false)
	case "stabbage":
		_, _ = m.Tab(true)
	default:
		// 字符与回车都走按键路由；文本输入即视作一次按键。
		_ = m.RouteKey(key)
	}
}

func (m *Manager) topHasFocus() bool {
	f := m.top()
	return f != nil && f.has(m.focused)
}

func hasEvent(evs []Event, timing Timing, target string) bool {
	for _, e := range evs {
		if e.Timing == timing && e.Target == target {
			return true
		}
	}
	return false
}

func newEventSince(evs []Event, from int, timing Timing, target string) bool {
	if from > len(evs) {
		from = len(evs)
	}
	for _, e := range evs[from:] {
		if e.Timing == timing && e.Target == target {
			return true
		}
	}
	return false
}

func backgroundTargets() []Target {
	out := []Target{
		{ID: "titlebar", Role: RoleTitleBar, Name: "主页 - 标题栏", Window: "main"},
		{ID: "form-root", Role: RoleContent, Name: "表单", Window: "main"},
		{ID: "save", Role: RoleButton, Name: "保存", Window: "main"},
	}
	for i := 1; i <= 4; i++ {
		n := strconv.Itoa(i)
		out = append(out, Target{ID: "field-" + n, Role: RoleTextbox, Name: "字段" + n, Window: "main"})
	}
	return out
}

func dialogTarget(id string) Target {
	names := map[string]string{
		"dlg-name": "名称", "dlg-note": "备注", "dlg-ok": "确定", "dlg-cancel": "取消",
	}
	role := RoleTextbox
	if id == "dlg-ok" || id == "dlg-cancel" {
		role = RoleButton
	}
	return Target{ID: id, Role: role, Name: names[id], Window: "main"}
}
