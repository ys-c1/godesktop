// Package association 处理 PDF 等扩展名的安装期文件关联：优先级判定、注册前通读、
// 窗口与进程双核对、归属安全的卸载清理。
//
// 背景（对应线上反馈的两类故障）：
//   - 旧版安装器在安装时直接写 PDF 关联，不读已有优先级。用户后来装了阅读器，
//     系统里已存在更高优先级的有效关联，旧版写入在解析时被旧值压过
//     （“抢关联失败”，观测占比 12%）；若旧版按反序遍历判定集合、就地覆盖第一个
//     命中的层，还会直接覆盖系统级关联。
//   - 旧版卸载只删程序文件、不清理关联键，残留记录的 open 命令指向已删除的可执行
//     文件，形成“空指向”（观测占比 4%）。
//
// 关联优先级的判定集合（按默认打开程序的咨询顺序，Rank 越大优先级越高）：
//
//	Windows（注册表）:
//	  user-choice       Rank 100  HKCU\Software\Microsoft\Windows\CurrentVersion\
//	                            Explorer\FileExts\.pdf\UserChoice（ProgId + 受保护 Hash，禁止直接写）
//	  user-classes      Rank  80  HKCU\Software\Classes\.pdf（每用户扩展名→ProgId）
//	  machine-classes   Rank  60  HKLM\Software\Classes\.pdf（系统级关联，注册前必读）
//	  HKEY_CLASSES_ROOT 是 user-classes 与 machine-classes 的合并视图（用户层覆盖系统层）；
//	  ProgId 下的 shell\open\command 把扩展名映射落到“进程关联”，属于另一维核对。
//
//	Linux / freedesktop（mimeapps.list，[Default Applications] 优先）:
//	  user-mimeapps-config   Rank 100  $XDG_CONFIG_HOME/mimeapps.list（通常 ~/.config）
//	  user-mimeapps-data     Rank  80  $XDG_DATA_HOME/applications/mimeapps.list
//	  system-mimeapps-config Rank  60  $XDG_CONFIG_DIRS/mimeapps.list（/etc/xdg）【系统级】
//	  system-mimeapps-data   Rank  40  $XDG_DATA_DIRS/applications/mimeapps.list（/usr/share）【系统/厂商】
//
//	macOS（LaunchServices）:
//	  user-launchservices Rank 100  ~/Library/Preferences/com.apple.LaunchServices/...secure.plist
//	  system-infoplist    Rank  60  应用包 Contents/Info.plist 的 CFBundleDocumentTypes
//
// 本包是平台中立的判定内核：注册表 / mimeapps / LaunchServices 的具体读写由 Store
// 适配实现，进程文件与窗口就绪状态由 Probe 注入，保证逻辑可在任意平台单测。
package association

import (
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
)

// PDFExt 是本模块负责的扩展名。
const PDFExt = ".pdf"

// 线上观测比率（题目给定统计）：抢关联失败一成二，空指向百分之四。
const (
	ObservedHijackFailRate = 0.12
	ObservedDanglingRate   = 0.04
)

// 哨兵错误，便于调用方 errors.Is 区分。
var (
	ErrNoStore          = errors.New("association: 未提供关联存储")
	ErrInvalidCandidate = errors.New("association: 候选关联未通过窗口/进程核对")
	ErrProtectedLayer   = errors.New("association: 目标层受系统保护（如 Windows UserChoice Hash），禁止直接写入")
	ErrUnknownPlatform  = errors.New("association: 未知平台")
)

// Scope 标识关联层的作用域。
type Scope int

const (
	ScopeUser   Scope = 1 // 用户级（HKCU / ~/.config / 用户 LaunchServices）
	ScopeSystem Scope = 2 // 系统级（HKLM / /etc、/usr/share / 系统 Info.plist）
)

// LayerID 是判定集合中一个关联层的稳定标识。
type LayerID string

const (
	// Windows 三层直接扩展名映射。
	LayerUserChoice     LayerID = "user-choice"
	LayerUserClasses    LayerID = "user-classes"
	LayerMachineClasses LayerID = "machine-classes"

	// Linux/freedesktop 四层 mimeapps。
	LayerUserMimeConfig   LayerID = "user-mimeapps-config"
	LayerUserMimeData     LayerID = "user-mimeapps-data"
	LayerSystemMimeConfig LayerID = "system-mimeapps-config"
	LayerSystemMimeData   LayerID = "system-mimeapps-data"

	// macOS 两层。
	LayerUserLaunchServices LayerID = "user-launchservices"
	LayerSystemInfoPlist    LayerID = "system-infoplist"
)

