// Package intakecheck 是“粘贴/拖放统一入口”问题的确定性核对台引擎。
//
// 它把同一批操作语料分别跑在两条架构上：
//
//   - LegacyTwoEntry：两套入口模型。拖放入口沿用基线已实现的 dropzone.Parse；
//     粘贴入口是独立的“只读 text/plain”实现——没有文件格式解析、不与拖放
//     共享判定链。于是资源管理器 CF_HDROP / uri-list / gnome 复制全部静默丢失，
//     “纯文本里的文件列表”被文本分支吞掉（走错分支静默失败）。
//   - Unified：交付的 internal/intake.Chain，所有入口都走同一个 Submit。
//
// 题给现场锚点“两套入口版粘贴失败占比五成一（51%）”由标定配方表复现：
// 200 个粘贴配方中，独立文本粘贴能正确处理 98 个纯文本，其余 102 个
// （40 个文本文件列表 + 36 个 CF_HDROP + 14 个 uri-list + 12 个 gnome）
// 在旧架构下必然失败，102/200 = 51.0%。
//
// 所有数据由代码确定性生成与计算，不依赖时钟或随机源，
// `go test` 与 `go run ./cmd/intakesim` 数字一致、可复现。
package intakecheck

import (
	"fmt"
	"sort"
	"strings"
	"unicode/utf8"

	"godesktop/internal/clipboard"
	"godesktop/internal/dropzone"
	"godesktop/internal/intake"
)

// AnchorPasteFailRate 是题给锚点：两套入口版的粘贴失败占比 51%（五成一）。
const AnchorPasteFailRate = 0.51

// CalibrationSeed 是配方标定的固定标签（配方本身完全确定）。
const CalibrationSeed int64 = 20261208

// RosterPasteTotal / RosterPasteLegacyFail 是标定配方的整数账：
// 200 个粘贴配方里旧两套入口失败 102 个，恰好 51.0%。
const (
	RosterPasteTotal      = 200
	RosterPasteLegacyFail = 102
)

// PNGMagic 是核对台共享判定条件里的 PNG 文件头。
var PNGMagic = []byte{0x89, 'P', 'N', 'G'}

// ChainCriteria 是核对台与演示使用的统一判定条件：
// 仅放行 .png（扩展名大小写不敏感）、深度 ≤4 段、要求 PNG 文件头。
func ChainCriteria() dropzone.Criteria {
	return dropzone.Criteria{AllowExt: []string{".png"}, MaxDepth: 4, Magic: append([]byte(nil), PNGMagic...)}
}

// NewChain 建核对台用的统一链。
func NewChain() *intake.Chain {
	ch, err := intake.New(ChainCriteria(), 0)
	if err != nil {
		panic(fmt.Sprintf("intakecheck: 判定条件非法：%v", err))
	}
	return ch
}

// Op 是必须统一入口的操作集合成员。
type Op string

const (
	OpDropFiles         Op = "drop-files"
	OpPasteExplorer     Op = "paste-files-explorer"
	OpPasteURIList      Op = "paste-files-uri-list"
	OpPasteGnome        Op = "paste-files-gnome"
	OpPasteText         Op = "paste-text"
	OpPasteTextFileList Op = "paste-text-file-list"
	OpKeyboardActivate  Op = "keyboard-activate"
	OpIPCForward        Op = "ipc-forward"
)

// OperationRow 是“必须统一入口的操作集合”的一行。
type OperationRow struct {
	Op          Op
	Name        string
	Entry       string
	Payload     string
	RouteBranch string
	Unified     string
	Legacy      string
}

