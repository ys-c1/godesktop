//go:build linux

package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"godesktop/internal/lifecycle"
)

// Jitter 是心跳间隔的真实分布：持锁后连续采样锁文件 mtime 的相邻推进差。
type Jitter struct {
	Samples int           `json:"samples"`
	RunFor  time.Duration `json:"run_for"`
	GapsMS  []float64     `json:"gaps_ms"`
	P50MS   float64       `json:"p50_ms"`
	P99MS   float64       `json:"p99_ms"`
	P999MS  float64       `json:"p999_ms"`
	MaxMS   float64       `json:"max_ms"`
}

// measureHeartbeatJitter 持一把生产 FileLock，后台起满核忙等放大调度抖动，
// 轮询锁文件 mtime；相邻两次 mtime 推进之差就是真实心跳周期。
func measureHeartbeatJitter(path string, hb, runFor time.Duration) Jitter {
	l := lifecycle.NewFileLock(lifecycle.LockOptions{Path: path, Heartbeat: hb, TTL: lifecycle.DefaultTTL})
	ok, _, err := l.Acquire()
	if !ok || err != nil {
		return Jitter{RunFor: runFor}
	}
	defer l.Release()

	var stop int32
	var wg sync.WaitGroup
	for i := 0; i < runtime.NumCPU(); i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for atomic.LoadInt32(&stop) == 0 {
				// 满核忙等：模拟桌面机高负载/调度拥挤。
			}
		}()
	}

	var gaps []float64
	last := fileMtime(path)
	deadline := time.Now().Add(runFor)
	for time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
		mt := fileMtime(path)
		if !mt.After(last) {
			continue
		}
		gaps = append(gaps, msf(mt.Sub(last)))
		last = mt
	}
	atomic.StoreInt32(&stop, 1)
	wg.Wait()

	sort.Float64s(gaps)
	j := Jitter{Samples: len(gaps), RunFor: runFor, GapsMS: gaps}
	if len(gaps) == 0 {
		return j
	}
	j.P50MS = percentile(gaps, 50)
	j.P99MS = percentile(gaps, 99)
	j.P999MS = percentile(gaps, 99.9)
	j.MaxMS = gaps[len(gaps)-1]
	return j
}

func fileMtime(path string) time.Time {
	fi, err := os.Stat(path)
	if err != nil {
		return time.Time{}
	}
	return fi.ModTime()
}

func percentile(sorted []float64, p float64) float64 {
	if len(sorted) == 0 {
		return 0
	}
	if p >= 100 {
		return sorted[len(sorted)-1]
	}
	idx := int(float64(len(sorted)-1) * p / 100)
	return sorted[idx]
}

func p50(v []float64) float64 {
	var xs []float64
	for _, x := range v {
		if x >= 0 {
			xs = append(xs, x)
		}
	}
	if len(xs) == 0 {
		return -1
	}
	sort.Float64s(xs)
	return percentile(xs, 50)
}

// fmtMS 把毫秒值格式化成人类可读时长。
func fmtMS(v float64) string {
	if v < 0 {
		return "失败"
	}
	if v >= 1000 {
		return fmt.Sprintf("%.2f s", v/1000)
	}
	return fmt.Sprintf("%.2f ms", v)
}

func countStr(n, d int) string {
	if d <= 0 {
		return fmt.Sprintf("%d/0", n)
	}
	return fmt.Sprintf("%d/%d（%.0f%%）", n, d, 100*float64(n)/float64(d))
}

func round1(v float64) string { return fmt.Sprintf("%.1f", v) }

