// Command accesssim 跑布局朗读两版对照与参数扫描，输出错读次数和交互延迟。
//
//	go run ./cmd/accesssim
package main

import (
	"fmt"
	"os"
	"text/tabwriter"

	"godesktop/internal/audit"
	"godesktop/internal/narration"
)

func main() {
	corpus := audit.DefaultCorpus()
	profiles := audit.AnchorProfiles()
	fmt.Println("godesktop 布局朗读核对台")
	fmt.Printf("语料：%d 个片段 = 8 个强制场景黄金片段 + %d 个标定配方片段（标定种子 %d，锚点错读率 %.0f%%）\n",
		len(corpus), len(profiles), audit.CalibrationSeed, audit.AnchorWrongRate*100)
	fmt.Printf("时间模型：每条朗读时长 ≈ %dms + %dms/字（虚拟毫秒轴，可复现；绝对延迟随真实 TTS 速率缩放）\n\n",
		narration.DefaultConfig().BaseSpeechMS, narration.DefaultConfig().SpeechCharMS)

	// 1) 两版（实为三臂）摊开对比。
	legacy := narration.DefaultConfig()
	legacy.Mode = narration.ModeLegacy
	notifyOnly := narration.DefaultConfig()
	notifyOnly.Mode = narration.ModeNotifyOnly
	policy := narration.DefaultConfig()

	arms := []audit.Summary{
		audit.RunCorpus(corpus, legacy, "A 无通知无暂停(现状基线)"),
		audit.RunCorpus(corpus, notifyOnly, "B 仅位置通知(不暂停不重排)"),
		audit.RunCorpus(corpus, policy, "C 暂停+位置通知+按新布局重排(交付)"),
	}
	fmt.Println("== 两版对照：读错位置次数 / 率 / 交互延迟 ==")
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "臂\t片段\t位置朗读事件\t读错(次)\t错读率\t打断语句\t带位置通知\t朝向延迟 mean/p95(ms)\t恢复首句 mean(ms)\t队列排空 mean(ms)")
	for _, s := range arms {
		fmt.Fprintf(w, "%s\t%d\t%d\t%d\t%.1f%%\t%d\t%d\t%.0f/%d\t%.0f\t%.0f\n",
			s.Name, s.Episodes, s.Eligible, s.Wrong, s.WrongRate()*100,
			s.Interrupted, s.PositionedNotices,
			audit.MeanMS(s.NoticeLatencyMS), audit.PercentileMS(s.NoticeLatencyMS, 0.95),
			audit.MeanMS(s.ResumeLatencyMS), audit.MeanMS(s.DrainLatencyMS))
	}
	w.Flush()
	fmt.Printf("锚点核对：题给现场无通知版错读率 %.1f%%；本模型 A 臂复现 %.1f%%（配方权重已标定）\n\n",
		audit.AnchorWrongRate*100, arms[0].WrongRate()*100)

	// 2) 必须暂停场景逐条核对（默认策略）。
	fmt.Println("== 必须暂停场景逐条核对（默认策略） ==")
	w2 := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w2, "场景\t片段\t窗口朗读事件\t读错\t打断\t通知带位置\t通知开始(ms)\t恢复开始(ms)")
	for _, ep := range audit.MandatoryEpisodes() {
		res := audit.RunEpisode(ep, policy)
		fmt.Fprintf(w2, "%s\t%s\t%d\t%d\t%d\t%v\t%d\t%d\n",
			ep.Kind, ep.ID, res.Eligible, res.Wrong, res.Interrupted,
			res.PositionedNotices > 0, res.NoticeStartMS, res.ResumeStartMS)
	}
	w2.Flush()
	fmt.Println()

	// 3) 参数可行取值扫描。
	fmt.Println("== 参数取值扫描（整份语料，默认其余参数不变） ==")
	w3 := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w3, "参数\t取值\t读错(次)\t打断(次)\t朝向 mean/p95(ms)\t恢复首句 mean(ms)\t队列排空 mean/p95(ms)")
	for _, row := range audit.Sweep(corpus) {
		fmt.Fprintf(w3, "%s\t%s\t%d\t%d\t%.0f/%d\t%.0f\t%.0f/%d\n",
			row.Axis, row.Value, row.Wrong, row.Interrupted,
			row.OrientMean, row.OrientP95, row.ResumeMean,
			row.DrainMean, row.DrainP95)
	}
	w3.Flush()

	// 4) 尾帧二次提交稳健性：不同 SettleMS 下的错读与打断。
	tail := audit.TailEpisodes()
	fmt.Printf("\n== 尾帧二次提交片段（%d 个，最终布局以尾提交为准）：稳定窗口核对 ==\n", len(tail))
	for _, settle := range []int{0, 80, 120, 200, 500} {
		cfg := policy
		cfg.SettleMS = settle
		s := audit.RunCorpus(tail, cfg, fmt.Sprintf("settle=%d", settle))
		fmt.Printf("SettleMS=%3dms：读错 %d 次，打断语句 %d 条，朝向延迟 mean %.0fms p95 %dms，恢复 mean %.0fms\n",
			settle, s.Wrong, s.Interrupted,
			audit.MeanMS(s.NoticeLatencyMS), audit.PercentileMS(s.NoticeLatencyMS, 0.95),
			audit.MeanMS(s.ResumeLatencyMS))
	}

	// 5) 端点代价：不打断当前句。
	noCut := policy
	noCut.InterruptCurrent = false
	sNoCut := audit.RunCorpus(corpus, noCut, "interrupt=false")
	fmt.Printf("\n端点对照 InterruptCurrent=false：读错 %d 次（默认 true 为 %d 次），打断 %d 条\n",
		sNoCut.Wrong, arms[2].Wrong, sNoCut.Interrupted)

	if arms[2].Wrong != 0 {
		fmt.Fprintf(os.Stderr, "核对失败：交付策略在标定语料上仍有 %d 次读错\n", arms[2].Wrong)
		os.Exit(1)
	}
	tailBad := 0
	for _, settle := range []int{0, 80, 120, 200, 500} {
		cfg := policy
		cfg.SettleMS = settle
		if audit.RunCorpus(tail, cfg, "").Wrong != 0 {
			tailBad++
		}
	}
	if tailBad > 0 {
		fmt.Fprintf(os.Stderr, "核对失败：尾帧语料有 %d 个 Settle 取值出现读错\n", tailBad)
		os.Exit(1)
	}
	fmt.Println("\n核对通过：交付策略在全部语料与全部 Settle 取值下读错为 0。")
}
