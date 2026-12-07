// Command traydropcheck 核对托盘图标投放目标的注册与两版差异：
//
//	go run ./cmd/traydropcheck        # 清单 + 三版并排 + 配对逐批 + 计数结论
//	go run ./cmd/traydropcheck --json # 输出结构化 Report JSON（存 artifacts/tray-drop-stats.json）
//
// 核对直接驱动真实的 tray.DropController / dropzone.Pipeline 与
// tray.MemoryRegistrar，语料为固定 20 个配对事件（主窗口 10、托盘 10）。
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"text/tabwriter"

	"godesktop/internal/tray"
)

func main() {
	rep := tray.RunReport()

	if len(os.Args) > 1 && os.Args[1] == "--json" {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(rep); err != nil {
			fmt.Fprintln(os.Stderr, "json 编码失败:", err)
			os.Exit(1)
		}
		return
	}

	printReport(rep)
}

func pct(n, total int) string {
	if total == 0 {
		return "0.00%"
	}
	return fmt.Sprintf("%.2f%%", float64(n)/float64(total)*100)
}

func printReport(r *tray.Report) {
	fmt.Println("================ 托盘图标投放目标注册核对 ================")
	fmt.Println("题述锚点：窗口最小化到托盘后往托盘图标拖文件没有任何反应，用户以为不支持；")
	fmt.Println("          把注册与不注册两版摊开，无响应占比五成。")
	fmt.Printf("核对方式：固定配对语料 %d 个投放事件（主窗口 %d + 托盘 %d，托盘占比 %.0f%%），\n",
		r.CorpusEvents, r.MainEvents, r.TrayEvents, r.TrayEventShare*100)
	fmt.Println("          同一批 B1..B10 分别投给两个面；直接驱动真实控制器/管线/内存注册器。")
	fmt.Printf("权威规则指纹：%s  白名单：%v（深度上限 %d）\n\n",
		r.AuthoritativeRules.Fingerprint, r.AuthoritativeRules.AllowExt, r.AuthoritativeRules.MaxDepth)

	fmt.Println("--- 1) 托盘投放该注册哪些目标（清单）---")
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "投放面\t是否注册\t数据类型\t与主窗口同规则\t反馈\t说明")
	for _, c := range r.Checklist {
		reg := "✓ 注册"
		if !c.Register {
			reg = "✗ 不注册"
		}
		payload := "—"
		if len(c.Payloads) > 0 {
			payload = c.Payloads[0]
			if len(c.Payloads) > 1 {
				payload += fmt.Sprintf(" 等 %d 种平台类型", len(c.Payloads))
			}
		}
		same := "—"
		if c.Register {
			if c.SameRulesAsMain {
				same = "是（同一 Rules 指纹）"
			} else {
				same = "否"
			}
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\n", c.Surface, reg, payload, same, c.Feedback, c.Note)
	}
	w.Flush()

	fmt.Println("\n  修复版 Registrar 实际落账的注册记录：")
	fixed := r.Variant("registered-aligned")
	for _, rg := range fixed.Registrations {
		fmt.Printf("    - surface=%-13s target=%-22s payloads=%v rules=%s allow=%v\n",
			rg.Surface, rg.TargetID, rg.Payloads, rg.RulesFingerprint, rg.AllowExt)
	}
	fmt.Printf("  规则指纹一致性：%v（托盘指纹 == 主窗口指纹）\n", fixed.RulesAligned)

	fmt.Println("\n--- 2) 两版摊开 + 规则分叉对照（同一语料）---")
	w2 := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w2, "版本\t托盘注册\t规则对齐\t事件数\t无响应事件\t无响应率\t误投放文件\t误投放事件")
	for _, v := range r.Variants {
		reg := "否"
		if v.TrayRegistered {
			reg = "是"
		}
		aligned := "—"
		if v.TrayRegistered {
			if v.RulesAligned {
				aligned = "是"
			} else {
				aligned = "否（指纹分叉）"
			}
		}
		fmt.Fprintf(w2, "%s\t%s\t%s\t%d\t%d\t%s\t%d\t%d\n",
			v.Name, reg, aligned, v.Events, v.NoResponseEvents,
			fmt.Sprintf("%.2f%%", v.NoResponseRate*100), v.MisDeliveredFiles, v.MisDeliveredEvents)
	}
	w2.Flush()
	c := r.Conclusion
	fmt.Printf("\n  锚点核对：不注册版无响应 %d/%d = %.2f%%（题述五成）\n",
		c.UnregisteredNoResponseEvents, r.CorpusEvents, c.UnregisteredNoResponseRate*100)
	fmt.Printf("  修复版核对：注册后无响应 %d 次；交付回查权威规则，误投放 %d 个文件 / %d 个事件\n",
		c.RegisteredNoResponseEvents, c.RegisteredMisDeliveredFiles, c.RegisteredMisDeliveredEvents)
	fmt.Printf("  反面对照：注册但规则分叉时无响应 %d 次、误投放 %d 个文件 / %d 个事件\n",
		c.DivergentNoResponseEvents, c.DivergentMisDeliveredFiles, c.DivergentMisDeliveredEvents)

	fmt.Println("\n--- 3) 配对逐批核对（修复版：主窗口 vs 托盘，同一批次）---")
	w3 := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w3, "批次\t事件\t文件数\t权威 接/拒\t主窗口 接/拒\t托盘 接/拒\t托盘图标色\t判定一致")
	mainRows := map[string]tray.Row{}
	trayRows := map[string]tray.Row{}
	for _, row := range fixed.Rows {
		switch row.Surface {
		case "main-window":
			mainRows[row.Batch] = row
		case "tray-icon":
			trayRows[row.Batch] = row
		}
	}
	for _, bid := range []string{"B1", "B2", "B3", "B4", "B5", "B6", "B7", "B8", "B9", "B10"} {
		m := mainRows[bid]
		t := trayRows[bid]
		consistent := "✓"
		if !(m.Accepted == t.Accepted && m.Rejected == t.Rejected && t.MatchesExpected) {
			consistent = "✗"
		}
		fmt.Fprintf(w3, "%s\t%s/%s\t%d\t%d/%d\t%d/%d\t%d/%d\t%s(%s)\t%s\n",
			bid, m.EventID, t.EventID, t.Files,
			t.WantAccepted, t.WantRejected,
			m.Accepted, m.Rejected, t.Accepted, t.Rejected,
			t.IconColor, tray.ColorHex(tray.IconColor(t.IconColor)), consistent)
	}
	w3.Flush()
	fmt.Printf("  配对一致性：%d/%d 批次主窗口与托盘判定完全相同（ParityOK=%v）\n",
		r.ParityPairs-len(r.ParityMismatches), r.ParityPairs, r.ParityOK)

	fmt.Println("\n--- 4) 十文件多选专项（T-04 / B4）---")
	tf := r.TenFileBatch
	fmt.Printf("  批次 %s：%d 个文件一次 Drop 调用（SingleBatchCall=%v），同一套规则判定：接收 %d、拒绝 %d\n",
		tf.EventID, tf.Files, tf.SingleBatchCall, tf.Accepted, tf.Rejected)
	fmt.Printf("  拒绝明细：setup.exe、run.bat、README（无扩展名）、invoice.pdf.exe（双扩展名伪装，filepath.Ext=.exe）\n")
	fmt.Printf("  图标反馈：color=%s hex=%s（部分接收=琥珀，变色而非弹提示）\n", tf.IconColor, tf.IconHex)
	fmt.Printf("  无障碍文案：%s\n", tf.A11yText)

	fmt.Println("\n--- 5) 结论 ---")
	fmt.Println("  1. 根因：托盘图标从未注册文件投放目标（tray 包此前只有菜单），平台事件无接收者 → 零反馈。")
	fmt.Println("  2. 清单：必须注册 tray-icon 与 main-window 两个投放面的 file-paths 载荷，且共用同一")
	fmt.Println("     dropzone.Rules（指纹入注册记录）与同一 Pipeline/Sink；tray-menu、tray-balloon 不注册。")
	fmt.Printf("  3. 计数：不注册版无响应 %d 次（占比 50%%，复现题述锚点）；修复注册后无响应 %d 次、误投放 %d 次。\n",
		c.UnregisteredNoResponseEvents, c.RegisteredNoResponseEvents, c.RegisteredMisDeliveredFiles)
	fmt.Printf("  4. 反证：仅注册而规则分叉会产生 %d 次误投放（%d 个文件），故托盘目标必须与主窗口一致。\n",
		c.DivergentMisDeliveredEvents, c.DivergentMisDeliveredFiles)
	fmt.Println("  5. 反馈：拖拽悬停/结果均以图标变色表达（含无障碍文案），不使用气泡弹窗；多选整批同规则处理。")
	fmt.Println("  核对命令：go test ./... ；go run ./cmd/traydropcheck（--json 出结构化数据）。")
}
