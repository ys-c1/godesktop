package dropzone

import (
	"fmt"
	"path/filepath"
	"strings"

	"godesktop/internal/model"
)

// 稳定故障码：统一入口、核对台与测试按码统计分支，按 Reason 展示文案。
const (
	// CodeExtRejected 扩展名不在白名单。
	CodeExtRejected = "ext-rejected"
	// CodeDepthRejected 目录深度超过上限。
	CodeDepthRejected = "depth-rejected"
	// CodeMagicMissing 配置了文件头魔数但调用方没有提供头部字节。
	CodeMagicMissing = "magic-missing"
	// CodeMagicMismatch 文件头字节与魔数不匹配。
	CodeMagicMismatch = "magic-mismatch"
)

// 各拒绝分支面向用户的固定文案。统一入口复用这些原文，
// 不会把扩展名/深度/文件头三类错误抹平成同一句“失败”。
const (
	ReasonExtRejected   = "扩展名不在白名单"
	ReasonDepthRejected = "目录深度超过上限"
	ReasonMagicMissing  = "缺少文件头字节"
	ReasonMagicMismatch = "文件头与允许类型不匹配"
)

// Criteria 是文件载荷判定的统一条件：扩展名白名单 → 目录深度 → 文件头魔数。
// 拖放与粘贴（含剪贴板文件列表）必须使用同一份 Criteria、同一个 Judge。
type Criteria struct {
	// AllowExt 允许的扩展名，统一小写、带点，如 ".png"。
	AllowExt []string
	// MaxDepth 允许的路径段数上限（与 DepthOK 同义，如 2 允许 a/b）；
	// -1 表示不检查深度。注意零值 0 会拒绝除“无根段”外的几乎所有路径，
	// 构造 Chain 时应显式取值或用 -1。
	MaxDepth int
	// Magic 可选文件头魔数；非空时每个通过扩展名的文件都要提供 heads 并匹配。
	Magic []byte
}

// Validate 校验判定条件取值。
func (c Criteria) Validate() error {
	if c.MaxDepth < -1 {
		return fmt.Errorf("%w: MaxDepth 必须 >= -1", model.ErrBadOption)
	}
	for _, e := range c.AllowExt {
		e = strings.TrimSpace(e)
		if e == "" {
			continue
		}
		if !strings.HasPrefix(strings.ToLower(e), ".") {
			return fmt.Errorf("%w: 扩展名必须带点：%q", model.ErrBadOption, e)
		}
	}
	return nil
}

// Judge 是文件载荷唯一的判定管线。
//
// paths 为待判定路径（拖放事件给出的路径或剪贴板解析出的路径）；
// heads 可选，键为路径、值为文件头字节，仅当 Criteria.Magic 非空时使用。
// 每个路径按顺序过三关，任一关失败即拒绝，并在 Reason/Code 中记录
// 第一条失败原因。判定本身不做任何入口相关的假设——调用方是谁
// （拖放/粘贴/键盘/IPC）不影响结果。
func Judge(c Criteria, paths []string, heads map[string][]byte) *Verdict {
	allow := map[string]bool{}
	for _, a := range c.AllowExt {
		allow[strings.ToLower(strings.TrimSpace(a))] = true
	}
	v := &Verdict{Reason: map[string]string{}, Code: map[string]string{}}
	for _, p := range paths {
		ext := strings.ToLower(strings.TrimSpace(filepath.Ext(p)))
		if !allow[ext] {
			reject(v, p, CodeExtRejected, ReasonExtRejected)
			continue
		}
		if c.MaxDepth >= 0 && !DepthOK(p, c.MaxDepth) {
			reject(v, p, CodeDepthRejected, ReasonDepthRejected)
			continue
		}
		if len(c.Magic) > 0 {
			head, ok := heads[p]
			if !ok {
				reject(v, p, CodeMagicMissing, ReasonMagicMissing)
				continue
			}
			if !HeadAllowed(head, c.Magic) {
				reject(v, p, CodeMagicMismatch, ReasonMagicMismatch)
				continue
			}
		}
		v.Accepted = append(v.Accepted, p)
	}
	return v
}

func reject(v *Verdict, p, code, reason string) {
	v.Rejected = append(v.Rejected, p)
	v.Reason[p] = reason
	v.Code[p] = code
}