// Platform 选择判定集合的平台形态。
type Platform string

const (
	PlatformWindows Platform = "windows"
	PlatformLinux   Platform = "linux"
	PlatformMacOS   Platform = "macos"
)

// Layer 是优先级判定集合中的一层。Rank 越大，解析默认关联时越先被咨询。
type Layer struct {
	ID         LayerID
	Name       string
	Scope      Scope
	Rank       int
	WindowsKey string // Windows 注册表落点（文档/诊断）
	LinuxPath  string // freedesktop 落点（文档/诊断）
	MacPath    string // macOS 落点（文档/诊断）
	Protected  bool   // 受系统保护、禁止安装器直接写（UserChoice 的 Hash）
}

// WindowsLayers 返回 Windows 关联优先级判定集合，按优先级从高到低。
func WindowsLayers() []Layer {
	return []Layer{
		{
			ID: LayerUserChoice, Name: "用户默认选择 UserChoice", Scope: ScopeUser, Rank: 100,
			WindowsKey: `HKCU\Software\Microsoft\Windows\CurrentVersion\Explorer\FileExts\.pdf\UserChoice`,
			Protected:  true,
		},
		{
			ID: LayerUserClasses, Name: "每用户扩展名映射 HKCU\\Software\\Classes", Scope: ScopeUser, Rank: 80,
			WindowsKey: `HKCU\Software\Classes\.pdf`,
		},
		{
			ID: LayerMachineClasses, Name: "系统级扩展名映射 HKLM\\Software\\Classes", Scope: ScopeSystem, Rank: 60,
			WindowsKey: `HKLM\Software\Classes\.pdf`,
		},
	}
}

// LinuxLayers 返回 freedesktop mimeapps 判定集合，按优先级从高到低。
func LinuxLayers() []Layer {
	return []Layer{
		{
			ID: LayerUserMimeConfig, Name: "用户 mimeapps 配置", Scope: ScopeUser, Rank: 100,
			LinuxPath: "$XDG_CONFIG_HOME/mimeapps.list（通常 ~/.config/mimeapps.list）[Default Applications]",
		},
		{
			ID: LayerUserMimeData, Name: "用户数据目录 mimeapps", Scope: ScopeUser, Rank: 80,
			LinuxPath: "$XDG_DATA_HOME/applications/mimeapps.list（~/.local/share/applications/mimeapps.list）",
		},
		{
			ID: LayerSystemMimeConfig, Name: "系统管理员 mimeapps 配置", Scope: ScopeSystem, Rank: 60,
			LinuxPath: "$XDG_CONFIG_DIRS/mimeapps.list（/etc/xdg/mimeapps.list）",
		},
		{
			ID: LayerSystemMimeData, Name: "系统/厂商 mimeapps 数据", Scope: ScopeSystem, Rank: 40,
			LinuxPath: "$XDG_DATA_DIRS/applications/mimeapps.list（/usr/share/applications/mimeapps.list）",
		},
	}
}

// MacOSLayers 返回 macOS LaunchServices 判定集合，按优先级从高到低。
func MacOSLayers() []Layer {
	return []Layer{
		{
			ID: LayerUserLaunchServices, Name: "用户 LaunchServices 处理器", Scope: ScopeUser, Rank: 100,
			MacPath: "~/Library/Preferences/com.apple.LaunchServices/com.apple.launchservices.secure.plist",
		},
		{
			ID: LayerSystemInfoPlist, Name: "应用包文档类型 Info.plist", Scope: ScopeSystem, Rank: 60,
			MacPath: "*.app/Contents/Info.plist 的 CFBundleDocumentTypes",
		},
	}
}

// PrioritySet 按平台返回判定集合；空平台默认 Windows。
func PrioritySet(p Platform) []Layer {
	switch p {
	case PlatformLinux:
		return LinuxLayers()
	case PlatformMacOS:
		return MacOSLayers()
	case PlatformWindows, "":
		return WindowsLayers()
	default:
		return nil
	}
}

