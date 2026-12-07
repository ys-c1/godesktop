package main

import (
	"fmt"

	"godesktop/internal/installer"
)

// rehearseDemo 对照"不检测直接替换"与"检测+延后"两版安装。
func rehearseDemo() {
	// 单动态库场景：20% 的安装单遇到占用，全部为读写占用（两成失败基线）。
	scenes := []installer.FileScene{
		{Path: "libcore.so", BusyRate: 20, RoMapShare: 0},
	}
	rep, err := installer.Rehearse(2000, scenes, 0, 42)
	if err != nil {
		panic(err)
	}
	fmt.Println("== 占用处置双版对照（2000 单，20% 遇到读写占用）==")
	fmt.Printf("不检测版 : 成功率 %6.2f%%  失败 %4d 单  重启 %d 次\n",
		rep.BlindSuccessRate, rep.BlindFails, rep.BlindReboot)
	fmt.Printf("检测+延后: 成功率 %6.2f%%  失败 %4d 单  重启 %d 次（延后文件 %d 个）\n",
		rep.DetectSuccessRate, rep.DetectFails, rep.DetectReboots, rep.DetectDeferred)
	fmt.Printf("差值     : 成功率 +%.2f 个百分点，重启 %d 次\n\n", rep.SuccessRateDelta, rep.RebootDelta)

	// 同 20% 占用率，但全为只读映射：热替换零重启。
	roScenes := []installer.FileScene{{Path: "libui.so", BusyRate: 20, RoMapShare: 100}}
	roRep, err := installer.Rehearse(2000, roScenes, 0, 7)
	if err != nil {
		panic(err)
	}
	fmt.Println("== 同占用率下只读映射场景 ==")
	fmt.Printf("不检测版 : 成功率 %6.2f%%  失败 %4d 单  重启 %d 次\n",
		roRep.BlindSuccessRate, roRep.BlindFails, roRep.BlindReboot)
	fmt.Printf("检测+延后: 成功率 %6.2f%%  热替换 %d 个  重启 %d 次\n",
		roRep.DetectSuccessRate, roRep.DetectHotSwap, roRep.DetectReboots)
}