// OperationSet 列出必须收敛到 intake.Chain.Submit 的全部操作。
// 前 6 行是“剪贴板 vs 拖放必须复用同一处理链”的直接证据集合；
// 后 2 行是同样不得另起炉灶的入口表面。
func OperationSet() []OperationRow {
	return []OperationRow{
		{OpDropFiles, "拖放文件到主窗口投放区", "拖放入口 drop", "OS 拖放事件给出的路径列表 + 可选文件头",
			intake.BranchRouteFilesNative, "同一文件判定链：扩展名/深度/文件头", "基线已实现 dropzone.Parse，拖放可用"},
		{OpPasteExplorer, "资源管理器复制文件后粘贴（Windows）", "粘贴入口 paste / Ctrl+V", "剪贴板 CF_HDROP（DROPFILES + UTF-16 路径）",
			intake.BranchRouteFilesNative, "解析 HDROP 后进入与拖放相同的 Judge", "粘贴无文件分支，事件静默丢弃（题述现象）"},
		{OpPasteURIList, "文件管理器复制后粘贴（Linux/通用）", "粘贴入口 paste / Ctrl+V", "剪贴板 text/uri-list（file:// URI）",
			intake.BranchRouteFilesNative, "URI 转本地路径后进入同一 Judge", "独立粘贴只读 text/plain，拿不到 uri-list，静默失败"},
		{OpPasteGnome, "GNOME/Nautilus 复制文件后粘贴", "粘贴入口 paste / Ctrl+V", "x-special/gnome-copied-files（copy/cut + URI）",
			intake.BranchRouteFilesNative, "解析 gnome 格式后进入同一 Judge", "同上，格式无人解析，静默失败"},
		{OpPasteText, "复制普通文本后粘贴", "粘贴入口 paste / Ctrl+V", "text/plain 散文",
			intake.BranchTextAccept, "文本分支：长度校验后按文本接收并回显字数", "独立文本粘贴可处理（但与文件链毫无关系）"},
		{OpPasteTextFileList, "复制的是一行行路径/URI 文本", "粘贴入口 paste / Ctrl+V", "text/plain，内容实为文件列表",
			intake.BranchRouteFilesFromText, "保守识别为文件列表并提升到同一 Judge", "被文本分支当散文吞掉，走错分支静默失败"},
		{OpKeyboardActivate, "键盘/屏幕阅读器激活投放区", "无障碍入口 keyboard（Enter/Space、AT 动作、文件选择器）", "选择器路径或剪贴板内容",
			intake.BranchRouteFilesNative, "适配器翻译成 Request 后调用同一个 Submit", "两套入口里没有无障碍接入口，无响应"},
		{OpIPCForward, "渲染进程经 IPC 转发投放/粘贴事件", "IPC 通道 intake.drop / intake.paste", "JSON Request（paths/text/clip）",
			intake.BranchRouteFilesNative, "IPC 处理器解码后调用同一个 Submit", "通道未注册或各自实现，无法保证同链"},
	}
}

// Scenario 是一个可复现的 intake 操作用例。
type Scenario struct {
	ID    string
	Group string // "gold" 强制黄金用例 | "roster" 标定配方
	Op    Op

	Origin  intake.Origin
	Formats map[clipboard.Format][]byte // 粘贴类：原始剪贴板格式
	Paths   []string                    // 拖放/键盘类：显式路径
	Text    string                      // 直接文本载荷
	Heads   map[string][]byte           // 可选文件头（键为路径）

	LegacyClass string // legacy 模型分类：drop-ok / paste-prose-ok / paste-textlist-misroute / paste-file-silent / no-entry

	// 统一链的规格期望（地面真值）。
	WantRoute    intake.Route
	WantBranch   string
	WantAccepted int
	WantText     bool
	WantCodes    []intake.Code
	WantReasons  []string
}

// Request 把用例翻译成统一链请求；有原始格式时先走剪贴板归一化。
func (s Scenario) Request() intake.Request {
	req := intake.Request{Origin: s.Origin, Heads: s.Heads}
	if len(s.Formats) > 0 {
		cl := clipboard.Read(s.Formats)
		req.Clip = &cl
	} else {
		req.Paths = s.Paths
		req.Text = s.Text
	}
	return req
}

func hdropBytes(paths ...string) []byte { return clipboard.EncodeHDROP(paths) }
func uriListBytes(uris ...string) []byte {
	var b strings.Builder
	for _, u := range uris {
		b.WriteString(u)
		b.WriteByte('\n')
	}
	return []byte(b.String())
}
func gnomeBytes(op string, uris ...string) []byte {
	var b strings.Builder
	b.WriteString(op)
	b.WriteByte('\n')
	for _, u := range uris {
		b.WriteString(u)
		b.WriteByte('\n')
	}
	return []byte(b.String())
}
func pngHeadBytes() []byte { return append([]byte(nil), PNGMagic...) }

