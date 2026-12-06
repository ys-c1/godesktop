// Command chunkcheck 核对分片阈值区间：
//
//	go run ./cmd/chunkcheck            # 区间推导 + 两端点差值 + NACK 实测 + RSS 探针
//	go run ./cmd/chunkcheck rss-whole  # 子探针：整包路径进程峰值
//	go run ./cmd/chunkcheck rss-chunk 65536
package main

import (
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"

	"godesktop/internal/transfer"
)

func main() {
	if len(os.Args) < 2 {
		runCheck()
		return
	}
	switch os.Args[1] {
	case "check":
		runCheck()
	case "rss-base":
		runRSSBase()
	case "rss-whole":
		runRSSWhole()
	case "rss-chunk":
		if len(os.Args) < 3 {
			fmt.Fprintln(os.Stderr, "usage: chunkcheck rss-chunk <chunk-bytes>")
			os.Exit(2)
		}
		c, err := strconv.Atoi(os.Args[2])
		if err != nil {
			fmt.Fprintln(os.Stderr, "片大小不是整数:", err)
			os.Exit(2)
		}
		runRSSChunk(c)
	case "-h", "--help", "help":
		usage()
	default:
		fmt.Fprintf(os.Stderr, "未知子命令 %q\n", os.Args[1])
		usage()
		os.Exit(2)
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, "usage: chunkcheck [check|rss-base|rss-whole|rss-chunk <bytes>]")
}

func mib(b uint64) string { return fmt.Sprintf("%.3f MiB", float64(b)/1048576.0) }
func kib(b uint64) string { return fmt.Sprintf("%.2f KiB", float64(b)/1024.0) }

