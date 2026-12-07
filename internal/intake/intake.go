// Package intake 是文件与文本进入应用的唯一处理链。
//
// 现象里“资源管理器复制文件后按粘贴没反应、只有拖放能用”，根因是
// 拖放与粘贴各走一套入口、粘贴入口根本没有接上处理链。本包把两条入口
// （以及键盘/无障碍激活、IPC 转发）收敛到同一个 Chain.Submit：
//
//	入口适配器（Drop / Paste / Keyboard / IPC）
//	        └─> Chain.Submit（唯一）
//	             1. clipboard.Resolve  来源归一化（文件格式 / 文本中的文件列表 / 纯文本 / 空）
//	             2. 路由               文件分支 or 文本分支 or 空载荷
//	             3. 文件分支 -> dropzone.Judge（扩展名/深度/文件头三关，复用拖放判定）
//	                文本分支 -> 长度校验后按文本接收
//
// 关键约束：
//   - 来源识别（文件还是文本）只在第 1、2 步发生一次；走错分支不会静默，
//     每个结论都带 Outcome.Message，每个拒绝都带 Fault.Code 与分支专属文案。
//   - 统一入口不抹平错误文案：文件三关沿用 dropzone 的原文，
//     文本/空载荷有自己的文案。
//
// BranchInventory 是代码分支数的唯一事实源，核对台据此做
// “统一后失败次数 vs 代码分支数”的差值核对，测试保证每个分支都被命中。
package intake

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"godesktop/internal/clipboard"
	"godesktop/internal/dropzone"
	"godesktop/internal/model"
)

// Origin 标识一次进入请求来自哪个入口表面。
type Origin string

const (
	// OriginDrop 拖放入口（操作系统拖放事件）。
	OriginDrop Origin = "drop"
	// OriginPaste 粘贴入口（Ctrl+V / 编辑菜单“粘贴”）。
	OriginPaste Origin = "paste"
	// OriginKeyboard 键盘/无障碍入口（焦点在投放区时的 Enter/Space、
	// 屏幕阅读器“粘贴/选择文件”动作）。
	OriginKeyboard Origin = "keyboard"
	// OriginIPC IPC 入口（渲染进程把事件转发到主进程）。
	OriginIPC Origin = "ipc"
)

// Route 是来源识别后的路由结果。
type Route string

const (
	// RouteFiles 原生文件载荷（拖放路径或 CF_HDROP/uri-list/gnome）。
	RouteFiles Route = "files"
	// RouteFilesFromText 只有 text/plain，但内容是文件列表，提升到文件链。
	RouteFilesFromText Route = "files-from-text"
	// RouteText 普通文本，走文本接收分支。
	RouteText Route = "text"
	// RouteEmpty 空剪贴板/空载荷。
	RouteEmpty Route = "empty"
)

// Code 是结果/故障的稳定码。
type Code string

const (
	// CodeTextTooLong 文本超过字符上限。
	CodeTextTooLong Code = "text-too-long"
	// CodeEmpty 载荷为空。
	CodeEmpty Code = "clipboard-empty"
)

// 分支 ID：与 BranchInventory 一一对应，也是核对台分支台账的键。
const (
	BranchRouteFilesNative   = "route.files-native"
	BranchRouteFilesFromText = "route.files-from-text"
	BranchRouteText          = "route.text"
	BranchRouteEmpty         = "route.empty"

	BranchFileAccept              = "file.accept"
	BranchFileRejectExt           = "file.reject-ext"
	BranchFileRejectDepth         = "file.reject-depth"
	BranchFileRejectMagicMissing  = "file.reject-magic-missing"
	BranchFileRejectMagicMismatch = "file.reject-magic-mismatch"

	BranchTextAccept        = "text.accept"
	BranchTextRejectTooLong = "text.reject-too-long"
)

// DefaultMaxTextChars 是文本分支的默认字符上限（按 rune 计）。
const DefaultMaxTextChars = 20000

// BranchInfo 描述统一链上的一个代码分支。
type BranchInfo struct {
	ID          string
	Stage       string // route / file-check / text-check
	Title       string
	Description string
}

// branchInventory 是统一链的全部分支（路由 4 + 文件终态 5 + 文本终态 2 = 11）。
// 新增分支必须登记到这里，并在测试/核对语料中至少命中一次。
var branchInventory = []BranchInfo{
	{BranchRouteFilesNative, "route", "原生文件路由", "拖放路径或 CF_HDROP/text-uri-list/gnome 解析出的文件，进入 dropzone.Judge"},
	{BranchRouteFilesFromText, "route", "文本文件列表提升", "text/plain 内容每行都是绝对路径或 file:// URI，提升到同一文件判定链"},
	{BranchRouteText, "route", "文本路由", "非空且不像文件列表的文本，进入文本接收分支"},
	{BranchRouteEmpty, "route", "空载荷路由", "剪贴板/请求没有任何文件或文本，返回显式空内容文案（不静默）"},

	{BranchFileAccept, "file-check", "文件全部通过", "扩展名、深度、文件头三关全过，加入接收列表"},
	{BranchFileRejectExt, "file-check", "扩展名拒绝", "扩展名不在白名单，文案：扩展名不在白名单"},
	{BranchFileRejectDepth, "file-check", "深度拒绝", "目录深度超过上限，文案：目录深度超过上限"},
	{BranchFileRejectMagicMissing, "file-check", "缺文件头拒绝", "配置了魔数但未提供头部字节，文案：缺少文件头字节"},
	{BranchFileRejectMagicMismatch, "file-check", "文件头不匹配拒绝", "头部字节与魔数不符，文案：文件头与允许类型不匹配"},

	{BranchTextAccept, "text-check", "文本接收", "文本非空且未超上限，按文本接收并回显字数"},
	{BranchTextRejectTooLong, "text-check", "文本超长拒绝", "rune 数超过上限，文案带实际字数与上限"},
}