// LayerByID 在集合中查找层，找不到返回零值与 false。
func LayerByID(layers []Layer, id LayerID) (Layer, bool) {
	for _, l := range layers {
		if l.ID == id {
			return l, true
		}
	}
	return Layer{}, false
}

// DefaultTarget 返回候选注册应写入的默认层：优先级最高的非保护用户层
// （Windows 下跳过受 Hash 保护的 UserChoice，落到 HKCU\Software\Classes）。
func DefaultTarget(layers []Layer) LayerID {
	var best Layer
	found := false
	for _, l := range layers {
		if l.Scope != ScopeUser || l.Protected {
			continue
		}
		if !found || l.Rank > best.Rank {
			best, found = l, true
		}
	}
	if found {
		return best.ID
	}
	for _, l := range layers { // 兜底：最高优先级层
		if !found || l.Rank > best.Rank {
			best, found = l, true
		}
	}
	return best.ID
}

// NormalizeExt 统一扩展名：去空白、转小写、补前导点。
func NormalizeExt(ext string) string {
	ext = strings.ToLower(strings.TrimSpace(ext))
	if ext == "" {
		return ""
	}
	if !strings.HasPrefix(ext, ".") {
		ext = "." + ext
	}
	return ext
}

// ProcessBinding 是“进程关联”：shell open 命令行与其解析出的可执行目标。
type ProcessBinding struct {
	Command string // 原始命令行，例如 `"C:\Apps\godesktop.exe" --pdf "%1"`
	Exe     string // 解析出的可执行文件路径
	Args    string // 其余参数（含 %1 占位）
}

// WindowBinding 是“窗口关联”：激活后承接文档的窗口/处理器，Kind 对应
// internal/model.Window.Kind（由 internal/window.Manager 的快照核对）。
type WindowBinding struct {
	Kind string // 窗口类型，如 "pdf-viewer"
	ID   string // 可选窗口实例 ID
}

// Binding 是判定集合中某一层对一个扩展名的一条关联记录。
type Binding struct {
	Layer   LayerID
	Ext     string
	ProgID  string // Windows ProgId / Linux desktop 文件 ID / macOS UTI 处理器
	Owner   string // 写入方标识，卸载时只清理本 Owner 的记录
	Process ProcessBinding
	Window  WindowBinding
}

// ParseCommand 从 open 命令行解析可执行路径与参数。
// 支持带引号且含空格的路径、无引号路径，以及 %1/%* 占位参数。
func ParseCommand(cmd string) (exe, args string) {
	s := strings.TrimSpace(cmd)
	if s == "" {
		return "", ""
	}
	if s[0] == '"' {
		if end := strings.IndexByte(s[1:], '"'); end >= 0 {
			exe = s[1 : 1+end]
			args = strings.TrimSpace(s[1+end+1:])
			return exe, args
		}
		// 只有前引号没有后引号：去掉前引号整体视为路径。
		return strings.Trim(s, `"`), ""
	}
	if i := strings.IndexByte(s, ' '); i >= 0 {
		return s[:i], strings.TrimSpace(s[i+1:])
	}
	return s, ""
}

// PDFCandidate 构造一条合法的 PDF 关联候选，命令行自动带 "%1" 占位并解析进程路径。
func PDFCandidate(owner, progID, exePath, windowKind string) Binding {
	cmd := `"` + exePath + `" "%1"`
	exe, args := ParseCommand(cmd)
	return Binding{
		Ext:     PDFExt,
		ProgID:  progID,
		Owner:   owner,
		Process: ProcessBinding{Command: cmd, Exe: exe, Args: args},
		Window:  WindowBinding{Kind: windowKind},
	}
}

// IssueCode 标识核对发现的问题类别。
type IssueCode string

const (
	IssueEmptyCommand    IssueCode = "empty-command"    // 没有可执行命令
	IssueDanglingProcess IssueCode = "dangling-process" // 进程目标不存在：空指向
	IssueMissingWindow   IssueCode = "missing-window"   // 窗口关联未注册/不可用
)

// Issue 是一条关联记录的核对问题。
type Issue struct {
	Code   IssueCode
	Detail string
}

