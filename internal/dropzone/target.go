package dropzone

import (
	"fmt"
	"path/filepath"
	"strings"
	"sync"

	"godesktop/internal/model"
)

// 投放目标的归属面。主窗口投放区与托盘投放目标必须走同一套判定。
const (
	ScopeMainWindow = "main-window"
	ScopeTray       = "tray"
)

// Criteria 是所有投放目标共用的判定条件：扩展名白名单 → 目录深度 → 文件头魔数。
type Criteria struct {
	// AllowExt 允许的扩展名，统一小写、带点，如 ".png"。
	AllowExt []string
	// Magic 可选文件头魔数；非空时每个通过扩展名的文件都要提供头部字节并匹配。
	Magic []byte
	// MaxDepth 目录深度上限（路径段数，与 DepthOK 同义）；-1 表示不限制。
	MaxDepth int
}

// Validate 校验判定条件取值。
func (c Criteria) Validate() error {
	if c.MaxDepth < -1 {
		return fmt.Errorf("%w: MaxDepth 必须 >= -1", model.ErrBadOption)
	}
	for _, e := range c.AllowExt {
		if e == "" {
			continue
		}
		if !strings.HasPrefix(strings.ToLower(e), ".") {
			return fmt.Errorf("%w: 扩展名必须带点：%q", model.ErrBadOption, e)
		}
	}
	return nil
}

// Target 是一个投放目标。主窗口的拖放区与托盘图标投放目标都是 Target，
// 区别只在 Scope 与 Rect；判定一律调用 Judge，不允许各写一套。
type Target struct {
	ID       string
	Scope    string
	Rect     model.Rect
	Criteria Criteria

	hover *Hover
}

// NewTarget 建一个投放目标；hoverThrottle 与 Hover 状态机的节流参数一致。
func NewTarget(id, scope string, rect model.Rect, c Criteria, hoverThrottle int) (*Target, error) {
	if strings.TrimSpace(id) == "" {
		return nil, fmt.Errorf("%w: 投放目标 ID 为空", model.ErrBadOption)
	}
	if scope != ScopeMainWindow && scope != ScopeTray {
		return nil, fmt.Errorf("%w: 未知投放面 %q", model.ErrBadOption, scope)
	}
	if err := c.Validate(); err != nil {
		return nil, err
	}
	h, err := NewHover(hoverThrottle)
	if err != nil {
		return nil, err
	}
	return &Target{ID: id, Scope: scope, Rect: rect, Criteria: c, hover: h}, nil
}

// Contains 报告屏幕坐标是否落在目标矩形内。
func (t *Target) Contains(x, y int) bool {
	return x >= t.Rect.X && y >= t.Rect.Y &&
		x < t.Rect.X+t.Rect.W && y < t.Rect.Y+t.Rect.H
}

// Judge 是主窗口与托盘共用的唯一投放判定管线。
//
// paths 为待投放路径；heads 可选，键为路径、值为文件头字节，
// 仅当 Criteria.Magic 非空时使用。每个路径按顺序过三关，
// 任一关失败即拒绝并在 Reason 中记录第一条失败原因。
func Judge(c Criteria, paths []string, heads map[string][]byte) *Verdict {
	allow := map[string]bool{}
	for _, a := range c.AllowExt {
		allow[strings.ToLower(strings.TrimSpace(a))] = true
	}
	v := &Verdict{Reason: map[string]string{}}
	for _, p := range paths {
		ext := strings.ToLower(strings.TrimSpace(filepath.Ext(p)))
		if !allow[ext] {
			v.Rejected = append(v.Rejected, p)
			v.Reason[p] = "扩展名不在白名单"
			continue
		}
		if c.MaxDepth >= 0 && !DepthOK(p, c.MaxDepth) {
			v.Rejected = append(v.Rejected, p)
			v.Reason[p] = "目录深度超过上限"
			continue
		}
		if len(c.Magic) > 0 {
			head, ok := heads[p]
			if !ok {
				v.Rejected = append(v.Rejected, p)
				v.Reason[p] = "缺少文件头字节"
				continue
			}
			if !HeadAllowed(head, c.Magic) {
				v.Rejected = append(v.Rejected, p)
				v.Reason[p] = "文件头与允许类型不匹配"
				continue
			}
		}
		v.Accepted = append(v.Accepted, p)
	}
	return v
}

// Judge 跑该目标自己的判定条件。
func (t *Target) Judge(paths []string, heads map[string][]byte) *Verdict {
	return Judge(t.Criteria, paths, heads)
}

// HoverEvent 转发悬停状态机事件，返回状态是否真正发生进出变化。
func (t *Target) HoverEvent(enter bool) bool { return t.hover.Event(enter) }

// Inside 报告当前是否悬停在目标内。
func (t *Target) Inside() bool { return t.hover.Inside() }

// Registry 注册并命中全部投放目标；主窗口与托盘目标登记在同一张表中。
type Registry struct {
	mu       sync.Mutex
	throttle int
	targets  map[string]*Target
	order    []string
}

// NewRegistry 建目标注册表；hoverThrottle 必须 >=1。
func NewRegistry(hoverThrottle int) *Registry {
	if hoverThrottle < 1 {
		hoverThrottle = 1
	}
	return &Registry{throttle: hoverThrottle, targets: map[string]*Target{}}
}

// Register 登记目标，ID 重复返回错误。
func (r *Registry) Register(t *Target) error {
	if t == nil {
		return fmt.Errorf("%w: 目标为空", model.ErrBadOption)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.targets[t.ID]; ok {
		return fmt.Errorf("%w: 投放目标重复 %s", model.ErrBadOption, t.ID)
	}
	r.targets[t.ID] = t
	r.order = append(r.order, t.ID)
	return nil
}

// Get 按 ID 取目标。
func (r *Registry) Get(id string) (*Target, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	t, ok := r.targets[id]
	return t, ok
}

// Hit 返回包含坐标的最上层目标（后注册者优先，模拟 Z 序）；无命中返回 nil。
func (r *Registry) Hit(x, y int) *Target {
	r.mu.Lock()
	defer r.mu.Unlock()
	var hit *Target
	for _, id := range r.order {
		if t := r.targets[id]; t.Contains(x, y) {
			hit = t
		}
	}
	return hit
}

// HandleAt 是拖放落点的统一入口：先几何命中目标，再用该目标的共用管线判定。
// 没有任何目标命中时返回 nil 与一个全部拒绝的 Verdict。
func (r *Registry) HandleAt(x, y int, paths []string, heads map[string][]byte) (*Target, *Verdict) {
	t := r.Hit(x, y)
	if t == nil {
		v := &Verdict{Reason: map[string]string{}}
		for _, p := range paths {
			v.Rejected = append(v.Rejected, p)
			v.Reason[p] = "落点不在任何投放目标内"
		}
		return nil, v
	}
	return t, t.Judge(paths, heads)
}

// Hover 转发指定目标的悬停事件；返回是否变化与当前是否在内。
func (r *Registry) Hover(id string, enter bool) (changed bool, inside bool, err error) {
	r.mu.Lock()
	t, ok := r.targets[id]
	r.mu.Unlock()
	if !ok {
		return false, false, fmt.Errorf("%w: 投放目标 %s", model.ErrNotFound, id)
	}
	changed = t.HoverEvent(enter)
	return changed, t.Inside(), nil
}

// Count 返回注册目标数。
func (r *Registry) Count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.order)
}
