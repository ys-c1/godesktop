package window

import "godesktop/internal/model"

// 本文件只放与窗口/屏幕矩形有关的纯几何判定。
// 注意：任务栏遮挡不在夹取逻辑里“顺带”判断，它有独立入口 TaskbarOcclusion。

// intersectRect 返回两个矩形的交集；无面积交时 ok=false。
func intersectRect(a, b model.Rect) (model.Rect, bool) {
	x0 := maxInt(a.X, b.X)
	y0 := maxInt(a.Y, b.Y)
	x1 := minInt(a.X+a.W, b.X+b.W)
	y1 := minInt(a.Y+a.H, b.Y+b.H)
	if x1 <= x0 || y1 <= y0 {
		return model.Rect{}, false
	}
	return model.Rect{X: x0, Y: y0, W: x1 - x0, H: y1 - y0}, true
}

func areaRect(r model.Rect) int { return r.W * r.H }

func centerOf(r model.Rect) (int, int) { return r.X + r.W/2, r.Y + r.H/2 }

func containsPoint(r model.Rect, x, y int) bool {
	return x >= r.X && x < r.X+r.W && y >= r.Y && y < r.Y+r.H
}

// withinRect 报告 r 是否整体落在 area 内（含边界）。
func withinRect(r, area model.Rect) bool {
	return r.W >= 0 && r.H >= 0 &&
		r.X >= area.X && r.Y >= area.Y &&
		r.X+r.W <= area.X+area.W &&
		r.Y+r.H <= area.Y+area.H
}

// clampInto 把 r 收缩/平移进 area，保证结果整体位于 area 内。
// 与旧 Clamp 的区别：以工作区（已扣除任务栏）为边界，而不是整块屏幕，
// 也不使用“至少露出标题栏”的放宽规则。
func clampInto(r, area model.Rect) model.Rect {
	if r.W > area.W {
		r.W = area.W
	}
	if r.H > area.H {
		r.H = area.H
	}
	if r.X < area.X {
		r.X = area.X
	}
	if r.Y < area.Y {
		r.Y = area.Y
	}
	if r.X+r.W > area.X+area.W {
		r.X = area.X + area.W - r.W
	}
	if r.Y+r.H > area.Y+area.H {
		r.Y = area.Y + area.H - r.H
	}
	return r
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
