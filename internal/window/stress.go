package window

import (
	"fmt"

	"godesktop/internal/model"
)

// RunStressBench 覆盖规范语料之外的关键边界：
// 原屏热插拔消失、同编号屏改分辨率、全屏落在另一块屏、保存矩形本身压任务栏。
// 每条用例都用生产 Manager 的 Enter/Exit 路径，并给出期望与 pass 判定。
func RunStressBench() []StressRow {
	var rows []StressRow

	dual := BenchLayouts()[0].Monitors // primary + mon-right，均 1920x1080，任务栏 40

	// S1 保存时窗口在副屏 mon-right；恢复前副屏被拔掉，只剩 primary。
	{
		m := newBenchManager(dual)
		pre := model.Rect{X: 2200, Y: 120, W: 800, H: 600}
		m.wins["w"] = &model.Window{ID: "w", Visible: true, Z: 0, Bounds: pre, MonitorID: "mon-right", WinState: model.WindowStateNormal}
		m.order = []string{"w"}
		if _, err := m.EnterFullscreen("w", "mon-right", FullscreenExclusive); err != nil {
			panic(err)
		}
		m.SetLayout([]model.Monitor{dual[0]}) // 热插拔：副屏消失
		out, err := m.ExitFullscreen("w")
		if err != nil {
			panic(err)
		}
		pass := !out.MonitorFound && out.FellBack && out.TargetMonitorID == "mon-primary" &&
			!out.OwnershipOK && out.AdjustedToWork && !out.TaskbarOccluded &&
			withinRect(out.Bounds, dual[0].WorkArea)
		rows = append(rows, StressRow{
			Kind: "monitor-disconnected", Desc: "保存归属屏消失 -> 显式回退主屏并夹入工作区",
			OwnershipOK: out.OwnershipOK, FellBack: out.FellBack, LayoutChanged: out.LayoutChanged,
			RectRestored: out.RectRestored, WorkAdjusted: out.AdjustedToWork,
			TaskbarOccluded: out.TaskbarOccluded, TaskbarOverlap: out.TaskbarOverlapArea,
			Expected: "FellBack=true, Target=primary, 矩形在主屏工作区内, 任务栏不遮挡", Pass: pass,
		})
	}

	// S2a 同编号屏分辨率变大（1080p -> 2K），原矩形仍可逐值还原。
	{
		old := []model.Monitor{NewMonitor("primary", model.Rect{X: 0, Y: 0, W: 1920, H: 1080}, 40, TaskbarBottom, true)}
		new := []model.Monitor{NewMonitor("primary", model.Rect{X: 0, Y: 0, W: 2560, H: 1440}, 48, TaskbarBottom, true)}
		m := newBenchManager(old)
		pre := model.Rect{X: 100, Y: 100, W: 800, H: 600}
		m.wins["w"] = &model.Window{ID: "w", Visible: true, Z: 0, Bounds: pre, MonitorID: "primary", WinState: model.WindowStateNormal}
		m.order = []string{"w"}
		if _, err := m.EnterFullscreen("w", "primary", FullscreenExclusive); err != nil {
			panic(err)
		}
		m.SetLayout(new)
		out, _ := m.ExitFullscreen("w")
		pass := out.MonitorFound && out.LayoutChanged && out.OwnershipOK &&
			out.RectRestored && !out.AdjustedToWork && !out.TaskbarOccluded
		rows = append(rows, StressRow{
			Kind: "resolution-grew", Desc: "同编号屏分辨率变大 -> 仍按同一块屏逐值还原",
			OwnershipOK: out.OwnershipOK, FellBack: out.FellBack, LayoutChanged: out.LayoutChanged,
			RectRestored: out.RectRestored, WorkAdjusted: out.AdjustedToWork,
			TaskbarOccluded: out.TaskbarOccluded, TaskbarOverlap: out.TaskbarOverlapArea,
			Expected: "LayoutChanged=true, OwnershipOK, RectRestored, 无任务栏遮挡", Pass: pass,
		})
	}

	// S2b 同编号屏分辨率变小（1080p -> 768p），原矩形超出新工作区 -> 夹取修正且不遮任务栏。
	{
		old := []model.Monitor{NewMonitor("primary", model.Rect{X: 0, Y: 0, W: 1920, H: 1080}, 40, TaskbarBottom, true)}
		new := []model.Monitor{NewMonitor("primary", model.Rect{X: 0, Y: 0, W: 1366, H: 768}, 40, TaskbarBottom, true)}
		m := newBenchManager(old)
		pre := model.Rect{X: 100, Y: 120, W: 1200, H: 700} // 底边 820 > 新工作区高 728
		m.wins["w"] = &model.Window{ID: "w", Visible: true, Z: 0, Bounds: pre, MonitorID: "primary", WinState: model.WindowStateNormal}
		m.order = []string{"w"}
		if _, err := m.EnterFullscreen("w", "primary", FullscreenExclusive); err != nil {
			panic(err)
		}
		m.SetLayout(new)
		out, _ := m.ExitFullscreen("w")
		newWork := new[0].WorkArea
		pass := out.LayoutChanged && out.OwnershipOK && out.AdjustedToWork &&
			!out.RectRestored && !out.TaskbarOccluded && withinRect(out.Bounds, newWork)
		rows = append(rows, StressRow{
			Kind: "resolution-shrank", Desc: "同编号屏分辨率变小 -> 夹入新工作区，任务栏独立判定通过",
			OwnershipOK: out.OwnershipOK, FellBack: out.FellBack, LayoutChanged: out.LayoutChanged,
			RectRestored: out.RectRestored, WorkAdjusted: out.AdjustedToWork,
			TaskbarOccluded: out.TaskbarOccluded, TaskbarOverlap: out.TaskbarOverlapArea,
			Expected: "AdjustedToWork=true, 结果在新 WorkArea 内, TaskbarOccluded=false", Pass: pass,
		})
	}

	// S3 窗口在主屏，却要求在副屏全屏：两条屏幕编号都要记，退出按【全屏前归属屏】还原。
	{
		m := newBenchManager(dual)
		pre := model.Rect{X: 120, Y: 120, W: 900, H: 640}
		m.wins["w"] = &model.Window{ID: "w", Visible: true, Z: 0, Bounds: pre, MonitorID: "mon-primary", WinState: model.WindowStateNormal}
		m.order = []string{"w"}
		rec, err := m.EnterFullscreen("w", "mon-right", FullscreenExclusive)
		if err != nil {
			panic(err)
		}
		if rec.FullscreenMonitor != "mon-right" || rec.Before.MonitorID != "mon-primary" {
			panic("记录必须同时区分归属屏与全屏屏")
		}
		out, _ := m.ExitFullscreen("w")
		pass := out.OwnershipOK && out.TargetMonitorID == "mon-primary" && out.RectRestored &&
			out.Bounds == pre && !out.TaskbarOccluded
		rows = append(rows, StressRow{
			Kind: "fullscreen-on-other-monitor", Desc: "归属主屏、全屏在副屏 -> 退出回到归属主屏与原矩形",
			OwnershipOK: out.OwnershipOK, FellBack: out.FellBack, LayoutChanged: out.LayoutChanged,
			RectRestored: out.RectRestored, WorkAdjusted: out.AdjustedToWork,
			TaskbarOccluded: out.TaskbarOccluded, TaskbarOverlap: out.TaskbarOverlapArea,
			Expected: "Target=mon-primary, Bounds=PreRect, 无任务栏遮挡", Pass: pass,
		})
	}

	// S4 保存的矩形本身压任务栏带（旧夹屏把标题栏停在底边所致）：
	// 独立判定先能认出遮挡；生产还原按工作区修正后，终审不再遮挡。
	{
		home := dual[0]
		dirty := New(home.Bounds).Clamp(model.Rect{X: 3000, Y: 2000, W: 400, H: 300})
		_, beforeOcc, beforeArea := TaskbarOcclusion(dirty, home)
		m := newBenchManager(dual)
		m.wins["w"] = &model.Window{ID: "w", Visible: true, Z: 0, Bounds: dirty, MonitorID: "mon-primary", WinState: model.WindowStateNormal}
		m.order = []string{"w"}
		if _, err := m.EnterFullscreen("w", "mon-primary", FullscreenExclusive); err != nil {
			panic(err)
		}
		out, _ := m.ExitFullscreen("w")
		// 对照：有编号但只做整屏旧 Clamp 的消融路径不会修掉压带矩形。
		legacyR := New(home.Bounds).Clamp(dirty)
		_, legacyOcc, legacyArea := TaskbarOcclusion(legacyR, home)
		pass := beforeOcc && beforeArea > 0 && out.AdjustedToWork && !out.TaskbarOccluded &&
			withinRect(out.Bounds, home.WorkArea) && legacyOcc && legacyArea == beforeArea
		rows = append(rows, StressRow{
			Kind: "dirty-rect-taskbar", Desc: "保存矩形压任务栏：独立判据识别，工作区还原修正；旧整屏 Clamp 保留遮挡",
			OwnershipOK: out.OwnershipOK, FellBack: out.FellBack, LayoutChanged: out.LayoutChanged,
			RectRestored: out.RectRestored, WorkAdjusted: out.AdjustedToWork,
			TaskbarOccluded: out.TaskbarOccluded, TaskbarOverlap: out.TaskbarOverlapArea,
			Expected: fmt.Sprintf("修复前遮挡=%v(area=%d)，修复后=false；旧Clamp仍遮挡=%v", beforeOcc, beforeArea, legacyOcc), Pass: pass,
		})
	}

	// S5 无边框全屏（borderless）矩形取 WorkArea，本身不压任务栏；退出原样还原。
	{
		m := newBenchManager(dual)
		pre := model.Rect{X: 2100, Y: 150, W: 1000, H: 700} // 位于 mon-right 工作区 {1920,0,1920,1040}
		m.wins["w"] = &model.Window{ID: "w", Visible: true, Z: 0, Bounds: pre, MonitorID: "mon-right", WinState: model.WindowStateNormal}
		m.order = []string{"w"}
		rec, err := m.EnterFullscreen("w", "mon-right", FullscreenBorderless)
		if err != nil {
			panic(err)
		}
		if rec.FullscreenBounds != dual[1].WorkArea {
			panic("borderless 全屏矩形应为 WorkArea")
		}
		out, _ := m.ExitFullscreen("w")
		pass := out.OwnershipOK && out.TargetMonitorID == "mon-right" && out.RectRestored && !out.TaskbarOccluded
		rows = append(rows, StressRow{
			Kind: "borderless-fullscreen", Desc: "无边框全屏占工作区 -> 退出回到副屏原矩形且不遮任务栏",
			OwnershipOK: out.OwnershipOK, FellBack: out.FellBack, LayoutChanged: out.LayoutChanged,
			RectRestored: out.RectRestored, WorkAdjusted: out.AdjustedToWork,
			TaskbarOccluded: out.TaskbarOccluded, TaskbarOverlap: out.TaskbarOverlapArea,
			Expected: "Target=mon-right, RectRestored, TaskbarOccluded=false", Pass: pass,
		})
	}

	return rows
}