// BranchInventory 返回统一链分支清单的副本。
func BranchInventory() []BranchInfo {
	out := make([]BranchInfo, len(branchInventory))
	copy(out, branchInventory)
	return out
}

// BranchCount 返回统一链的代码分支数（核对“失败次数 vs 分支数”的基准）。
func BranchCount() int { return len(branchInventory) }

// CodeBranch 把故障码映射到分支 ID；核对台用它统计分支命中。
func CodeBranch(code string) string {
	switch code {
	case dropzone.CodeExtRejected:
		return BranchFileRejectExt
	case dropzone.CodeDepthRejected:
		return BranchFileRejectDepth
	case dropzone.CodeMagicMissing:
		return BranchFileRejectMagicMissing
	case dropzone.CodeMagicMismatch:
		return BranchFileRejectMagicMismatch
	case string(CodeTextTooLong):
		return BranchTextRejectTooLong
	case string(CodeEmpty):
		return BranchRouteEmpty
	default:
		return ""
	}
}

// Fault 是一次未通过处理的明细；Message 是该分支专属、可直接展示的中文文案。
type Fault struct {
	Code    Code   `json:"code"`
	Target  string `json:"target,omitempty"`
	Message string `json:"message"`
}

// Request 是所有入口共用的请求形状。入口适配器负责把各自事件翻译成它。
type Request struct {
	// Origin 标识入口表面。
	Origin Origin `json:"origin"`
	// Paths 是显式文件路径（拖放事件、键盘文件选择器、IPC drop 通道）。
	Paths []string `json:"paths,omitempty"`
	// Text 是直接携带的纯文本（IPC paste 通道等）。
	Text string `json:"text,omitempty"`
	// Clip 是粘贴入口从剪贴板读取器得到的归一化内容；给定时优先于 Paths/Text。
	Clip *clipboard.Content `json:"clip,omitempty"`
	// Heads 可选文件头字节，键为路径；平台层在需要魔数判定时探测填充。
	Heads map[string][]byte `json:"heads,omitempty"`
	// MaxTextChars 单次请求的文本上限；<=0 时用 Chain.MaxTextChars。
	MaxTextChars int `json:"maxTextChars,omitempty"`
}

// Outcome 是统一链的结论。任何入口拿到的都是同一种结构。
type Outcome struct {
	Origin   Origin            `json:"origin"`
	Route    Route             `json:"route"`
	Branch   string            `json:"branch"`
	Handled  bool              `json:"handled"`
	OK       bool              `json:"ok"`
	Accepted []string          `json:"accepted,omitempty"`
	Text     string            `json:"text,omitempty"`
	Verdict  *dropzone.Verdict `json:"verdict,omitempty"`
	Faults   []Fault           `json:"faults,omitempty"`
	Message  string            `json:"message"`
}

// HasCode 报告结论中是否包含指定故障码。
func (o *Outcome) HasCode(code Code) bool {
	for _, f := range o.Faults {
		if f.Code == code {
			return true
		}
	}
	return false
}

// Chain 是唯一的接收处理链；零值不可用，请用 New 构造。
type Chain struct {
	Criteria     dropzone.Criteria
	MaxTextChars int
}

// New 建统一链并校验判定条件与文本上限。
func New(criteria dropzone.Criteria, maxTextChars int) (*Chain, error) {
	if err := criteria.Validate(); err != nil {
		return nil, err
	}
	if maxTextChars == 0 {
		maxTextChars = DefaultMaxTextChars
	}
	if maxTextChars < 1 {
		return nil, fmt.Errorf("%w: MaxTextChars 必须 >= 1", model.ErrBadOption)
	}
	return &Chain{Criteria: criteria, MaxTextChars: maxTextChars}, nil
}

