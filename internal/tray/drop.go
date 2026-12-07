package tray

import (
	"godesktop/internal/dropzone"
	"godesktop/internal/model"
)

// DropTarget 是托盘图标/托盘区域上的投放目标。
//
// 它不实现任何自己的扩展名/文件头/深度规则：所有判定都委托给
// dropzone.Target（与主窗口投放区同一个 Registry、同一个 Judge 管线），
// 从而保证“托盘的投放目标跟主窗口共用同一套判定”。
type DropTarget struct {
	Target *dropzone.Target
}

// NewDropTarget 在托盘面上建一个共用判定的投放目标。
func NewDropTarget(id string, rect model.Rect, criteria dropzone.Criteria, hoverThrottle int) (*DropTarget, error) {
	t, err := dropzone.NewTarget(id, dropzone.ScopeTray, rect, criteria, hoverThrottle)
	if err != nil {
		return nil, err
	}
	return &DropTarget{Target: t}, nil
}

// Judge 与主窗口目标完全相同的判定入口。
func (d *DropTarget) Judge(paths []string, heads map[string][]byte) *dropzone.Verdict {
	return d.Target.Judge(paths, heads)
}

// Contains 报告坐标是否落在托盘投放目标内。
func (d *DropTarget) Contains(x, y int) bool { return d.Target.Contains(x, y) }

// HoverEvent 转发悬停节流状态机。
func (d *DropTarget) HoverEvent(enter bool) bool { return d.Target.HoverEvent(enter) }

// Inside 报告是否悬停在托盘投放目标内。
func (d *DropTarget) Inside() bool { return d.Target.Inside() }