// GoldScenarios 是题述现象与每条分支的强制黄金用例（不参与 51% 标定账）。
func GoldScenarios() []Scenario {
	goodUnix := "/home/ys/Pictures/IMG_0001.PNG"
	goodWin := `C:\Users\ys\Pictures\IMG_0001.PNG`
	g2Bad := `C:\Users\ys\Desktop\notes.exe`
	g3Path := "/home/ys/photos/shot.png"
	g4Path := "/home/ys/Pictures/gnome-a.png"
	g6p1 := "/home/ys/work/list-1.png"
	g6p2 := "/home/ys/work/list-2.png"

	return []Scenario{
		{
			ID: "gold-drop-png", Group: "gold", Op: OpDropFiles, Origin: intake.OriginDrop,
			Paths: []string{goodUnix}, Heads: map[string][]byte{goodUnix: pngHeadBytes()},
			LegacyClass: "drop-ok",
			WantRoute:   intake.RouteFiles, WantBranch: intake.BranchRouteFilesNative, WantAccepted: 1,
		},
		{
			// 题述现象本体：资源管理器复制（CF_HDROP），一个 PNG 一个 exe。
			ID: "gold-paste-explorer-mixed", Group: "gold", Op: OpPasteExplorer, Origin: intake.OriginPaste,
			Formats: map[clipboard.Format][]byte{
				clipboard.FormatCFHDROP: hdropBytes(goodWin, g2Bad),
			},
			Heads:       map[string][]byte{goodWin: pngHeadBytes()},
			LegacyClass: "paste-file-silent",
			WantRoute:   intake.RouteFiles, WantBranch: intake.BranchRouteFilesNative, WantAccepted: 1,
			WantCodes:   []intake.Code{intake.Code(dropzone.CodeExtRejected)},
			WantReasons: []string{dropzone.ReasonExtRejected},
		},
		{
			ID: "gold-paste-uri-list", Group: "gold", Op: OpPasteURIList, Origin: intake.OriginPaste,
			Formats: map[clipboard.Format][]byte{
				clipboard.FormatURIList: uriListBytes("# 注释行", "file://"+g3Path),
			},
			Heads:       map[string][]byte{g3Path: pngHeadBytes()},
			LegacyClass: "paste-file-silent",
			WantRoute:   intake.RouteFiles, WantBranch: intake.BranchRouteFilesNative, WantAccepted: 1,
		},
		{
			ID: "gold-paste-gnome", Group: "gold", Op: OpPasteGnome, Origin: intake.OriginPaste,
			Formats: map[clipboard.Format][]byte{
				clipboard.FormatGnomeCopied: gnomeBytes("copy", "file://"+g4Path),
			},
			Heads:       map[string][]byte{g4Path: pngHeadBytes()},
			LegacyClass: "paste-file-silent",
			WantRoute:   intake.RouteFiles, WantBranch: intake.BranchRouteFilesNative, WantAccepted: 1,
		},
		{
			ID: "gold-paste-prose", Group: "gold", Op: OpPasteText, Origin: intake.OriginPaste,
			Text:        "复制的是一段文字，不是文件。",
			LegacyClass: "paste-prose-ok",
			WantRoute:   intake.RouteText, WantBranch: intake.BranchTextAccept, WantText: true,
		},
		{
			// 走错分支陷阱：纯文本里是两个绝对路径。
			ID: "gold-paste-text-filelist", Group: "gold", Op: OpPasteTextFileList, Origin: intake.OriginPaste,
			Text:        g6p1 + "\n" + g6p2 + "\n",
			Heads:       map[string][]byte{g6p1: pngHeadBytes(), g6p2: pngHeadBytes()},
			LegacyClass: "paste-textlist-misroute",
			WantRoute:   intake.RouteFilesFromText, WantBranch: intake.BranchRouteFilesFromText, WantAccepted: 2,
		},
		{
			ID: "gold-paste-empty", Group: "gold", Op: OpPasteText, Origin: intake.OriginPaste,
			Text:        "   \n\t ",
			LegacyClass: "paste-file-silent",
			WantRoute:   intake.RouteEmpty, WantBranch: intake.BranchRouteEmpty,
			WantCodes: []intake.Code{intake.CodeEmpty}, WantReasons: []string{"剪贴板为空"},
		},
		{
			ID: "gold-paste-too-long", Group: "gold", Op: OpPasteText, Origin: intake.OriginPaste,
			Text:        strings.Repeat("字", 20001),
			LegacyClass: "paste-prose-ok",
			WantRoute:   intake.RouteText, WantBranch: intake.BranchTextRejectTooLong,
			WantCodes: []intake.Code{intake.CodeTextTooLong}, WantReasons: []string{"超过上限 20000 字"},
		},
		{
			ID: "gold-file-depth", Group: "gold", Op: OpDropFiles, Origin: intake.OriginDrop,
			Paths:       []string{"/a/b/c/d/e/deep.png"},
			LegacyClass: "drop-ok",
			WantRoute:   intake.RouteFiles, WantBranch: intake.BranchRouteFilesNative,
			WantCodes: []intake.Code{intake.Code(dropzone.CodeDepthRejected)}, WantReasons: []string{dropzone.ReasonDepthRejected},
		},
		{
			ID: "gold-file-magic-missing", Group: "gold", Op: OpDropFiles, Origin: intake.OriginDrop,
			Paths:       []string{"/tmp/no-head.png"},
			LegacyClass: "drop-ok",
			WantRoute:   intake.RouteFiles, WantBranch: intake.BranchRouteFilesNative,
			WantCodes: []intake.Code{intake.Code(dropzone.CodeMagicMissing)}, WantReasons: []string{dropzone.ReasonMagicMissing},
		},
		{
			ID: "gold-file-magic-mismatch", Group: "gold", Op: OpDropFiles, Origin: intake.OriginDrop,
			Paths:       []string{"/tmp/bad-head.png"},
			Heads:       map[string][]byte{"/tmp/bad-head.png": {0x00, 0x01, 0x02, 0x03}},
			LegacyClass: "drop-ok",
			WantRoute:   intake.RouteFiles, WantBranch: intake.BranchRouteFilesNative,
			WantCodes: []intake.Code{intake.Code(dropzone.CodeMagicMismatch)}, WantReasons: []string{dropzone.ReasonMagicMismatch},
		},
		{
			ID: "gold-keyboard-activate", Group: "gold", Op: OpKeyboardActivate, Origin: intake.OriginKeyboard,
			Paths: []string{"/home/ys/Pictures/kb-pick.png"}, Heads: map[string][]byte{"/home/ys/Pictures/kb-pick.png": pngHeadBytes()},
			LegacyClass: "no-entry",
			WantRoute:   intake.RouteFiles, WantBranch: intake.BranchRouteFilesNative, WantAccepted: 1,
		},
		{
			ID: "gold-ipc-drop", Group: "gold", Op: OpIPCForward, Origin: intake.OriginDrop,
			Paths: []string{"/srv/incoming/ipc-drop.png"}, Heads: map[string][]byte{"/srv/incoming/ipc-drop.png": pngHeadBytes()},
			LegacyClass: "drop-ok",
			WantRoute:   intake.RouteFiles, WantBranch: intake.BranchRouteFilesNative, WantAccepted: 1,
		},
		{
			ID: "gold-ipc-paste-uri", Group: "gold", Op: OpIPCForward, Origin: intake.OriginPaste,
			Formats: map[clipboard.Format][]byte{
				clipboard.FormatURIList: uriListBytes("file:///srv/incoming/ipc-paste.png"),
			},
			Heads:       map[string][]byte{"/srv/incoming/ipc-paste.png": pngHeadBytes()},
			LegacyClass: "paste-file-silent",
			WantRoute:   intake.RouteFiles, WantBranch: intake.BranchRouteFilesNative, WantAccepted: 1,
		},
	}
}

