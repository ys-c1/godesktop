package main

import (
	"fmt"
	"os"

	"godesktop/internal/lifecycle"
	"godesktop/internal/model"
	"godesktop/internal/window"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: godesktop demo | fsdemo")
		os.Exit(2)
	}
	switch os.Args[1] {
	case "demo":
		runDemo()
	case "fsdemo":
		runFSDemo()
	default:
		fmt.Fprintf(os.Stderr, "未知子命令 %q（支持 demo、fsdemo）\n", os.Args[1])
		os.Exit(2)
	}
}

// runFSDemo 用生产 Manager API 重演“主屏窗口 -> 全屏 -> 切换键回来”：
// 先展示旧版只存矩形、按当前屏夹取如何把窗口甩到副屏；
// 再展示保存（显示器编号+矩形+屏幕几何）后的同屏还原，
// 并对任务栏遮挡做一次独立判定。
func runFSDemo() {
	layout := []model.Monitor{
		window.NewMonitor("mon-primary", model.Rect{X: 0, Y: 0, W: 1920, H: 1080}, 40, window.TaskbarBottom, true),
		window.NewMonitor("mon-right", model.Rect{X: 1920, Y: 0, W: 1920, H: 1080}, 40, window.TaskbarBottom, false),
	}
	primary, _ := window.NewLayout(layout...).Primary()
	secondary := layout[1]

	// 事故方向：窗口原本在主屏，全屏后按切换键回来，旧逻辑按“当前屏=副屏”夹取。
	preOnPrimary := model.Rect{X: 120, Y: 120, W: 800, H: 600}
	legacy := window.New(secondary.Bounds).Clamp(preOnPrimary)
	legacyOverlap, legacyOcc, legacyArea := window.TaskbarOcclusion(legacy, secondary)
	fmt.Println("== 旧版（只存矩形，恢复按当前屏=mon-right 夹取）==")
	fmt.Printf("  全屏前矩形: %+v（归属 mon-primary）\n", preOnPrimary)
	fmt.Printf("  恢复矩形:   %+v -> 被甩到副屏左缘\n", legacy)
	fmt.Printf("  独立任务栏判定(对 mon-right 任务栏带): occluded=%v overlap=%+v area=%d\n", legacyOcc, legacyOverlap, legacyArea)

	// 修复版：完整状态集合 + 同屏还原。
	m := window.NewWithLayout(layout...)
	preOnSecondary := model.Rect{X: 2200, Y: 120, W: 800, H: 600} // 用户的窗口在副屏
	m.Open(model.Window{ID: "main", Title: "主页", Bounds: preOnSecondary, MonitorID: "mon-right"})

	rec, err := m.EnterFullscreen("main", "mon-right", window.FullscreenExclusive)
	if err != nil {
		panic(err)
	}
	fmt.Println("\n== 修复版（全屏前保存状态集合）==")
	fmt.Printf("  记录: before.monitor=%s before.bounds=%+v\n", rec.Before.MonitorID, rec.Before.Bounds)
	fmt.Printf("        fullscreen.monitor=%s fullscreen.bounds=%+v mode=%s\n",
		rec.FullscreenMonitor, rec.FullscreenBounds, rec.Mode)
	fmt.Printf("        拓扑指纹=%s\n", rec.Before.LayoutFP)

	// 状态集合随退出流程落盘（lifecycle.State）。
	life := lifecycle.New()
	if !life.Save(lifecycle.State{
		Windows:    m.Snapshot(),
		Monitors:   m.Layout().All(),
		Fullscreen: m.FullscreenRecords(),
		LastMsg:    "before-exit-fullscreen",
	}) {
		fmt.Println("  落盘失败（排空状态？）")
	}
	if saved, ok := life.Latest(); ok {
		fmt.Printf("  已落盘: windows=%d monitors=%d fullscreenRecords=%d\n",
			len(saved.Windows), len(saved.Monitors), len(saved.Fullscreen))
	}

	// 模拟“按切换键离开又回来”后退出全屏。
	out, err := m.ExitFullscreen("main")
	if err != nil {
		panic(err)
	}
	fmt.Printf("  还原结果: target=%s ownershipOK=%v rectRestored=%v bounds=%+v\n",
		out.TargetMonitorID, out.OwnershipOK, out.RectRestored, out.Bounds)
	fmt.Printf("  独立任务栏判定: occluded=%v overlap=%+v area=%d\n",
		out.TaskbarOccluded, out.TaskbarOverlap, out.TaskbarOverlapArea)

	// 对照：同一还原矩形若错误地对主屏任务栏做判定会怎样（说明判据必须绑定所属屏）。
	wrongBand, wrongOcc, wrongArea := window.TaskbarOcclusion(out.Bounds, primary)
	fmt.Printf("  反例对照(误对 mon-primary 任务栏): occluded=%v area=%d overlap=%+v\n", wrongOcc, wrongArea, wrongBand)

	fmt.Println("\n结论：屏幕归属(MonitorID)与矩形必须同时保存、按同一块屏还原；")
	fmt.Println("      任务栏遮挡用独立判据 TaskbarOcclusion 单独判定、单独计数。")
}