func runCheck() {
	p := transfer.DefaultRange()
	if err := p.Verify(); err != nil {
		fmt.Println("CHECK_FAIL: 区间约束复核失败:", err)
		os.Exit(1)
	}
	b := p.Budget

	fmt.Println("================ 分片阈值区间核对 ================")
	fmt.Printf("场景：插件单次载荷 S = %d B (%s)\n", b.PayloadBytes, mib(b.PayloadBytes))
	fmt.Printf("标定：整包接收进程峰值 P_all = %d B (%s)；并排倍数 = %.0fx → 分片参考峰值 P_ref = %d B (%s)\n",
		b.WholePeakBytes, mib(b.WholePeakBytes), b.ObservedSpeedup, p.ChunkedRefPeak, mib(p.ChunkedRefPeak))
	fmt.Println()
	fmt.Println("--- 不等式推导（C = 分片阈值）---")
	fmt.Printf("往返约束  N=ceil(S/C) <= R_max=%d  ⇒  C >= ceil(S/R_max) = %d B (%s)\n",
		b.RTTBudget, p.CFromRTT, kib(p.CFromRTT))
	fmt.Printf("开销约束  H/(C+H) <= eta=%.0f%%      ⇒  C >= ceil(H(1-eta)/eta) = %d B (%s)\n",
		b.HeaderOverheadMax*100, p.CFromHeader, kib(p.CFromHeader))
	fmt.Printf("内存证明  题述必要条件 C < M（M=单次可承受增量=%d B, %s）\n", b.MemIncrementBudget, mib(b.MemIncrementBudget))
	fmt.Printf("工程上界  计入副本 a=%d 与头 H=%d：aC+H <= M ⇒ C <= floor((M-H)/a) = %d B (%s)\n",
		b.CopyFactor, b.HeaderBytes, p.CEngUpper, kib(p.CEngUpper))
	fmt.Printf("落到 2 的幂调参网格，划出推荐区间：C ∈ [%d B (%s), %d B (%s)]\n",
		p.GridLow, kib(p.GridLow), p.GridHigh, mib(p.GridHigh))
	fmt.Println("  数轴：  64KiB ─────────── 256KiB ────── 512KiB ────── 1MiB ──│── <4MiB 严格界 C<M")
	fmt.Println("          ▲低端端点(往返最密)            默认256KiB      ▲高端端点(内存事件最大)")
	fmt.Println()

	fmt.Println("--- 两端点核对 ---")
	fmt.Printf("%-10s %-12s %-8s %-14s %-16s %-16s\n", "端点", "C", "片数N", "往返RTT=N", "单事件增量 aC+H", "核算进程峰值 B+2S+oN")
	printStat := func(tag string, s transfer.EndpointStat) {
		fmt.Printf("%-10s %-12s %-8d %-14d %-16s %-16s\n",
			tag, kib(s.ChunkSize), s.Chunks, s.LosslessRTT,
			fmt.Sprintf("%d B (%s)", s.EventIncrement, kib(s.EventIncrement)),
			fmt.Sprintf("%d B (%s)", s.AccountedPeak, mib(s.AccountedPeak)))
	}
	printStat("低端", p.Low)
	printStat("高端", p.High)
	c := p.Compare
	fmt.Println()
	fmt.Printf("往返次数差值：低端 %d 次 − 高端 %d 次 = %d 次（低端是高端的 %.0fx；高端把逐片往返压缩到 1/%.0f）\n",
		p.Low.LosslessRTT, p.High.LosslessRTT, c.RTTDelta, c.RTTFactor, c.RTTFactor)
	fmt.Printf("单事件内存增量差值：高端 − 低端 = %d B = %.3f MiB（高端单片事件 footprint 是低端的 %.2fx，线性随 C）\n",
		c.EventDeltaBytes, float64(c.EventDeltaBytes)/1048576.0, c.EventFactor)
	fmt.Printf("核算总峰值差值：低端 − 高端 = %d B（%s），来自 map 条目 o×(N_low−N_high)=%d×%d\n",
		c.PeakDeltaBytes, kib(uint64(c.PeakDeltaBytes)), b.MapEntryBytes, p.Low.Chunks-p.High.Chunks)
	fmt.Printf("  关键结论：乱序缓存必须持有全量 S、拼包瞬间 2S 共存，故进程总峰值在带内几乎不随 C 变；\n")
	fmt.Printf("  C 真正控制的是“单次收片增量”（线性）与“往返次数”（反比）。\n")
	fmt.Printf("整包 vs 核算峰值：1GiB / 低端峰值 = %.1fx，/ 高端峰值 = %.1fx；题给并排标定锚点 = %.0fx（P_ref=%s）。\n",
		c.LowSpeedupVsWhole, c.HighSpeedupVsWhole, c.AnchorSpeedup, mib(p.ChunkedRefPeak))
	fmt.Printf("帧头开销：低端 N×H/S 口径下头部占总线 %.2f%%；高端 %.2f%%。\n",
		p.Low.HeaderShare*100, p.High.HeaderShare*100)
	fmt.Println()

	fmt.Println("--- 内存预算 M 扫描（上界随 M 移动，证明内存约束决定区间顶端）---")
	fmt.Printf("%-14s %-14s %-12s %-18s\n", "M 单次增量预算", "网格顶端 C_hi", "顶端往返", "顶端单事件增量")
	for _, r := range transfer.Sensitivity(b, 1<<20, 2<<20, 4<<20, 8<<20) {
		fmt.Printf("%-14s %-14s %-12d %s\n", mib(r.MemBudget), kib(r.GridHigh), r.HighRTT, kib(r.HighEvent))
	}
	fmt.Println()

	fmt.Println("--- 实测 1：无损 10MiB 全量传输（内存链路 + 协议引擎）---")
	for _, c := range []uint64{p.Low.ChunkSize, p.High.ChunkSize} {
		payload := make([]byte, transfer.PayloadBytes)
		for i := range payload {
			payload[i] = byte(i * 7)
		}
		out, st, _, err := transfer.RunLoopback(1, payload, int(c), nil, 8)
		if err != nil || len(out) != int(transfer.PayloadBytes) {
			fmt.Println("CHECK_FAIL: 无损传输异常:", err)
			os.Exit(1)
		}
		equal := bytesEqual(out, payload)
		fmt.Printf("C=%-9s N=%3d 首发帧=%3d 发送帧=%3d NACK轮=%d 重发=%d 记账峰值=%s 内容一致=%v\n",
			kib(c), st.FirstSweepFrames, st.FirstSweepFrames, st.DataFramesSent, st.NACKRounds,
			st.RetransmitFrames, mib(st.MeterPeak), equal)
		if !equal {
			fmt.Println("CHECK_FAIL: 重组内容不一致")
			os.Exit(1)
		}
	}
	fmt.Println()

	fmt.Println("--- 实测 2：注入丢片 + NACK 重发（脚本丢 1/4/9 号各一次，两端点各跑）---")
	for _, c := range []uint64{p.Low.ChunkSize, p.High.ChunkSize} {
		payload := make([]byte, transfer.PayloadBytes)
		for i := range payload {
			payload[i] = byte(i * 13)
		}
		script := transfer.NewDropScript(map[uint32]int{1: 1, 4: 1, 9: 1})
		out, st, _, err := transfer.RunLoopback(2, payload, int(c), script, 8)
		if err != nil || !bytesEqual(out, payload) {
			fmt.Println("CHECK_FAIL: NACK 传输异常:", err)
			os.Exit(1)
		}
		fmt.Printf("C=%-9s 丢片=%d NACK轮=%d 重发帧=%d 累计发送=%d 收敛=%v\n",
			kib(c), st.DroppedFrames, st.NACKRounds, st.RetransmitFrames, st.DataFramesSent, st.Complete)
	}
	fmt.Println()

	fmt.Println("--- 实测 3：乱序重组（50,000B / 4096B 片，逆序投喂 + 重复片）---")
	demoOutOfOrder()
	fmt.Println()

	fmt.Println("--- 实测 4：真实进程 RSS 高水位探针（子进程 /proc/self/status VmHWM）---")
	runRSSProbes()

	fmt.Println()
	fmt.Println("CHECK_OK: 区间不等式、端点差值、乱序重组与 NACK 重发全部核对通过。")
}