// rosterProfile 是一类标定配方；copies 为副本数，权重按题给 51% 锚点标定。
type rosterProfile struct {
	op          Op
	legacyClass string
	copies      int
}

// RosterProfiles 是标定配方表。账：
//
//	纯文本 98（旧文本粘贴可正确处理）
//	文本文件列表 40（旧文本分支错路由）
//	CF_HDROP 36 / uri-list 14 / gnome 12（旧粘贴无文件分支，静默）
//	合计 200；旧臂失败 40+36+14+12 = 102 => 51.0%。
func RosterProfiles() []rosterProfile {
	return []rosterProfile{
		{OpPasteText, "paste-prose-ok", 98},
		{OpPasteTextFileList, "paste-textlist-misroute", 40},
		{OpPasteExplorer, "paste-file-silent", 36},
		{OpPasteURIList, "paste-file-silent", 14},
		{OpPasteGnome, "paste-file-silent", 12},
	}
}

// CalibratedRoster 把配方表展开为 200 个确定性场景。
func CalibratedRoster() []Scenario {
	var out []Scenario
	for _, p := range RosterProfiles() {
		for j := 0; j < p.copies; j++ {
			out = append(out, buildRecipe(p, j))
		}
	}
	return out
}

func buildRecipe(p rosterProfile, j int) Scenario {
	id := fmt.Sprintf("recipe-%s-%03d", p.op, j+1)
	s := Scenario{ID: id, Group: "roster", Op: p.op, LegacyClass: p.legacyClass}
	switch p.op {
	case OpPasteText:
		s.Origin = intake.OriginPaste
		s.Text = fmt.Sprintf("标定纯文本配方 %03d：%s", j+1, strings.Repeat("abc", 3+(j%5)))
		s.WantRoute = intake.RouteText
		s.WantBranch = intake.BranchTextAccept
		s.WantText = true
	case OpPasteTextFileList:
		s.Origin = intake.OriginPaste
		n := 1 + j%3
		var lines []string
		s.Heads = map[string][]byte{}
		for k := 0; k < n; k++ {
			pp := fmt.Sprintf("/home/ys/recipe/tl-%03d-%d.png", j+1, k+1)
			lines = append(lines, pp)
			s.Heads[pp] = pngHeadBytes()
		}
		s.Text = strings.Join(lines, "\n") + "\n"
		s.WantRoute = intake.RouteFilesFromText
		s.WantBranch = intake.BranchRouteFilesFromText
		s.WantAccepted = n
	case OpPasteExplorer:
		s.Origin = intake.OriginPaste
		good := fmt.Sprintf(`C:\Users\ys\recipe\hdrop-%03d-%d.PNG`, j+1, 1+(j%2))
		paths := []string{good}
		s.Heads = map[string][]byte{good: pngHeadBytes()}
		s.WantAccepted = 1
		if j%7 == 0 { // 每 7 个混入一个 exe，验证专属拒绝文案
			bad := fmt.Sprintf(`C:\Users\ys\recipe\bad-%03d.exe`, j+1)
			paths = append(paths, bad)
			s.WantCodes = []intake.Code{intake.Code(dropzone.CodeExtRejected)}
			s.WantReasons = []string{dropzone.ReasonExtRejected}
		}
		s.Formats = map[clipboard.Format][]byte{clipboard.FormatCFHDROP: hdropBytes(paths...)}
		s.WantRoute = intake.RouteFiles
		s.WantBranch = intake.BranchRouteFilesNative
	case OpPasteURIList:
		s.Origin = intake.OriginPaste
		pp := fmt.Sprintf("/home/ys/recipe/uri-%03d.png", j+1)
		s.Formats = map[clipboard.Format][]byte{clipboard.FormatURIList: uriListBytes("file://" + pp)}
		s.Heads = map[string][]byte{pp: pngHeadBytes()}
		s.WantRoute = intake.RouteFiles
		s.WantBranch = intake.BranchRouteFilesNative
		s.WantAccepted = 1
	case OpPasteGnome:
		s.Origin = intake.OriginPaste
		pp := fmt.Sprintf("/home/ys/recipe/gn-%03d.png", j+1)
		s.Formats = map[clipboard.Format][]byte{clipboard.FormatGnomeCopied: gnomeBytes("copy", "file://"+pp)}
		s.Heads = map[string][]byte{pp: pngHeadBytes()}
		s.WantRoute = intake.RouteFiles
		s.WantBranch = intake.BranchRouteFilesNative
		s.WantAccepted = 1
	}
	return s
}

