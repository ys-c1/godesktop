// 多显示器坐标换算。
//
// 拖放链路上两侧坐标来自不同空间：
//   - OS 拖放回调给的光标位置是虚拟桌面下的物理像素（全局）；
//   - 投放区几何来自 DOM/布局层，是 DIP 逻辑像素，以主屏原点 (0,0) 为基准。
//
// 窗口被拖到副屏后，副屏有自己的原点 Bounds 与缩放 Scale。直接拿主屏参数
// （原点 0、缩放 1.0）解释副屏事件，会先错一个整屏宽度的原点；两块屏缩放比
// 不同时，偏差还要再按比例放大。本文件按光标所在屏做原点平移加缩放折算，
// 把两侧统一到物理像素后再做命中判定。
package dropzone

import (
	"errors"
	"math"
)

// ErrNoDisplay 表示光标位置不在任何已知显示器上。
var ErrNoDisplay = errors.New("光标位置不在任何显示器上")

// Display 描述一块显示器。Bounds 是 DIP 坐标下的全屏矩形，Scale 是该屏
// 物理像素相对 DIP 的缩放比（1.0 = 100%，1.5 = 150%，2.0 = 200%）。
type Display struct {
	ID     string
	Scale  float64
	Bounds RectF
}

// RectF 是浮点矩形：DIP 坐标下用逻辑像素，物理坐标下用物理像素。
type RectF struct {
	X, Y, W, H float64
}

// PointF 是浮点坐标点，DIP 或物理像素取决于上下文。
type PointF struct {
	X, Y float64
}

// DropEvent 是一次拖放事件里携带坐标的字段集合，这四个字段都必须按
// 光标所在屏换算，不能只换其中一部分：
type DropEvent struct {
	// Cursor 是 OS 回调给出的光标全局位置，物理像素（对应 Win32 拖放
	// 事件的 pt.x/pt.y、screenX/screenY 的物理像素形态）。
	Cursor PointF
	// Client 是光标相对投放区客户区的 DIP 偏移（对应 clientX/clientY），
	// 用于复核 ZoneGlobal + Client 是否与光标位置自洽。
	Client PointF
	// ZoneGlobal 是投放区左上角在虚拟桌面（DIP）下的全局位置。
	ZoneGlobal PointF
	// ZoneSize 是投放区客户区尺寸（DIP），缩放不同的屏上必须乘 Scale。
	ZoneSize PointF
}

// DropZone 是命中判定用的投放区矩形，单位由调用场景决定（DIP 或物理像素）。
type DropZone struct {
	Bounds RectF
}

// LocalToGlobal 把某块屏的 DIP 坐标换算成物理像素全局坐标：
//
//	物理 = 屏原点DIP*Scale + (DIP - 屏原点DIP) * Scale = DIP * Scale
//
// 原点平移项本身也要乘 Scale：副屏原点在物理桌面里并不等于它的 DIP 原点。
// 原点平移与缩放折算两步都不能省：只做加法、Scale 取 1.0，在异构缩放屏
// 上仍然会偏。
func LocalToGlobal(p PointF, d Display) (PointF, error) {
	if d.Scale <= 0 {
		return PointF{}, ErrNoDisplay
	}
	return PointF{
		X: d.Bounds.X*d.Scale + (p.X-d.Bounds.X)*d.Scale,
		Y: d.Bounds.Y*d.Scale + (p.Y-d.Bounds.Y)*d.Scale,
	}, nil
}

// GlobalToLocal 是 LocalToGlobal 的逆变换：物理像素全局坐标还原成该屏 DIP。
func GlobalToLocal(p PointF, d Display) (PointF, error) {
	if d.Scale <= 0 {
		return PointF{}, ErrNoDisplay
	}
	return PointF{
		X: d.Bounds.X + (p.X-d.Bounds.X*d.Scale)/d.Scale,
		Y: d.Bounds.Y + (p.Y-d.Bounds.Y*d.Scale)/d.Scale,
	}, nil
}

