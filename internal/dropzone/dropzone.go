// Package dropzone 处理文件投放：扩展名与文件头双判定、悬停节流、目录深度限制。
package dropzone

import (
	"path/filepath"
	"strings"
	"time"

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

// 悬停节流的时间参数。边界抖动约每秒 20 次进出翻转，即半周期 50ms。
// 窗口必须严格大于抖动半周期，否则抖动照样透传；窗口超过 100ms 后，
// 连真实进出也会被整体推迟，迟滞替代了闪烁，问题并没有消失。
const (
	// ToggleHz 是边界抖动频率：每秒约 20 次进入/离开翻转。
	ToggleHz = 20
	// TremorHalf 是一个抖动半周期，节流窗口的理论下界。
	TremorHalf = time.Second / ToggleHz
	// LatencyBudget 是悬停反馈可接受的延迟上界。
	LatencyBudget = 100 * time.Millisecond
)

// Hover 是投放区悬停状态机，按时间窗合并抖动事件。
//
// 只有新的 enter/leave 与当前显示状态不同、并且连续保持 window 之后，
// 才在帧回调里提交。窗口用时间而非事件计数表达：事件频率会随窗口尺寸
// 和鼠标移动变化，计数节流在抖动流里等于没有节流。
type Hover struct {
	window  time.Duration
	shown   bool
	pending bool
	since   time.Time
	hasPend bool
}

// NewHover 建状态机，window 为悬停状态的最小保持时间；0 表示不节流。
func NewHover(window time.Duration) (*Hover, error) {
	if window < 0 {
		return nil, model.ErrBadOption
	}
	return &Hover{window: window}, nil
}

// WindowInterval 返回给定刷新率下可用的节流窗口区间。
//
// 下界是抖动半周期，窗口必须严格大于它才能合并不掉 20Hz 的进出翻转；
// 真实抖动半周期有波动，下界还应加上实测分布的最大值余量。上界由延迟
// 预算减去一帧的显示量化误差，保证提交延迟不超过 LatencyBudget。
// 刷新率只决定一帧有多长，窗口本身仍以时间表达；换算成帧时同一毫秒
// 值在高刷屏上占更多帧，这也是按帧提参数时必须重新折算的原因。
func WindowInterval(hz int) (min, max time.Duration, err error) {
	if hz <= 0 {
		return 0, 0, model.ErrBadOption
	}
	frame := time.Second / time.Duration(hz)
	min = TremorHalf
	max = LatencyBudget - frame
	if max < min {
		return 0, 0, model.ErrBadOption
	}
	return min, max, nil
}

// WindowForFrames 把帧数按刷新率折算成时间窗，一帧计为 1/hz 秒。
func WindowForFrames(hz, frames int) (time.Duration, error) {
	if hz <= 0 || frames <= 0 {
		return 0, model.ErrBadOption
	}
	return time.Duration(frames) * time.Second / time.Duration(hz), nil
}

// FramesForWindow 把时间窗折算成给定刷新率下的帧数，向上取整。
func FramesForWindow(hz int, d time.Duration) (int, error) {
	if hz <= 0 || d < 0 {
		return 0, model.ErrBadOption
	}
	if d == 0 {
		return 0, nil
	}
	return int((d*time.Duration(hz) + time.Second - 1) / time.Second), nil
}

// Event 处理一次进入或离开事件，返回显示状态是否变化。
func (h *Hover) Event(at time.Time, enter bool) bool {
	switch {
	case enter == h.shown:
		h.hasPend = false
	case !h.hasPend || h.pending != enter:
		h.pending = enter
		h.since = at
		h.hasPend = true
	}
	return h.Advance(at)
}

// Advance 在帧回调里推进状态，返回显示状态是否变化。
// 调用方应每帧调用一次，窗口到期后的第一帧才提交，提交点因此最多晚一帧。
func (h *Hover) Advance(now time.Time) bool {
	if !h.hasPend || h.pending == h.shown {
		h.hasPend = false
		return false
	}
	if now.Sub(h.since) < h.window {
		return false
	}
	h.shown = h.pending
	h.hasPend = false
	return true
}

// Inside 报告当前显示状态是否为悬停。
func (h *Hover) Inside() bool { return h.shown }