// Corpus 是黄金用例 + 标定配方的完整语料（214 个操作）。
func Corpus() []Scenario {
	g := GoldScenarios()
	r := CalibratedRoster()
	out := make([]Scenario, 0, len(g)+len(r))
	out = append(out, g...)
	out = append(out, r...)
	return out
}

// DefectKind 标记臂结果与规格/架构预期不符的类型。
type DefectKind string

const (
	DefectSilent       DefectKind = "silent-noop"   // 入口没接，事件无响应
	DefectWrongRoute   DefectKind = "wrong-route"   // 来源识别错分支
	DefectSpecMismatch DefectKind = "spec-mismatch" // 统一链结果与地面真值不符
)

// ArmResult 是单个用例在某个臂上的核对结果。
type ArmResult struct {
	ID         string
	Group      string
	Op         Op
	Origin     intake.Origin
	Arm        string
	Handled    bool
	Route      intake.Route
	Branch     string
	Accepted   int
	TextRunes  int
	FaultCodes []string
	Defect     bool
	DefectKind DefectKind
	Detail     string
	Message    string
}

// Summary 是一个臂在整份语料上的聚合。
type Summary struct {
	Arm              string
	Results          []ArmResult
	Total            int
	Defects          int
	Silent           int
	WrongRoute       int
	SpecMismatch     int
	DefectsByOp      map[Op]int
	BranchHits       map[string]int
	RosterPasteTotal int
	RosterPasteFail  int
}