// Probe 是窗口与进程核对的接缝：生产侧用 os.Stat + 窗口栈适配，测试用静态表。
type Probe interface {
	FileExists(path string) bool
	WindowKindReady(kind string) bool
}

// Verify 核对一条关联的进程关联与窗口关联，返回全部问题；空切片表示可用。
// p 为 nil 时只做结构性检查（命令/窗口 Kind 非空），不做存在性核对。
func Verify(b Binding, p Probe) []Issue {
	var issues []Issue
	exe := strings.TrimSpace(b.Process.Exe)
	if exe == "" {
		exe, _ = ParseCommand(b.Process.Command)
	}
	if strings.TrimSpace(exe) == "" {
		issues = append(issues, Issue{Code: IssueEmptyCommand, Detail: "关联缺少 open 命令"})
	} else if p != nil && !p.FileExists(exe) {
		issues = append(issues, Issue{Code: IssueDanglingProcess, Detail: "进程目标不存在：" + exe})
	}
	if strings.TrimSpace(b.Window.Kind) == "" {
		issues = append(issues, Issue{Code: IssueMissingWindow, Detail: "关联未声明承接窗口 Kind"})
	} else if p != nil && !p.WindowKindReady(b.Window.Kind) {
		issues = append(issues, Issue{Code: IssueMissingWindow, Detail: "窗口 Kind 未就绪：" + b.Window.Kind})
	}
	return issues
}

// HasIssue 报告问题列表中是否包含指定类别。
func HasIssue(issues []Issue, code IssueCode) bool {
	for _, is := range issues {
		if is.Code == code {
			return true
		}
	}
	return false
}

// Store 是关联层读写接缝；MemoryStore 供测试与内核演示，
// 生产侧由注册表 / mimeapps.list / LaunchServices 适配实现。
type Store interface {
	Read(layer LayerID, ext string) (Binding, bool, error)
	Put(b Binding) error
	Remove(layer LayerID, ext string) error
}

// State 是判定集合中一层的一次快照：记录内容 + 双核对结果。
type State struct {
	Layer   Layer
	Present bool
	Binding Binding
	Issues  []Issue
	Valid   bool
}

// Snapshot 按 layers 的顺序把判定集合逐层读一遍，并对每条存在的记录做
// 窗口+进程核对。即使某层没有记录也会发起 Read——保证系统级层被读到。
func Snapshot(layers []Layer, ext string, s Store, p Probe) ([]State, error) {
	if s == nil {
		return nil, ErrNoStore
	}
	ext = NormalizeExt(ext)
	out := make([]State, 0, len(layers))
	for _, l := range layers {
		st := State{Layer: l}
		b, ok, err := s.Read(l.ID, ext)
		if err != nil {
			return nil, fmt.Errorf("读取关联层 %s 失败: %w", l.ID, err)
		}
		if ok {
			st.Present = true
			st.Binding = b
			st.Issues = Verify(b, p)
			st.Valid = len(st.Issues) == 0
		}
		out = append(out, st)
	}
	return out, nil
}

// StateByID 在快照中按层 ID 查找。
func StateByID(states []State, id LayerID) *State {
	for i := range states {
		if states[i].Layer.ID == id {
			return &states[i]
		}
	}
	return nil
}

// Order 控制判定集合的遍历方向——这是“判定顺序”的形式化。
type Order int

const (
	// OrderPrecedence 按 Rank 从高到低：系统解析默认程序的真实咨询顺序。
	OrderPrecedence Order = iota
	// OrderReversed 按 Rank 从低到高：反序，第一个命中的是系统级底层。
	OrderReversed
)

// orderedStates 按遍历方向返回状态的副本。
func orderedStates(states []State, order Order) []State {
	out := append([]State(nil), states...)
	if order == OrderReversed {
		sort.SliceStable(out, func(i, j int) bool {
			return out[i].Layer.Rank < out[j].Layer.Rank
		})
	}
	return out
}

// Resolve 按指定顺序遍历判定集合，返回第一个“存在且双核对通过”的有效绑定。
// 正确顺序 OrderPrecedence 选出的就是系统当前真正生效的默认关联；
// OrderReversed 选出的是优先级最低的有效层（Windows 即系统级 MachineClasses）。
func Resolve(states []State, order Order) *State {
	ordered := orderedStates(states, order)
	for i := range ordered {
		if ordered[i].Present && ordered[i].Valid {
			return &ordered[i]
		}
	}
	return nil
}

