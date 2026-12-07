package accessibility

// ScreenReader 模拟屏幕阅读器：跟着键盘焦点走，焦点落到哪就读哪。
// 它只能通过广播事件获知焦点变化——自绘控件不广播时，它的朗读目标就停在原地，即"跟丢"。
type ScreenReader struct {
	target string // 当前朗读的控件标识
	spoken []Event
}

// Emit 实现 Sink：收到焦点类事件就更新朗读目标；菜单开合事件记下但不移动目标。
func (s *ScreenReader) Emit(e Event) {
	s.spoken = append(s.spoken, e)
	switch e.Kind {
	case EventFocus:
		s.target = e.Control
	case EventMenuOpen, EventMenuClose:
		// 结构变化事件：读屏会播报开合状态，焦点目标仍由后续 focus 事件决定。
	}
}

// Target 返回读屏当前正在朗读的控件。
func (s *ScreenReader) Target() string { return s.target }

// Spoken 返回已朗读事件数。
func (s *ScreenReader) Spoken() int { return len(s.spoken) }

// 保证 *ScreenReader 实现 Sink。
var _ Sink = (*ScreenReader)(nil)

// Point 标识一个必须广播焦点的位置。
type Point struct {
	ID   string
	Role Role
	Why  string
}

// RequiredPoints 返回必须向辅助技术广播焦点/结构变化的位置集合。
// 缺一个位置，读屏就在该位置跟丢或读到旧内容。
func RequiredPoints() []Point {
	return []Point{
		{ID: "window-activate", Role: RoleWindow, Why: "窗口被聚焦/置顶时必须广播窗口焦点，否则读屏停留在旧窗口"},
		{ID: "menu-open", Role: RoleMenu, Why: "自绘菜单展开必须广播结构变化，否则读屏不知道菜单出现"},
		{ID: "menu-item-focus", Role: RoleMenuItem, Why: "自绘菜单项间移动必须逐条广播焦点，否则读屏不读下一条"},
		{ID: "menu-close", Role: RoleMenu, Why: "自绘菜单收起必须广播，否则读屏停在旧菜单项"},
		{ID: "list-enter", Role: RoleList, Why: "焦点进入列表必须广播容器与总行数，否则用户以为只有一行"},
		{ID: "list-row-focus", Role: RoleListItem, Why: "列表逐行移动必须逐条广播，事件须带序号与总数"},
		{ID: "tray-level", Role: RoleTrayItem, Why: "托盘各层级（含子菜单）都要广播层级与路径，否则读屏只读第一层"},
	}
}

// Step 是一次键盘焦点跳转。Custom=true 表示焦点落进自绘控件，
// 这类跳转只有在控件主动广播时读屏才能跟上。act 执行真实的焦点移动，
// 闭包内的控件在构建时已绑定本次运行的 sink。
type Step struct {
	Name   string
	Target string // 焦点实际到达、读屏应当朗读的控件
	Custom bool
	Act    func() // 执行真实的焦点移动，闭包内控件在构建时已绑定本次运行的 sink
}

// Report 是一版（有广播/无广播）的跟丢核对结果。
type Report struct {
	Mode        string
	Steps       int
	CustomSteps int // 落进自绘控件的跳转次数
	Lost        int // 读屏跟丢次数：焦点已动但朗读目标没跟上
	Events      int // 实际广播的事件数
}

// LostPercent 返回跟丢占比（按全部跳转步数计）。
func (r Report) LostPercent() int {
	if r.Steps == 0 {
		return 0
	}
	return r.Lost * 100 / r.Steps
}

// Run 按同一套步骤脚本跑一版。
// broadcast=false 时控件以 nil sink 构建（无广播版）；
// broadcast=true 时事件同时送到读屏模拟器与记录器（有广播版）。
func Run(build func(Sink) []Step, broadcast bool) (Report, *ScreenReader, *Recorder) {
	sr := &ScreenReader{}
	rec := &Recorder{}
	var sink Sink
	rep := Report{Mode: "no-broadcast"}
	if broadcast {
		rep.Mode = "broadcast"
		sink = MultiSink{sr, rec}
	}
	// nil sink 时 build 内控件静默，这正是无广播版。

	for _, st := range build(sink) {
		rep.Steps++
		if st.Act != nil {
			st.Act()
		}
		if st.Custom {
			rep.CustomSteps++
			// 自绘跳转：能否跟上完全取决于控件是否广播。
			if sr.Target() != st.Target {
				rep.Lost++
			}
			continue
		}
		// 原生控件由系统自动广播，与我们的 sink 开关无关，直接喂给读屏。
		sr.Emit(Event{Kind: EventFocus, Role: RoleNative, Control: st.Target, Name: st.Name})
		if sr.Target() != st.Target {
			rep.Lost++
		}
	}
	rep.Events = rec.Len()
	return rep, sr, rec
}

// Delta 返回无广播版相对有广播版多出的跟丢次数，即补上广播后消除的跟丢量。
func Delta(noBroadcast, withBroadcast Report) int {
	return noBroadcast.Lost - withBroadcast.Lost
}