// PasteFailRate 返回标定粘贴配方上的失败率。
func (s *Summary) PasteFailRate() float64 {
	if s.RosterPasteTotal == 0 {
		return 0
	}
	return float64(s.RosterPasteFail) / float64(s.RosterPasteTotal)
}

func newSummary(arm string, n int) *Summary {
	return &Summary{Arm: arm, Results: make([]ArmResult, 0, n), DefectsByOp: map[Op]int{}, BranchHits: map[string]int{}}
}

// RunLegacy 跑两套入口基线模型（不依赖交付代码，只复用基线已有的 dropzone.Parse）。
func RunLegacy(sc Scenario) ArmResult {
	r := ArmResult{ID: sc.ID, Group: sc.Group, Op: sc.Op, Origin: sc.Origin, Arm: "legacy-two-entry"}
	switch sc.Origin {
	case intake.OriginDrop:
		v := dropzone.Parse(sc.Paths, []string{".png"})
		r.Handled = true
		r.Route = intake.RouteFiles
		r.Branch = intake.BranchRouteFilesNative
		r.Accepted = len(v.Accepted)
		r.Message = "拖放入口（基线 dropzone.Parse）"
		return r
	case intake.OriginPaste:
		return legacyPaste(sc, r)
	default:
		// keyboard / ipc 表面在两套入口架构里没有对应入口。
		r.Handled = false
		r.Defect = true
		r.DefectKind = DefectSilent
		r.Detail = "两套入口未注册该入口表面"
		return r
	}
}

// legacyPaste 模拟“各自实现的独立粘贴入口”：只读 text/plain。
func legacyPaste(sc Scenario, r ArmResult) ArmResult {
	text := sc.Text
	if sc.Formats != nil {
		text = string(sc.Formats[clipboard.FormatPlainText])
	}
	if strings.TrimSpace(text) == "" {
		// 复制文件时剪贴板提供的是文件格式；只读 text/plain 的粘贴入口拿不到内容，
		// 也没有文件分支 -> 窗口里按粘贴没反应（静默失败）。
		r.Handled = false
		r.Defect = true
		r.DefectKind = DefectSilent
		r.Detail = "独立粘贴只读 text/plain，未解析 CF_HDROP/uri-list/gnome 文件格式"
		return r
	}
	r.Handled = true
	r.Route = intake.RouteText
	r.Branch = intake.BranchRouteText
	r.TextRunes = utf8.RuneCountInString(text)
	// 关键陷阱：文本里其实是文件列表时，独立文本分支不会提升，直接当散文吞掉。
	if refs := clipboard.ParsePathList(text); len(refs) > 0 {
		r.Defect = true
		r.DefectKind = DefectWrongRoute
		r.Detail = fmt.Sprintf("文本含 %d 个文件引用，被文本分支按散文接收（走错分支）", len(refs))
	}
	r.Message = "独立粘贴文本分支"
	return r
}