// Plan 是一次注册/卸载要对存储执行的动作。
type Plan struct {
	Op      string // "put" | "remove"
	Layer   LayerID
	Binding Binding // Op=put 时有效
}

// Action 是新版注册判定的结论。
type Action string

const (
	ActionReject     Action = "reject"     // 候选自身窗口/进程核对不过
	ActionProtected  Action = "protected"  // 候选目标层受系统保护
	ActionIdempotent Action = "idempotent" // 现有有效关联就是本应用
	ActionSkip       Action = "skip"       // 已有有效关联，按优先级让位，不写
	ActionRegister   Action = "register"   // 无有效关联，空位注册
	ActionRepair     Action = "repair"     // 存在空指向/窗口缺失记录，修复后注册
)

// Result 是一次注册判定与执行的完整结果。
type Result struct {
	Action  Action
	Winner  *State
	States  []State
	Plans   []Plan
	Reasons []string
}

// Request 是新版注册的输入。
type Request struct {
	Ext       string  // 扩展名，空则用 Candidate.Ext 或 PDFExt
	Owner     string  // 本应用标识（覆盖 Candidate.Owner）
	Candidate Binding // 想注册的关联；Layer 为空时用 DefaultTarget
	Layers    []Layer // 判定集合；nil 用 WindowsLayers()
	Store     Store   // 关联存储（必填）
	Probe     Probe   // 窗口/进程核对（可为 nil，仅结构检查）
}

// sameHandler 判断两条记录是否指向同一个处理器（ProgId + 进程路径 + 窗口 Kind）。
func sameHandler(a, b Binding) bool {
	ae := strings.ToLower(strings.TrimSpace(a.Process.Exe))
	be := strings.ToLower(strings.TrimSpace(b.Process.Exe))
	return strings.EqualFold(a.ProgID, b.ProgID) && ae == be &&
		strings.EqualFold(a.Window.Kind, b.Window.Kind)
}

// Evaluate 基于已读快照做新版优先级判定（纯函数，不触碰 Store）。
// 规则：候选先过双核对与保护层检查；再按正确顺序解析当前有效关联——
// 已是自己则幂等；存在任何其他有效关联则让位（不抢用户阅读器、不碰系统层）；
// 没有有效关联时才注册，并顺手清理本 Owner 在其他层的空指向残留。
func Evaluate(req Request, states []State) *Result {
	res := &Result{States: states}
	layers := req.Layers
	if len(layers) == 0 {
		layers = WindowsLayers()
	}
	cand := req.Candidate
	if req.Owner != "" {
		cand.Owner = req.Owner
	}
	cand.Ext = NormalizeExt(firstNonEmpty(req.Ext, cand.Ext, PDFExt))

	targetID := cand.Layer
	var target Layer
	if targetID == "" {
		targetID = DefaultTarget(layers)
		cand.Layer = targetID
		target, _ = LayerByID(layers, targetID)
	} else {
		target, _ = LayerByID(layers, targetID)
		cand.Layer = targetID
	}

	// 1) 注册的候选自己必须先通过窗口与进程核对——不能制造新的空指向。
	if issues := Verify(cand, req.Probe); len(issues) > 0 {
		res.Action = ActionReject
		for _, is := range issues {
			res.Reasons = append(res.Reasons, string(is.Code)+": "+is.Detail)
		}
		return res
	}

	// 2) 受保护层（Windows UserChoice 的 Hash）永远不直接写：
	//    直接写会被 Explorer 丢弃/重置，这正是 12% 抢关联失败的主要来源。
	if target.Protected {
		res.Action = ActionProtected
		res.Reasons = append(res.Reasons,
			fmt.Sprintf("目标层 %s 受系统保护，应走系统默认应用 UI/官方 API，不能直接写注册表", target.ID))
		return res
	}

	// 3) 按正确优先级顺序解析当前真正生效的关联。
	winner := Resolve(states, OrderPrecedence)
	res.Winner = winner
	if winner != nil {
		if winner.Binding.Owner == cand.Owner && sameHandler(winner.Binding, cand) {
			res.Action = ActionIdempotent
			res.Reasons = append(res.Reasons, "现有有效关联已是本应用，无需重复注册")
			return res
		}
		res.Action = ActionSkip
		res.Reasons = append(res.Reasons, fmt.Sprintf(
			"已有有效关联：层=%s(%s) Rank=%d Owner=%s ProgID=%s，注册让位、不覆盖",
			winner.Layer.Name, winner.Layer.ID, winner.Layer.Rank,
			winner.Binding.Owner, winner.Binding.ProgID))
		switch {
		case winner.Layer.Rank > target.Rank:
			res.Reasons = append(res.Reasons, "既有层优先级高于候选写入层：旧值会在解析时压过新写，盲写即“抢关联失败”")
		case winner.Layer.Rank < target.Rank:
			res.Reasons = append(res.Reasons, "候选层优先级更高：写入会遮蔽既有默认（抢走阅读器/系统关联），保守策略同样不写")
		default:
			res.Reasons = append(res.Reasons, "同一层已有其他 Owner 的关联，不就地覆盖")
		}
		return res
	}

	// 4) 判定集合中没有有效关联：空位注册。
	res.Action = ActionRegister
	for _, st := range states {
		if !st.Present || len(st.Issues) == 0 {
			continue
		}
		res.Action = ActionRepair
		// 只清理本应用自己在其他层留下的空指向；别人的残留不越权删除。
		if st.Binding.Owner == cand.Owner && st.Layer.ID != targetID {
			res.Plans = append(res.Plans, Plan{Op: "remove", Layer: st.Layer.ID})
		}
	}
	res.Plans = append(res.Plans, Plan{Op: "put", Layer: targetID, Binding: cand})
	return res
}

