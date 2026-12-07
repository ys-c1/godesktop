package installer

import "testing"

// 场景：单个动态库，每单 20% 概率遇到占用，占用全部为读写占用，
// 对应用户给出的"安装失败占比两成"基线。
func TestRehearseBaselineTwentyPercent(t *testing.T) {
	scenes := []FileScene{{Path: "libcore.so", BusyRate: 20, RoMapShare: 0}}
	rep, err := Rehearse(2000, scenes, 0, 42)
	if err != nil {
		t.Fatal(err)
	}
	if got := pct(rep.BlindFails, rep.Runs); got < 17 || got > 23 {
		t.Fatalf("盲装失败率应在两成附近，实际 %.2f%%", got)
	}
	if rep.BlindSuccessRate < 77 || rep.BlindSuccessRate > 83 {
		t.Fatalf("盲装成功率应约 80%%，实际 %.2f%%", rep.BlindSuccessRate)
	}
	// 检测版不回滚：读写占用全部延后，成功率拉满。
	if rep.DetectSuccessRate != 100 {
		t.Fatalf("检测+延后应消除占用导致的失败，实际 %.2f%%", rep.DetectSuccessRate)
	}
	if rep.SuccessRateDelta < 17 || rep.SuccessRateDelta > 23 {
		t.Fatalf("成功率差值应约 20 个百分点，实际 %.2f", rep.SuccessRateDelta)
	}
	// 盲装不排队等释放、没有重启能力，重启次数为 0；检测版每单延后即重启一次。
	if rep.BlindReboot != 0 {
		t.Fatal("盲装不应产生重启")
	}
	if rep.RebootDelta != rep.DetectReboots || rep.DetectReboots == 0 {
		t.Fatalf("重启差值应等于检测版重启数，delta=%d detect=%d", rep.RebootDelta, rep.DetectReboots)
	}
	// 没有只读映射场景，热替换计数应为 0。
	if rep.DetectHotSwap != 0 {
		t.Fatalf("纯读写占用场景不应有热替换，实际 %d", rep.DetectHotSwap)
	}
}

// 占用全是只读映射：检测版靠热替换当场完成，零失败且零重启；
// 盲装不分形态，仍然按两成失败——这正是区分读写与只读映射的价值。
func TestRehearseRoMapNeedsNoReboot(t *testing.T) {
	scenes := []FileScene{{Path: "libui.so", BusyRate: 20, RoMapShare: 100}}
	rep, err := Rehearse(1000, scenes, 0, 7)
	if err != nil {
		t.Fatal(err)
	}
	if rep.BlindFails == 0 {
		t.Fatal("盲装把只读映射也当阻塞，应仍有失败")
	}
	if rep.DetectFails != 0 || rep.DetectReboots != 0 || rep.DetectDeferred != 0 {
		t.Fatalf("只读映射应全部热替换，零延后零重启: %+v", rep)
	}
	if rep.DetectHotSwap == 0 {
		t.Fatal("应统计到只读映射热替换")
	}
	if rep.RebootDelta != 0 {
		t.Fatalf("只读映射场景两版重启差应为 0，实际 %d", rep.RebootDelta)
	}
}

// 提示关闭率 100%：读写占用在替换前被用户关掉，零延后零重启。
func TestRehearsePromptAvoidsReboot(t *testing.T) {
	scenes := []FileScene{{Path: "libworker.so", BusyRate: 40, RoMapShare: 0}}
	rep, err := Rehearse(1000, scenes, 100, 11)
	if err != nil {
		t.Fatal(err)
	}
	if rep.DetectDeferred != 0 || rep.DetectReboots != 0 {
		t.Fatalf("全部当场关闭时不应产生延后与重启: %+v", rep)
	}
	if rep.DetectSuccessRate != 100 {
		t.Fatalf("提示关闭后成功率应为 100%%，实际 %.2f%%", rep.DetectSuccessRate)
	}
	// 盲装依旧失败约四成。
	if rep.BlindFails == 0 {
		t.Fatal("盲装失败率不应受提示能力影响")
	}
}

// 顽固占用跨重启仍不释放：延后清单保留，需要第二次重启。
func TestRehearsePersistentCountsReheat(t *testing.T) {
	scenes := []FileScene{{Path: "stubborn.dll", BusyRate: 100, RoMapShare: 0, Persistent: true}}
	rep, err := Rehearse(500, scenes, 0, 99)
	if err != nil {
		t.Fatal(err)
	}
	if rep.DetectReboots != 500 || rep.DetectReheated != 500 {
		t.Fatalf("每单都应重启一次且全部需要二次重启: %+v", rep)
	}
	if rep.DetectSuccessRate != 100 {
		t.Fatal("即使顽固占用，安装单本身也不再回滚失败")
	}
}

// 多文件混合：只读映射热替换、读写占用延后，按文件分别计数。
func TestRehearseMixedFiles(t *testing.T) {
	scenes := []FileScene{
		{Path: "a.so", BusyRate: 100, RoMapShare: 100}, // 永远只读映射
		{Path: "b.so", BusyRate: 100, RoMapShare: 0},   // 永远读写占用
		{Path: "c.so", BusyRate: 0},                    // 永远空闲
	}
	rep, err := Rehearse(300, scenes, 50, 3)
	if err != nil {
		t.Fatal(err)
	}
	// 盲装每单都有占用文件，必败。
	if rep.BlindFails != 300 {
		t.Fatalf("盲装应 300 单全败，实际 %d", rep.BlindFails)
	}
	if rep.DetectHotSwap != 300 {
		t.Fatalf("a.so 每单热替换，应计 300，实际 %d", rep.DetectHotSwap)
	}
	if rep.DetectDeferred < 100 || rep.DetectDeferred > 200 {
		t.Fatalf("b.so 约一半被提示关闭，延后数应在 100~200，实际 %d", rep.DetectDeferred)
	}
	if rep.DetectFails != 0 {
		t.Fatal("检测版不应有占用导致的失败")
	}
}

func TestRehearseRejectsBadInput(t *testing.T) {
	if _, err := Rehearse(0, []FileScene{{}}, 0, 1); err == nil {
		t.Fatal("零次演练应报错")
	}
	if _, err := Rehearse(10, nil, 0, 1); err == nil {
		t.Fatal("空场景应报错")
	}
	if _, err := Rehearse(10, []FileScene{{BusyRate: 10}}, 101, 1); err == nil {
		t.Fatal("提示关闭率超界应报错")
	}
}