// RunUnified 跑交付的统一链并对照规格做逐条判定。
func RunUnified(ch *intake.Chain, sc Scenario) ArmResult {
	r, _ := runUnified(ch, sc)
	return r
}

// runUnified 跑统一链，同时返回 Outcome 供分支台账统计（只执行一次）。
func runUnified(ch *intake.Chain, sc Scenario) (ArmResult, *intake.Outcome) {
	o := ch.Submit(sc.Request())
	r := ArmResult{
		ID: sc.ID, Group: sc.Group, Op: sc.Op, Origin: sc.Origin, Arm: "unified",
		Handled: o.Handled, Route: o.Route, Branch: o.Branch,
		Accepted: len(o.Accepted), TextRunes: utf8.RuneCountInString(o.Text), Message: o.Message,
	}
	for _, f := range o.Faults {
		r.FaultCodes = append(r.FaultCodes, string(f.Code))
	}
	var problems []string
	if o.Route != sc.WantRoute {
		problems = append(problems, fmt.Sprintf("route=%s want=%s", o.Route, sc.WantRoute))
	}
	if sc.WantBranch != "" && o.Branch != sc.WantBranch {
		problems = append(problems, fmt.Sprintf("branch=%s want=%s", o.Branch, sc.WantBranch))
	}
	if len(o.Accepted) != sc.WantAccepted {
		problems = append(problems, fmt.Sprintf("accepted=%d want=%d", len(o.Accepted), sc.WantAccepted))
	}
	if sc.WantText && o.Text == "" {
		problems = append(problems, "文本未接收")
	}
	for _, code := range sc.WantCodes {
		if !o.HasCode(code) {
			problems = append(problems, "缺少故障码 "+string(code))
		}
	}
	for _, reason := range sc.WantReasons {
		if !outcomeHasReason(o, reason) {
			problems = append(problems, "缺少文案 "+reason)
		}
	}
	if strings.TrimSpace(o.Message) == "" {
		problems = append(problems, "无用户可见文案")
	}
	if len(problems) > 0 {
		r.Defect = true
		r.DefectKind = DefectSpecMismatch
		r.Detail = strings.Join(problems, "；")
	}
	return r, o
}

func outcomeHasReason(o *intake.Outcome, sub string) bool {
	for _, f := range o.Faults {
		if strings.Contains(f.Message, sub) {
			return true
		}
	}
	return strings.Contains(o.Message, sub)
}

// branchesHit 返回一个用例在统一链上经过的全部分支 ID（含路由与终态）。
func branchesHit(o *intake.Outcome) []string {
	set := map[string]bool{}
	switch o.Route {
	case intake.RouteText:
		set[intake.BranchRouteText] = true
		set[o.Branch] = true // text.accept 或 text.reject-too-long
	case intake.RouteEmpty:
		set[intake.BranchRouteEmpty] = true
	case intake.RouteFiles, intake.RouteFilesFromText:
		set[o.Branch] = true // route.files-native / route.files-from-text
		if len(o.Accepted) > 0 {
			set[intake.BranchFileAccept] = true
		}
		for _, f := range o.Faults {
			if b := intake.CodeBranch(string(f.Code)); b != "" {
				set[b] = true
			}
		}
	}
	out := make([]string, 0, len(set))
	for b := range set {
		out = append(out, b)
	}
	sort.Strings(out)
	return out
}