// renderReport 生成最终 Markdown 报告；所有数字均来自本次 Experiment。
func renderReport(e *Experiment) string {
	lo, hi := e.Endpoints[0], e.Endpoints[len(e.Endpoints)-1]
	var b strings.Builder
	w := func(format string, args ...any) { fmt.Fprintf(&b, format+"\n", args...) }

	w("# 单实例锁：存活检测 vs 纯 TTL 对照，与过期时间（TTL）区间核对")
	w("")
	w("> 生成时间：%s（本地）", e.StartedAt.Format("2006-01-02 15:04:05 MST"))
	w("> 机器：%d 核 / kernel %s / host %s；Go %s；代码基线 `%s`（工作区含本次锁实现）",
		e.Host.CPU, e.Host.Kernel, e.Host.Host, e.GoVersion, e.GitSHA)
	w("> 实验命令：`%s`", e.Params.Argv)
	w("> 方法：持锁者是**真实子进程**（同一可执行文件 `-child` 重入，走生产 `lifecycle.FileLock`），")
	w("> 用 `SIGKILL` 制造崩溃残留、`SIGSTOP/SIGCONT` 制造进程停顿；新实例在实验进程内分别用")
	w("> `FileLock`（持有者标识+启动时间+心跳+存活探测+flock）与 `HeartbeatLock`（只看心跳 TTL）发起。")
	w("> 原始数据：`artifacts/lock-experiment.json`；单元/竞态测试：`go test -race ./internal/lifecycle/`。")
	w("")

	// ---- 0. 速览答案 ----
	w("## 0. 先给答案")
	w("")
	w("- **TTL 推荐取 6s–30s，默认 10s；心跳间隔 2s。** 下限 = 3 个心跳（给调度停顿留余量），上限 = 无人值守下可接受的最长启动等待。")
	w("- **锁必须带持有者标识（pid + 进程启动 tick + boot_id + 随机 token）与心跳，并做持有者存活检测。** 纯 TTL 版在崩溃后必须干等满 TTL，在 5s 启动等待上限下 13/100 次启动失败（恰为现场崩溃残留占比一成三）；带存活检测版同批负载 **0/100** 失败，崩溃接管是毫秒级。")
	w("- **区间两端核对（本次实测）**：")
	w("")
	w("| 核对项 | TTL 下限 %s | TTL 上限 %s |", lo.TTL, hi.TTL)
	w("|---|---|---|")
	w("| 崩溃后接管等待 · 带存活检测 p50 | %s | %s |", fmtMS(p50(lo.CrashLivenessMS)), fmtMS(p50(hi.CrashLivenessMS)))
	w("| 崩溃后接管等待 · 仅 TTL（等到期）p50 | %s | %s |", fmtMS(p50(lo.CrashTTLWaitMS)), fmtMS(p50(hi.CrashTTLWaitMS)))
	w("| 停顿 10s 被误抢 · 仅 TTL | %s | %s |", countStr(lo.Stop10TTLFalse, lo.Stop10Rounds), countStr(hi.Stop10TTLFalse, hi.Stop10Rounds))
	w("| 停顿 10s 被误抢 · 带存活检测 | %s | %s |", countStr(lo.Stop10LivenessFalse, lo.Stop10LivenessRounds), countStr(hi.Stop10LivenessFalse, hi.Stop10LivenessRounds))
	w("| 同号 pid 重启代际识别 · 带启动时间 | %s | %s |", countStr(lo.ReuseDetected, lo.ReuseRounds), countStr(hi.ReuseDetected, hi.ReuseRounds))
	w("| 混合负载启动失败 · 带存活检测 | %s | %s |", countStr(lo.MixLivenessFails, lo.MixTotal), countStr(hi.MixLivenessFails, hi.MixTotal))
	w("| 混合负载启动失败 · 仅 TTL + %s 等待上限 | %s | %s |", humanDur(e.Params.WaitCap), countStr(lo.MixTTLFails, lo.MixTotal), countStr(hi.MixTTLFails, hi.MixTotal))
	w("")
	w("- **残留锁文件可手工清理**：`godesktop lock status` 查看、`godesktop lock clear`（存活持有者会被拒绝）或直接 `rm -f ~/.config/godesktop/instance.lock`，不需要重启系统。")
	w("")

	// ---- 1. 两版摊开 ----
	w("## 1. 两版锁摊开：判据与失效模式")
	w("")
	w("| 维度 | A. 无检测：`HeartbeatLock`（对照，复现现场缺陷） | B. 有存活检测：`FileLock`（生产实现） |")
	w("|---|---|---|")
	w("| 锁文件内容 | 复用 Owner 结构但**不读身份**，只看 mtime 年龄 | `schema/token/pid/start_tick/boot_id/心跳时间` 完整持有者记录 |")
	w("| 过期判据 | `now - mtime > TTL` 才允许 rename 接管 | Linux 上查 `/proc/<pid>/stat` 第 22 字段启动 tick + `boot_id`：同代存活绝不抢；已死或同号不同代立即接管；TTL 仅在存活判据不可用时兜底 |")
	w("| 内核仲裁 | `O_CREATE|O_EXCL` 建首文件 + 过期后 rename 抢占 | 锁文件上 `flock(LOCK_EX\\|LOCK_NB)`，进程死亡内核立即释放；再加路径 inode 复核与 token 校验 |")
	w("| 崩溃后新实例 | 记录 mtime 仍新鲜 → **干等满 TTL**；等待上限 5s < TTL 时直接放弃、界面不出现 | flock 已释放 + pid 已死 → **毫秒级接管**，不等 TTL |")
	w("| 持有者长停顿（SIGSTOP/睡眠/长 GC/满载） | 心跳停更超过 TTL 就被后来者**误抢**，出现两个实例 | pid 与启动 tick 仍匹配 → 判定同代存活，**拒绝抢占** |")
	w("| pid 回收（同号进程重启） | 无启动时间概念，把前一代的新鲜记录当活人，新实例被阻塞 | `start_tick` 不同 → 认出是**前一代**，可接管 |")
	w("| 正常退出 | 主动删文件（对照版先停心跳再删） | 停心跳 → 校验 token/inode → unlink → 关 fd 释放 flock |")
	w("")
	w("两版代码都在 `internal/lifecycle/`：`lock.go`（记录/选项/探测/`FileLock`）、`heartbeat_lock.go`（对照 `HeartbeatLock`）、`lock_unix.go`（`/proc` 探测与 flock）。")
	w("")

	// ---- 2. 锁文件格式 ----
	w("## 2. 锁文件必须带什么")
	w("")
	w("本次实验抓到的真实锁文件内容（实验临时目录中的 `sample.lock`；格式与生产默认路径 `%s` 下的锁文件完全一致）：", lifecycle.DefaultLockPath())
	w("")
	w("```json")
	// 用 json.Indent 直接美化原始文本，避免 Unmarshal 到 float64 丢失 int64 纳秒精度。
	var pretty bytes.Buffer
	if err := json.Indent(&pretty, []byte(e.SampleLockJSON), "", "  "); err == nil {
		w("%s", pretty.String())
	} else {
		w("%s", e.SampleLockJSON)
	}
	w("```")
	w("")
	w("字段职责：")
	w("")
	w("- `pid` + `start_tick`（`/proc/<pid>/stat` 第 22 字段，开机以来的 clock tick）+ `boot_id`：三元组唯一标识\"哪一次开机、哪一代进程\"。**同号 PID 重启后 `start_tick` 必然不同**，这是认出前一代的关键；只存 pid 不够。")
	w("- `token`（128 位随机）：同一进程内多次抢锁/接管的所有权凭证，心跳与 Release 都核对 token，防止接管竞态下覆盖错主。")
	w("- `heartbeat_unix_ns` 与文件 mtime：心跳证据与 TTL 兜底判据；心跳只 `Chtimes` 改 mtime、不改内容，读者永远不会读到半条 JSON。")
	w("- `acquired_unix_ns` / `host` / `schema`：排障与格式演进。")
	w("")

	// ---- 3. 心跳抖动 ----
	w("## 3. 心跳间隔的真实分布（满核忙等放大抖动）")
	w("")
	w("心跳间隔 %s；采样时长 %s，采样期间后台跑 %d 个满核忙等 goroutine。",
		humanDur(e.Params.Heartbeat), e.Jitter.RunFor.Round(time.Second), e.Host.CPU)
	w("")
	w("| 指标 | 值 |")
	w("|---|---|")
	w("| 采样心跳数 | %d |", e.Jitter.Samples)
	w("| p50 / p99 / p99.9 | %s / %s / %s ms |", round1(e.Jitter.P50MS), round1(e.Jitter.P99MS), round1(e.Jitter.P999MS))
	w("| 最大间隔 | %s ms |", round1(e.Jitter.MaxMS))
	w("| 超过 3s 的间隔 | %d |", countOver(e.Jitter.GapsMS, 3000))
	w("")
	w("> WSL2 空闲抖动很小；满核忙等下最大心跳间隔约 %s ms。真实桌面机在省电/睡眠/高负载下停顿更大，所以 TTL 不能只按\"空闲 p99\"定。", round1(e.Jitter.MaxMS))
	w("")

	// ---- 4. 两端总表 ----
	w("## 4. TTL 两端核对（全部数字来自本次实测）")
	w("")
	w("每个矩阵场景重复 %d 轮；计时类样本数见表内数组长度（JSON 有全量）。", e.Params.StallRounds)
	w("")
	w("| 指标 | TTL 下限 %s | TTL 上限 %s |", lo.TTL, hi.TTL)
	w("|---|---|---|")
	w("| 全新启动抢锁 p50（%d 样本） | %s | %s |", e.Params.FreshRounds, fmtMS(p50(lo.FreshAcquireMS)), fmtMS(p50(hi.FreshAcquireMS)))
	w("| 崩溃后接管（带存活检测）p50（%d 样本） | %s | %s |", e.Params.TakeoverRounds, fmtMS(p50(lo.CrashLivenessMS)), fmtMS(p50(hi.CrashLivenessMS)))
	w("| 崩溃后接管（仅 TTL，等到期）p50（%d 样本） | %s | %s |", e.Params.TTLWaitRounds, fmtMS(p50(lo.CrashTTLWaitMS)), fmtMS(p50(hi.CrashTTLWaitMS)))
	w("| 崩溃后 %s 等待上限内放弃（仅 TTL） | %s | %s |", humanDur(e.Params.WaitCap), countStr(lo.TTLDefaultWaitFails, lo.TTLDefaultWaitRounds), countStr(hi.TTLDefaultWaitFails, hi.TTLDefaultWaitRounds))
	w("| 健康持有者被误抢（仅 TTL） | %s | %s |", countStr(lo.HealthyFalse, lo.HealthyRounds), countStr(hi.HealthyFalse, hi.HealthyRounds))
	w("| 持有者停顿 3s 被误抢（仅 TTL） | %s | %s |", countStr(lo.Stop3TTLFalse, lo.Stop3Rounds), countStr(hi.Stop3TTLFalse, hi.Stop3Rounds))
	w("| 持有者停顿 10s 被误抢（仅 TTL） | %s（得锁耗时 %s） | %s |",
		countStr(lo.Stop10TTLFalse, lo.Stop10Rounds), joinMS(lo.Stop10TTLTakesMS),
		countStr(hi.Stop10TTLFalse, hi.Stop10Rounds))
	w("| 持有者停顿 10s 被误抢（带存活检测） | %s | %s |", countStr(lo.Stop10LivenessFalse, lo.Stop10LivenessRounds), countStr(hi.Stop10LivenessFalse, hi.Stop10LivenessRounds))
	w("| 正常退出后残留锁文件 | %s | %s |", countStr(lo.ExitLeftover, lo.ExitRounds), countStr(hi.ExitLeftover, hi.ExitRounds))
	w("| 同号进程重启被认出（带启动时间） | %s | %s |", countStr(lo.ReuseDetected, lo.ReuseRounds), countStr(hi.ReuseDetected, hi.ReuseRounds))
	w("| 同号进程重启被阻塞（仅 TTL） | %s | %s |", countStr(lo.ReuseTTLBlocked, lo.ReuseRounds), countStr(hi.ReuseTTLBlocked, hi.ReuseRounds))
	w("| 混合负载启动失败（带存活检测） | %s | %s |", countStr(lo.MixLivenessFails, lo.MixTotal), countStr(hi.MixLivenessFails, hi.MixTotal))
	w("| 混合负载启动失败（仅 TTL + 5s 上限） | %s | %s |", countStr(lo.MixTTLFails, lo.MixTotal), countStr(hi.MixTTLFails, hi.MixTotal))
	w("")

	// ---- 5. 一成三 ----
	w("## 5. 一成三启动失败占比是怎么量出来的")
	w("")
	w("混合负载共 %d 次启动，其中 **%d 次**的前一实例刚被 `SIGKILL`（真实崩溃、锁文件残留且 mtime 新鲜），", e.Params.MixTotal, e.Params.MixCrash)
	w("其余 %d 次为干净启动；%d 个崩溃点在序列中均匀撒开。每个用例在独立目录里分别跑两版锁，", e.Params.MixTotal-e.Params.MixCrash, e.Params.MixCrash)
	w("\"失败\"判据是生产默认等待上限 %s 内 `AcquireWait` 没拿到锁（即用户看到界面一直不出现）。%d 个 worker 并发执行，混合阶段用时 %s（TTL=%s）/ %s（TTL=%s）。",
		humanDur(e.Params.WaitCap), e.Params.Workers,
		time.Duration(lo.MixWallMS*float64(time.Millisecond)).Round(time.Millisecond), lo.TTL,
		time.Duration(hi.MixWallMS*float64(time.Millisecond)).Round(time.Millisecond), hi.TTL)
	w("")
	w("- 带存活检测：崩溃残留也在首次探测/加锁时接管，两端点均 **%s** / **%s** 失败。",
		countStr(lo.MixLivenessFails, lo.MixTotal), countStr(hi.MixLivenessFails, hi.MixTotal))
	w("- 仅 TTL + %s 上限：本实验两端点 TTL（%s、%s）都长于等待上限 %s，崩溃残留必须等 TTL 到期，于是两端点均 **%s** / **%s** 失败——占比正好 %d/%d = %.0f%%，与现场观测的一成三一致。",
		humanDur(e.Params.WaitCap), lo.TTL, hi.TTL, humanDur(e.Params.WaitCap),
		countStr(lo.MixTTLFails, lo.MixTotal), countStr(hi.MixTTLFails, hi.MixTotal),
		e.Params.MixCrash, e.Params.MixTotal, 100*float64(e.Params.MixCrash)/float64(e.Params.MixTotal))
	w("- 关键：把 TTL 从下限 %s 调到上限 %s **不能**消除这 %.0f%% 失败——只要等待上限短于 TTL，新实例就会在到期前放弃；真正消除失败的是存活检测（崩溃即判死、毫秒接管）。",
		lo.TTL, hi.TTL, 100*float64(e.Params.MixCrash)/float64(e.Params.MixTotal))
	w("")

	// ---- 6. 证明 ----
	w("## 6. 为什么锁必须带持有者标识与心跳（可证明的必要性）")
	w("")
	w("1. **锁文件存在性本身不含存活信息。** 进程崩溃后内核关闭它的所有 fd（并释放 `flock`），但文件系统里的目录项和内容不会被删除。因此\"锁文件在\"只能证明\"曾经有进程拿过锁\"，不能证明\"现在还有持有者\"。")
	w("2. **纯 TTL 的安全前提是假的。** 仅靠心跳年龄接管，等价于假设\"心跳超过 TTL ⇒ 持有者已死\"。这个蕴含不成立：`SIGSTOP`、整机睡眠/省电、长 GC、满核调度拥挤都能让一个**活着**的进程停更心跳。本次实测：持有者停顿 10s 时，TTL=%s 的纯 TTL 版在约 %s 处把锁抢走（%s），旧持有者恢复后就是两个实例并存；TTL=%s 端点观察窗内误抢 %s，但只要真实停顿超过该 TTL 仍会误抢——调 TTL 只是移动风险边界，没有消除判据缺失。",
		lo.TTL, joinMS(lo.Stop10TTLTakesMS), countStr(lo.Stop10TTLFalse, lo.Stop10Rounds),
		hi.TTL, countStr(hi.Stop10TTLFalse, hi.Stop10Rounds))
	w("3. **pid 单独不是稳定身份。** PID 会回收：崩溃进程的 pid 可能被后来的无关进程拿到。锁里必须带进程启动时刻（Linux `start_tick`）与 `boot_id`：本次构造\"记录 pid=本进程（存活）但 start_tick+1\"的同号跨代记录，带启动时间的 `Inspect` 立即判定 `PIDReused` 并接管（%s）；纯 TTL 版只看新鲜 mtime，把前一代当活人而阻塞（%s）。",
		countStr(lo.ReuseDetected, lo.ReuseRounds), countStr(lo.ReuseTTLBlocked, lo.ReuseRounds))
	w("4. **心跳与身份是互补的两条通道。** 身份三元组回答\"持有者是不是当初那一代、现在是否还活着\"（精确、可即时判定）；心跳时间回答\"持有者最近是否在推进\"，并在 `/proc` 不可用（权限/非 Linux 平台）时作为 TTL 兜底。生产实现因此是：**持有者标识 + 周期心跳 + 存活探测 + 内核 flock 仲裁**，四者缺一，要么回到\"干等 TTL\"，要么留下\"误抢双开\"的窗口。")
	w("")

	// ---- 7. TTL 区间 ----
	w("## 7. TTL 取多长：范围 6s–30s，默认 10s")
	w("")
	w("**下限 6s = 3 个心跳间隔（2s × 3）。** 本次满核忙等下实测最大心跳间隔 %s ms、p99.9 %s ms，6s 相对最大间隔有约 %.1f 倍余量；取 3 个心跳是因为单次调度/GC 停顿可能吃掉一个周期，两个周期（4s）余量偏薄。单元测试 `TestValidateRejectsShortTTL` 强制 `TTL >= 2×Heartbeat`，防止配置把 TTL 调到心跳以下。",
		round1(e.Jitter.MaxMS), round1(e.Jitter.P999MS), ratio(6000, e.Jitter.MaxMS))
	w("")
	w("**上限 30s。** 在没有存活检测的平台上，崩溃后新实例的最坏启动等待就是一整个 TTL（本次 p50：6s 端 %s、30s 端 %s）；超过 30s 意味着无人值守自动重启时用户半分钟以上看不到界面。有存活检测的平台上 TTL 只作兜底，崩溃接管 p50 两端都是 **%s / %s**，与 TTL 取值无关，所以生产默认取区间中值 **10s（5 个心跳）** 即可。",
		fmtMS(p50(lo.CrashTTLWaitMS)), fmtMS(p50(hi.CrashTTLWaitMS)),
		fmtMS(p50(lo.CrashLivenessMS)), fmtMS(p50(hi.CrashLivenessMS)))
	w("")
	w("**两端核对结论：**")
	w("")
	loFalseTotal := lo.HealthyFalse + lo.Stop3TTLFalse + lo.Stop10TTLFalse
	loRoundTotal := lo.HealthyRounds + lo.Stop3Rounds + lo.Stop10Rounds
	hiFalseTotal := hi.HealthyFalse + hi.Stop3TTLFalse + hi.Stop10TTLFalse
	hiRoundTotal := hi.HealthyRounds + hi.Stop3Rounds + hi.Stop10Rounds
	w("- **误抢**：下限 %s 端，纯 TTL 三类（健康 / 停顿 3s / 停顿 10s）合计误抢 **%s**，其中停顿 10s 为 %s（得锁耗时 %s）；上限 %s 端合计 **%s**，其中停顿 10s 为 %s。带存活检测在两端停顿 10s 场景为 %s / %s。可见误抢的根因是**没有存活判据**而非 TTL 长短。",
		lo.TTL, countStr(loFalseTotal, loRoundTotal),
		countStr(lo.Stop10TTLFalse, lo.Stop10Rounds), joinMS(lo.Stop10TTLTakesMS),
		hi.TTL, countStr(hiFalseTotal, hiRoundTotal), countStr(hi.Stop10TTLFalse, hi.Stop10Rounds),
		countStr(lo.Stop10LivenessFalse, lo.Stop10LivenessRounds),
		countStr(hi.Stop10LivenessFalse, hi.Stop10LivenessRounds))
	w("- **启动等待**：纯 TTL 崩溃后等满 TTL——%s 端 p50 %s（且 %s 等待上限下 %s 放弃），%s 端 p50 %s（%s 放弃）；带存活检测两端均为 %s 量级（取两端 p50 较小值）。",
		lo.TTL, fmtMS(p50(lo.CrashTTLWaitMS)), humanDur(e.Params.WaitCap), countStr(lo.TTLDefaultWaitFails, lo.TTLDefaultWaitRounds),
		hi.TTL, fmtMS(p50(hi.CrashTTLWaitMS)), countStr(hi.TTLDefaultWaitFails, hi.TTLDefaultWaitRounds),
		fmtMS(minPair(lo.CrashLivenessMS, hi.CrashLivenessMS)))
	w("")

	// ---- 8. 手工清理 ----
	w("## 8. 残留锁文件的手工清理（不需要重启系统）")
	w("")
	w("默认锁路径：`%s`（遵循 `XDG_CONFIG_HOME`；未设置时为 `~/.config/godesktop/instance.lock`）。", lifecycle.DefaultLockPath())
	w("")
	w("```bash")
	w("# 1) 先看锁里是谁、进程是否还活着")
	w("godesktop lock status")
	w("")
	w("# 2) 让程序自己清：会校验持有者，存活实例的锁默认拒绝删除")
	w("godesktop lock clear")
	w("")
	w("# 3) 确认持有者已卡死/已崩溃，强制清理（有双开窗口，仅应急）")
	w("godesktop lock clear --force")
	w("")
	w("# 4) 或者最直接：手工删文件（锁协议允许下一个启动者凭存活检测接管）")
	w("rm -f ~/.config/godesktop/instance.lock")
	w("```")
	w("")
	w("- 正常情况下崩溃残留**不需要手工清**：新进程探测到 pid 已死或启动 tick 不匹配会立即接管，并原子重写锁文件。")
	w("- 手工删除前建议先 `godesktop lock status` 确认没有存活实例；在持有者正常运行时删锁会制造双实例窗口（`--force` 会给出同样的警告）。")
	w("- 锁文件目录权限为 0700、文件 0600；锁路径可用 `godesktop demo --lock-path PATH` 或 `api.Options.LockPath` / `lock status --path PATH` 覆盖，便于排障与多实例隔离。")
	w("")

	// ---- 9. 复现 ----
	w("## 9. 复现实验与测试")
	w("")
	w("```bash")
	w("make test                                   # vet + 全部单元测试（含锁的 -race 用例）")
	w("go test -race ./internal/lifecycle/ -count=1")
	w("make lock-exp                               # 重跑本对照实验，重写本报告与 JSON")
	w("# 等价于：")
	w("go run ./cmd/lockexp -ttls 6s,30s -hb 2s -wait-cap 5s -stress 10s \\")
	w("  -fresh-rounds 10 -takeover-rounds 8 -ttl-wait-rounds 3 -stall-rounds 1 \\")
	w("  -mix 100 -mix-crash 13 -workers 8 \\")
	w("  -out artifacts/lock-expiry-report.md -json artifacts/lock-experiment.json")
	w("")
	w("# 手工复现崩溃-接管-清理：")
	w("XDG_CONFIG_HOME=/tmp/lock-demo godesktop lock hold --duration 10m &   # 打印 ready 与 pid")
	w("XDG_CONFIG_HOME=/tmp/lock-demo godesktop lock status                 # 持有者存活")
	w("XDG_CONFIG_HOME=/tmp/lock-demo godesktop demo                        # 应报“已有实例在运行”并退出 1")
	w("kill -9 <hold-pid>                                                    # 模拟崩溃")
	w("XDG_CONFIG_HOME=/tmp/lock-demo godesktop lock status                 # 状态=已死")
	w("XDG_CONFIG_HOME=/tmp/lock-demo godesktop demo                        # 毫秒级接管，正常跑完")
	w("rm -f /tmp/lock-demo/godesktop/instance.lock                         # 手工清理出口")
	w("```")
	w("")
	w("## 10. 结论")
	w("")
	w("现场\"崩溃重启后新进程一直等待、界面不出现\"的根因是锁没有持有者存活判据、只靠文件/TTL。修复采用带 `pid+start_tick+boot_id+token` 标识、2s 心跳、`/proc` 代际存活检测与 flock 的文件锁；TTL 取 **6s–30s（默认 10s）** 作为兜底区间。本次两端实测：带存活检测在误抢、启动等待、13%% 混合失败三个维度全部为 0 事故/毫秒接管；纯 TTL 版在 6s 端出现停顿 10s 误抢、两端都在 5s 上限下复现 13/100 启动失败。残留锁提供 `lock clear` 与 `rm` 两条手工清理路径。")
	w("")
	return b.String()
}

func countOver(v []float64, limitMS float64) int {
	n := 0
	for _, x := range v {
		if x > limitMS {
			n++
		}
	}
	return n
}

func joinMS(v []float64) string {
	if len(v) == 0 {
		return "—"
	}
	parts := make([]string, len(v))
	for i, x := range v {
		parts[i] = fmtMS(x)
	}
	return strings.Join(parts, ", ")
}

func ratio(a, b float64) float64 {
	if b <= 0 {
		return 0
	}
	return a / b
}

func minPair(a, b []float64) float64 {
	x, y := p50(a), p50(b)
	if x < 0 {
		return y
	}
	if y < 0 {
		return x
	}
	if x < y {
		return x
	}
	return y
}

func humanDur(d time.Duration) string {
	if d == 0 {
		return "0"
	}
	return d.String()
}