// Register 是新版安装期注册入口：先 Snapshot 通读判定集合（含系统级层），
// 再 Evaluate 做优先级判定，最后执行计划。写操作只可能发生在空位/修复场景。
func Register(req Request) (*Result, error) {
	if req.Store == nil {
		return nil, ErrNoStore
	}
	layers := req.Layers
	if len(layers) == 0 {
		layers = WindowsLayers()
	}
	ext := NormalizeExt(firstNonEmpty(req.Ext, req.Candidate.Ext, PDFExt))
	req.Candidate.Ext = ext
	if req.Owner != "" {
		req.Candidate.Owner = req.Owner
	}
	if req.Candidate.Layer == "" {
		req.Candidate.Layer = DefaultTarget(layers)
	}

	states, err := Snapshot(layers, ext, req.Store, req.Probe)
	if err != nil {
		return nil, err
	}
	res := Evaluate(req, states)
	switch res.Action {
	case ActionReject:
		return res, fmt.Errorf("%w: %s", ErrInvalidCandidate, strings.Join(res.Reasons, "; "))
	case ActionProtected:
		return res, fmt.Errorf("%w: %s", ErrProtectedLayer, strings.Join(res.Reasons, "; "))
	}
	for _, p := range res.Plans {
		switch p.Op {
		case "put":
			if err := req.Store.Put(p.Binding); err != nil {
				return res, err
			}
		case "remove":
			if err := req.Store.Remove(p.Layer, ext); err != nil {
				return res, err
			}
		}
	}
	return res, nil
}

// Uninstall 是新版卸载清理：只删除 Owner 匹配的层记录，用户已改投其他阅读器
// 的关联（Owner 不同）一律保留，避免卸载把用户的新默认一起删掉。
func Uninstall(layers []Layer, ext, owner string, s Store) ([]Plan, error) {
	if s == nil {
		return nil, ErrNoStore
	}
	if len(layers) == 0 {
		layers = WindowsLayers()
	}
	ext = NormalizeExt(firstNonEmpty(ext, PDFExt))
	states, err := Snapshot(layers, ext, s, nil)
	if err != nil {
		return nil, err
	}
	var plans []Plan
	for _, st := range states {
		if st.Present && st.Binding.Owner == owner {
			plans = append(plans, Plan{Op: "remove", Layer: st.Layer.ID})
		}
	}
	for _, p := range plans {
		if err := s.Remove(p.Layer, ext); err != nil {
			return plans, err
		}
	}
	return plans, nil
}