// DisplayAt 返回 DIP 全局光标所在的显示器；点在任何屏外则报错。
// 边界上的点归先报告的那块屏，调用方应保证显示器列表互不重叠。
func DisplayAt(cursorDIP PointF, displays []Display) (Display, error) {
	for _, d := range displays {
		if d.Scale <= 0 {
			continue
		}
		if cursorDIP.X >= d.Bounds.X && cursorDIP.X < d.Bounds.X+d.Bounds.W &&
			cursorDIP.Y >= d.Bounds.Y && cursorDIP.Y < d.Bounds.Y+d.Bounds.H {
			return d, nil
		}
	}
	return Display{}, ErrNoDisplay
}

// DisplayAtPhysical 用物理像素全局光标反查所在显示器：逐块屏把物理点
// 逆换算成该屏 DIP，落在该屏 DIP 边界内即命中。这是拖放事件的入口，
// 因为事件光标天然是物理像素。
func DisplayAtPhysical(cursorPhysical PointF, displays []Display) (Display, error) {
	for _, d := range displays {
		if d.Scale <= 0 {
			continue
		}
		dip, err := GlobalToLocal(cursorPhysical, d)
		if err != nil {
			continue
		}
		if dip.X >= d.Bounds.X && dip.X < d.Bounds.X+d.Bounds.W &&
			dip.Y >= d.Bounds.Y && dip.Y < d.Bounds.Y+d.Bounds.H {
			return d, nil
		}
	}
	return Display{}, ErrNoDisplay
}

// MapEvent 按光标所在屏把一次拖放事件换算到物理像素空间，返回：
//   - cursor：物理像素全局光标（与入参同一位置，便于直接参与命中判定）；
//   - zone：投放区在物理像素下的全局矩形，原点平移与尺寸都按该屏 Scale 折算。
//
// 取哪块屏的原点和 Scale 完全由光标位置决定，而不是由主屏或窗口创建时
// 所在的屏决定。
func MapEvent(ev DropEvent, displays []Display) (cursor PointF, zone DropZone, err error) {
	d, err := DisplayAtPhysical(ev.Cursor, displays)
	if err != nil {
		return PointF{}, DropZone{}, err
	}
	origin, err := LocalToGlobal(ev.ZoneGlobal, d)
	if err != nil {
		return PointF{}, DropZone{}, err
	}
	zone = DropZone{Bounds: RectF{
		X: origin.X,
		Y: origin.Y,
		W: ev.ZoneSize.X * d.Scale,
		H: ev.ZoneSize.Y * d.Scale,
	}}
	return ev.Cursor, zone, nil
}

// MapEventAdditionOnly 是对照实现：只做原点平移、不乘缩放（Scale 恒取
// 1.0）。同缩放屏上它恰好正确；异构缩放屏上残留偏差正好等于被省略的
// 缩放项，用于证明“只做加法换算仍会偏”。
func MapEventAdditionOnly(ev DropEvent, displays []Display) (cursor PointF, zone DropZone, err error) {
	d, err := DisplayAtPhysical(ev.Cursor, displays)
	if err != nil {
		return PointF{}, DropZone{}, err
	}
	flat := Display{ID: d.ID, Scale: 1.0, Bounds: d.Bounds}
	origin, err := LocalToGlobal(ev.ZoneGlobal, flat)
	if err != nil {
		return PointF{}, DropZone{}, err
	}
	zone = DropZone{Bounds: RectF{
		X: origin.X,
		Y: origin.Y,
		W: ev.ZoneSize.X,
		H: ev.ZoneSize.Y,
	}}
	return ev.Cursor, zone, nil
}

// Hit 报告点（与 zone 同坐标系，通常都是物理像素）是否落在投放区内。
func (z DropZone) Hit(p PointF) bool {
	return p.X >= z.Bounds.X && p.X < z.Bounds.X+z.Bounds.W &&
		p.Y >= z.Bounds.Y && p.Y < z.Bounds.Y+z.Bounds.H
}

// RoundPixel 把物理像素坐标四舍五入到整数像素，落点判定最终以整数像素结算。
func RoundPixel(p PointF) (x, y int) {
	return int(math.Round(p.X)), int(math.Round(p.Y))
}

// PixelDeviation 返回两个落点之间的欧氏距离（物理像素）。
func PixelDeviation(got, want PointF) float64 {
	dx := got.X - want.X
	dy := got.Y - want.Y
	return math.Sqrt(dx*dx + dy*dy)
}