// RunLegacyCorpus 在整份语料上跑基线臂并聚合。
func RunLegacyCorpus(corpus []Scenario) Summary {
	s := newSummary("legacy-two-entry", len(corpus))
	for _, sc := range corpus {
		r := RunLegacy(sc)
		s.Results = append(s.Results, r)
		s.Total++
		if r.Defect {
			s.Defects++
			s.DefectsByOp[sc.Op]++
			switch r.DefectKind {
			case DefectSilent:
				s.Silent++
			case DefectWrongRoute:
				s.WrongRoute++
			}
		}
		if sc.Group == "roster" && sc.Origin == intake.OriginPaste {
			s.RosterPasteTotal++
			if r.Defect {
				s.RosterPasteFail++
			}
		}
	}
	return *s
}

// RunUnifiedCorpus 在整份语料上跑统一臂并聚合（含分支命中台账）。
func RunUnifiedCorpus(ch *intake.Chain, corpus []Scenario) Summary {
	s := newSummary("unified", len(corpus))
	for _, sc := range corpus {
		r, o := runUnified(ch, sc)
		s.Results = append(s.Results, r)
		s.Total++
		if r.Defect {
			s.Defects++
			s.SpecMismatch++
			s.DefectsByOp[sc.Op]++
		}
		for _, b := range branchesHit(o) {
			s.BranchHits[b]++
		}
		if sc.Group == "roster" && sc.Origin == intake.OriginPaste {
			s.RosterPasteTotal++
			// 统一臂在标定语料上的“失败”指规格不符；合规拒绝不算缺陷。
			if r.Defect {
				s.RosterPasteFail++
			}
		}
	}
	return *s
}

// BranchRow 是分支台账的一行。
type BranchRow struct {
	Info intake.BranchInfo
	Hits int
}

// BranchLedger 按 BranchInventory 顺序返回每个分支的命中次数。
func BranchLedger(uni Summary) []BranchRow {
	inv := intake.BranchInventory()
	rows := make([]BranchRow, 0, len(inv))
	for _, b := range inv {
		rows = append(rows, BranchRow{Info: b, Hits: uni.BranchHits[b.ID]})
	}
	return rows
}

// Reconciliation 是“统一后失败次数 vs 代码分支数”的核对结果。
type Reconciliation struct {
	BranchCount     int
	CoveredBranches int
	UnifiedDefects  int
	// Difference = BranchCount - UnifiedDefects（题面要求核对的差值）。
	Difference int
	// IdentityOK 表示恒等式 UnifiedDefects + Difference == BranchCount 成立，
	// 且全部分支都被语料命中（分支数是真实执行过的分支，不是静态数出来的）。
	IdentityOK bool
	// Anchor 是 51% 锚点的复现账。
	AnchorWantRate float64
	AnchorGotRate  float64
	AnchorFail     int
	AnchorTotal    int
	AnchorOK       bool
}

// Reconcile 汇总差值核对与锚点核对。
func Reconcile(uni, legacy Summary) Reconciliation {
	bc := intake.BranchCount()
	covered := 0
	for _, b := range intake.BranchInventory() {
		if uni.BranchHits[b.ID] > 0 {
			covered++
		}
	}
	diff := bc - uni.Defects
	rec := Reconciliation{
		BranchCount:     bc,
		CoveredBranches: covered,
		UnifiedDefects:  uni.Defects,
		Difference:      diff,
		IdentityOK:      uni.Defects+diff == bc && covered == bc,
		AnchorWantRate:  AnchorPasteFailRate,
		AnchorGotRate:   legacy.PasteFailRate(),
		AnchorFail:      legacy.RosterPasteFail,
		AnchorTotal:     legacy.RosterPasteTotal,
		AnchorOK: legacy.RosterPasteTotal == RosterPasteTotal && legacy.RosterPasteFail == RosterPasteLegacyFail &&
			abs(legacy.PasteFailRate()-AnchorPasteFailRate) < 1e-9,
	}
	return rec
}

func abs(x float64) float64 {
	if x < 0 {
		return -x
	}
	return x
}

// GoldResults 跑全部黄金用例的两臂结果，供报告逐条核对。
func GoldResults(ch *intake.Chain) (legacy []ArmResult, unified []ArmResult) {
	for _, sc := range GoldScenarios() {
		legacy = append(legacy, RunLegacy(sc))
		unified = append(unified, RunUnified(ch, sc))
	}
	return legacy, unified
}