func demoOutOfOrder() {
	payload := make([]byte, 50000)
	for i := range payload {
		payload[i] = byte(i)
	}
	const c = 4096
	sender, err := transfer.NewSender(3, payload, c)
	if err != nil {
		fmt.Println("CHECK_FAIL:", err)
		os.Exit(1)
	}
	recv, err := transfer.NewReassembler(3, uint64(len(payload)), sender.ChunkSize(), sender.TotalChunks(), nil)
	if err != nil {
		fmt.Println("CHECK_FAIL:", err)
		os.Exit(1)
	}
	n := int(sender.TotalChunks())
	// 逆序投喂。
	for i := n - 1; i >= 0; i-- {
		fr, _ := sender.Frame(uint32(i), false)
		f, _ := transfer.Decode(fr)
		if err := recv.Add(f); err != nil {
			fmt.Println("CHECK_FAIL: 乱序 Add:", err)
			os.Exit(1)
		}
	}
	// 重复投递 0 号。
	dup, _ := sender.Frame(0, false)
	df, _ := transfer.Decode(dup)
	_ = recv.Add(df)
	out, err := recv.Assemble()
	if err != nil || !bytesEqual(out, payload) {
		fmt.Println("CHECK_FAIL: 乱序拼接失败:", err)
		os.Exit(1)
	}
	fmt.Printf("片数 N=%d，逆序+重复投喂后 Missing=%v，拼接一致=true，缓存字节=%d\n",
		n, recv.Missing(), recv.CachedBytes())
}

func runRSSProbes() {
	exe, err := os.Executable()
	if err != nil {
		fmt.Println("  [rss] 无法定位可执行文件，跳过:", err)
		return
	}
	probes := [][]string{
		{"rss-base"},
		{"rss-whole"},
		{"rss-chunk", strconv.Itoa(int(transfer.LowEndpoint))},
		{"rss-chunk", strconv.Itoa(int(transfer.HighEndpoint))},
	}
	for _, args := range probes {
		cmd := exec.Command(exe, args...)
		cmd.Env = os.Environ()
		out, err := cmd.CombinedOutput()
		if err != nil {
			fmt.Printf("  [rss] %s 探针失败: %v\n%s\n", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
			continue
		}
		for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
			fmt.Println("  [rss]", line)
		}
	}
}

func runRSSBase() {
	runtime.GC()
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	fmt.Printf("RSS_PROBE tag=base vmhwm=%d heap_alloc=%d\n", readVmHWM(), ms.HeapAlloc)
}

func runRSSWhole() {
	// 复刻旧通道：调用方把整包 10MiB 作为一个 string 载荷跨过 IPC 边界，
	// 接收端一次性读入并在处理侧再取字节副本。
	S := transfer.PayloadBytes
	pkt := make([]byte, S)
	for i := range pkt {
		pkt[i] = byte(i)
	}
	msg := string(pkt)
	work := []byte(msg)
	runtime.KeepAlive(pkt)
	runtime.KeepAlive(msg)
	runtime.KeepAlive(work)
	runtime.GC()
	runtime.GC()
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	fmt.Printf("RSS_PROBE tag=whole-packet S=%d vmhwm=%d (%.2f MiB) heap_alloc=%d (%.2f MiB)\n",
		S, readVmHWM(), float64(readVmHWM())/1048576.0, ms.HeapAlloc, float64(ms.HeapAlloc)/1048576.0)
	runtime.KeepAlive(work)
}

func runRSSChunk(c int) {
	payload := make([]byte, transfer.PayloadBytes)
	for i := range payload {
		payload[i] = byte(i * 3)
	}
	out, st, _, err := transfer.RunLoopback(9, payload, c, nil, 8)
	if err != nil {
		fmt.Println("RSS_PROBE_ERROR:", err)
		os.Exit(1)
	}
	runtime.KeepAlive(out)
	runtime.KeepAlive(payload)
	runtime.GC()
	runtime.GC()
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	hwm := readVmHWM()
	fmt.Printf("RSS_PROBE tag=chunk C=%d (%s) N=%d complete=%v meter_peak=%d vmhwm=%d (%.2f MiB) heap_alloc=%d (%.2f MiB)\n",
		c, mib(uint64(c)), st.FirstSweepFrames, st.Complete, st.MeterPeak,
		hwm, float64(hwm)/1048576.0, ms.HeapAlloc, float64(ms.HeapAlloc)/1048576.0)
	runtime.KeepAlive(out)
}

func readVmHWM() uint64 {
	data, err := os.ReadFile("/proc/self/status")
	if err != nil {
		return 0
	}
	for _, line := range strings.Split(string(data), "\n") {
		if strings.HasPrefix(line, "VmHWM:") {
			fields := strings.Fields(line)
			if len(fields) >= 2 {
				v, err := strconv.ParseUint(fields[1], 10, 64) // 单位 kB
				if err == nil {
					return v * 1024
				}
			}
		}
	}
	return 0
}

// bytesEqual 避免在 main 里再引 bytes 之外的别名问题（直接用 bytes 包）。
func bytesEqual(a, b []byte) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