// Submit 是所有入口唯一调用的处理入口。
func (c *Chain) Submit(req Request) *Outcome {
	o := &Outcome{Origin: req.Origin, Handled: true}
	if o.Origin == "" {
		o.Origin = OriginIPC
	}
	maxText := req.MaxTextChars
	if maxText <= 0 {
		maxText = c.MaxTextChars
	}

	// 1) 归一化载荷 + 唯一一次来源识别（含“文本中的文件列表”提升）。
	content := clipboard.Resolve(c.normalize(req))

	// 2) 路由分叉。
	switch {
	case len(content.Files) > 0:
		if content.FileOrigin == clipboard.FileOriginTextList {
			o.Route = RouteFilesFromText
			o.Branch = BranchRouteFilesFromText
		} else {
			o.Route = RouteFiles
			o.Branch = BranchRouteFilesNative
		}
		c.runFiles(o, content.Files, req.Heads)
	case strings.TrimSpace(content.Text) == "":
		o.Route = RouteEmpty
		o.Branch = BranchRouteEmpty
		msg := "剪贴板为空：没有可粘贴的文件，也没有文本"
		o.Faults = []Fault{{Code: CodeEmpty, Message: msg}}
		o.OK = false
		o.Message = fmt.Sprintf("%s未生效：%s", entryVerb(o.Origin), msg)
	default:
		o.Route = RouteText
		o.Branch = BranchRouteText
		n := utf8.RuneCountInString(content.Text)
		if n > maxText {
			o.Branch = BranchTextRejectTooLong
			msg := fmt.Sprintf("文本过长：共 %d 字，超过上限 %d 字，未粘贴", n, maxText)
			o.Faults = []Fault{{Code: CodeTextTooLong, Message: msg}}
			o.OK = false
			o.Message = fmt.Sprintf("%s文本未接收：%s", entryVerb(o.Origin), msg)
			return o
		}
		o.Branch = BranchTextAccept
		o.Text = content.Text
		o.OK = true
		o.Message = fmt.Sprintf("%s识别为文本，已接收 %d 字（按文本处理，未走文件判定）", entryVerb(o.Origin), n)
	}
	return o
}

// normalize 把入口请求归一成 clipboard.Content；不做分类，分类在 Resolve 里。
func (c *Chain) normalize(req Request) clipboard.Content {
	if req.Clip != nil {
		return *req.Clip
	}
	if len(req.Paths) > 0 {
		return clipboard.Content{
			Files:      append([]string(nil), req.Paths...),
			FileOrigin: clipboard.FileOriginNative,
		}
	}
	return clipboard.Content{Text: req.Text}
}

// runFiles 走与拖放完全相同的 dropzone.Judge 管线，并把结果翻译成统一 Outcome。
func (c *Chain) runFiles(o *Outcome, paths []string, heads map[string][]byte) {
	v := dropzone.Judge(c.Criteria, paths, heads)
	o.Verdict = v
	o.Accepted = append([]string(nil), v.Accepted...)
	for _, p := range v.Rejected {
		code := Code(v.Code[p])
		o.Faults = append(o.Faults, Fault{Code: code, Target: p, Message: v.Reason[p]})
	}
	var b strings.Builder
	verb := entryVerb(o.Origin)
	if len(v.Accepted) > 0 {
		fmt.Fprintf(&b, "%s识别为文件，已接收 %d 个", verb, len(v.Accepted))
	}
	if len(v.Rejected) > 0 {
		if b.Len() > 0 {
			b.WriteString("；")
		}
		fmt.Fprintf(&b, "%d 个被拒绝：", len(v.Rejected))
		for _, p := range v.Rejected {
			fmt.Fprintf(&b, "%s「%s」；", p, v.Reason[p])
		}
	}
	o.Message = strings.TrimSuffix(b.String(), "；")
	o.OK = len(v.Rejected) == 0
}

// Drop 是拖放入口适配器：拖放事件直接给出路径与可选文件头。
func (c *Chain) Drop(paths []string, heads map[string][]byte) *Outcome {
	return c.Submit(Request{Origin: OriginDrop, Paths: paths, Heads: heads})
}

// PasteContent 是粘贴入口适配器：调用方已从剪贴板读取器拿到归一化内容。
func (c *Chain) PasteContent(cl clipboard.Content) *Outcome {
	return c.Submit(Request{Origin: OriginPaste, Clip: &cl})
}

// Paste 是粘贴入口适配器：从剪贴板 Reader 读取后走同一条链。
func (c *Chain) Paste(r clipboard.Reader) (*Outcome, error) {
	cl, err := r.Read()
	if err != nil {
		return nil, err
	}
	return c.PasteContent(cl), nil
}

// KeyboardFiles 是键盘/无障碍入口适配器：文件选择器或无障碍动作给出路径。
func (c *Chain) KeyboardFiles(paths []string, heads map[string][]byte) *Outcome {
	return c.Submit(Request{Origin: OriginKeyboard, Paths: paths, Heads: heads})
}

// KeyboardPaste 是键盘/无障碍入口的粘贴动作（屏幕阅读器触发“粘贴”）。
func (c *Chain) KeyboardPaste(cl clipboard.Content) *Outcome {
	return c.Submit(Request{Origin: OriginKeyboard, Clip: &cl})
}

// entryVerb 返回入口表面的中文称谓，只用于汇总文案前缀；
// 分支专属错误文案在 Fault.Message 中原样保留。
func entryVerb(o Origin) string {
	switch o {
	case OriginDrop:
		return "拖放"
	case OriginPaste:
		return "粘贴"
	case OriginKeyboard:
		return "键盘/无障碍操作"
	case OriginIPC:
		return "IPC 请求"
	default:
		return "入口"
	}
}