// LegacyRegister 是旧版安装逻辑的对照实现：不读判定集合、不查优先级、
// 不核对窗口/进程，直接把候选写到 b.Layer 指定的层。
//
// 旧版安装器常以管理员身份把目标固定为系统层 machine-classes，一次安装就
// 覆盖系统级 PDF 关联；若写到用户层，又会被更高优先级的 UserChoice/旧值在
// 解析时压过——这就是“抢关联失败”的机制。保留它用于新旧两版对照测试。
func LegacyRegister(s Store, ext string, b Binding) error {
	if s == nil {
		return ErrNoStore
	}
	b.Ext = NormalizeExt(firstNonEmpty(ext, b.Ext, PDFExt))
	return s.Put(b)
}

// FirstHitSlot 复现朴素注册器的“选槽”逻辑：按 order 遍历判定集合，
// 返回第一个已有该扩展名记录的层，并生成就地覆盖该层的 put 计划。
//
// 这是“判定顺序”的可执行证明：同一集合、同一状态下，
//   - OrderPrecedence（正序）第一个命中最高优先级层 user-choice（受保护，
//     真实系统会因 Hash 无效拒绝写入，对应 12% 抢关联失败）；
//   - OrderReversed（反序）第一个命中最低优先级层 machine-classes，
//     即系统级关联——应用计划即覆盖系统级关联。
func FirstHitSlot(states []State, cand Binding, order Order) (Plan, *State) {
	ordered := orderedStates(states, order)
	hit := 0
	for i := range ordered {
		if ordered[i].Present {
			hit = i
			break
		}
	}
	st := ordered[hit]
	b := cand
	b.Layer = st.Layer.ID
	b.Ext = NormalizeExt(firstNonEmpty(cand.Ext, PDFExt))
	return Plan{Op: "put", Layer: st.Layer.ID, Binding: b}, &st
}

// ExpectedCounts 把观测比率换算成 N 个样本中的期望例数（比率为精确小数）。
func ExpectedCounts(n int) (hijackFail, dangling int) {
	return int(math.Round(ObservedHijackFailRate * float64(n))),
		int(math.Round(ObservedDanglingRate * float64(n)))
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

// MemoryStore 是内存版 Store，并记录全部调用以便测试“先读后写/逐层读取”的顺序。
type MemoryStore struct {
	rows  map[LayerID]map[string]Binding
	Calls []string
}

// NewMemoryStore 建空内存存储。
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{rows: map[LayerID]map[string]Binding{}}
}

// Seed 直接写入一条记录且不记录调用（构造夹具用）。
func (m *MemoryStore) Seed(b Binding) {
	if m.rows[b.Layer] == nil {
		m.rows[b.Layer] = map[string]Binding{}
	}
	m.rows[b.Layer][NormalizeExt(b.Ext)] = b
}

// Get 读取一条记录（不记录调用）。
func (m *MemoryStore) Get(layer LayerID, ext string) (Binding, bool) {
	byExt, ok := m.rows[layer]
	if !ok {
		return Binding{}, false
	}
	b, ok := byExt[NormalizeExt(ext)]
	return b, ok
}

// Read 实现 Store，并追加调用记录。
func (m *MemoryStore) Read(layer LayerID, ext string) (Binding, bool, error) {
	m.Calls = append(m.Calls, "read:"+string(layer))
	b, ok := m.Get(layer, ext)
	return b, ok, nil
}

// Put 实现 Store，并追加调用记录。
func (m *MemoryStore) Put(b Binding) error {
	m.Calls = append(m.Calls, "put:"+string(b.Layer))
	m.Seed(b)
	return nil
}

// Remove 实现 Store，并追加调用记录。
func (m *MemoryStore) Remove(layer LayerID, ext string) error {
	m.Calls = append(m.Calls, "remove:"+string(layer))
	if byExt, ok := m.rows[layer]; ok {
		delete(byExt, NormalizeExt(ext))
	}
	return nil
}

// StaticProbe 用两张静态表模拟进程文件存在性与窗口 Kind 就绪状态。
// nil map 读取安全（返回 false）。
type StaticProbe struct {
	Files   map[string]bool
	Windows map[string]bool
}

// FileExists 实现 Probe。
func (p StaticProbe) FileExists(path string) bool { return p.Files[path] }

// WindowKindReady 实现 Probe。
func (p StaticProbe) WindowKindReady(kind string) bool { return p.Windows[kind] }
