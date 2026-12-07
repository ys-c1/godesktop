// Package dropzone 处理文件投放：扩展名与文件头双判定、悬停节流、目录深度限制，
// 以及同名冲突的显式策略（询问/改名/覆盖/跳过）、批次内冲突规划、
// 按平台区分的大小写同名判定、策略记忆与投放执行。
//
// 覆盖类动作在执行层强制先把旧文件移入 internal/recycle 回收目录，可一键找回；
// 没有显式策略或记忆时规划结果只产出 Ask，绝不默认覆盖。
package dropzone

import (
	"path/filepath"
	"strings"

	"godesktop/internal/model"
)

// Verdict 是一次投放的判定结果。
type Verdict struct {
	Accepted []string
	Rejected []string
	Reason   map[string]string
}

// Parse 按扩展名白名单判定，扩展名统一小写。
func Parse(paths []string, allow []string) *Verdict {
	ok := map[string]bool{}
	for _, a := range allow {
		ok[strings.ToLower(a)] = true
	}
	v := &Verdict{Reason: map[string]string{}}
	for _, p := range paths {
		ext := strings.ToLower(strings.TrimSpace(filepath.Ext(p)))
		if ok[ext] {
			v.Accepted = append(v.Accepted, p)
			continue
		}
		v.Rejected = append(v.Rejected, p)
		v.Reason[p] = "扩展名不在白名单"
	}
	return v
}

// HeadAllowed 按文件头字节判定，data 至少要有 len(magic) 字节。
func HeadAllowed(data, magic []byte) bool {
	if len(magic) == 0 || len(data) < len(magic) {
		return false
	}
	for i := range magic {
		if data[i] != magic[i] {
			return false
		}
	}
	return true
}

// DepthOK 判断目录递归深度是否在允许范围内。
func DepthOK(rel string, maxDepth int) bool {
	if maxDepth < 0 {
		return false
	}
	rel = strings.Trim(rel, "/")
	if rel == "" {
		return true
	}
	return strings.Count(rel, "/")+1 <= maxDepth
}

// Hover 是投放区悬停状态机，带事件节流。
type Hover struct {
	inside   int
	throttle int
	seen     int
}

// NewHover 建状态机，throttle 为每隔多少次事件才更新一次。
func NewHover(throttle int) (*Hover, error) {
	if throttle < 1 {
		return nil, model.ErrBadOption
	}
	return &Hover{throttle: throttle}, nil
}

// Event 处理一次进入或离开，返回状态是否真的变化。
func (h *Hover) Event(enter bool) bool {
	h.seen++
	if h.seen%h.throttle != 0 {
		return false
	}
	prev := h.inside
	if enter {
		h.inside++
	} else if h.inside > 0 {
		h.inside--
	}
	return (prev == 0) != (h.inside == 0)
}

// Inside 报告当前是否处于悬停。
func (h *Hover) Inside() bool { return h.inside > 0 }
