//go:build linux

// Command lockexp 把"带持有者存活检测"与"只靠心跳 TTL、无检测"两版单实例锁摊开对照。
//
// 每个场景都起真实子进程：子进程用生产路径 lifecycle.FileLock 真的持锁，
// 再按场景被 SIGKILL（崩溃）、SIGSTOP（停顿）或正常退出；父进程在同一进程内
// 分别用 FileLock（有检测）与 HeartbeatLock（仅 TTL）发起新实例并计时/计数。
// 所有结论来自真实 flock、/proc 与信号，不是模型拟合。
//
//	go run ./cmd/lockexp -out artifacts/lock-expiry-report.md \
//	    -json artifacts/lock-experiment.json
//
// 持锁子进程由同一可执行文件以 -child 重入。
package main

import (
	"bufio"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"godesktop/internal/lifecycle"
)

// 实验默认参数：心跳 2s（生产默认），核对 TTL 区间两端 6s/30s，等待上限 5s。
const (
	defaultHB         = 2 * time.Second
	defaultWaitCap    = 5 * time.Second
	defaultStress     = 10 * time.Second
	defaultMixTotal   = 100
	defaultMixCrash   = 13 // 现场崩溃残留占比一成三
	defaultWorkers    = 8
	readyTimeout      = 5 * time.Second
	probePollInterval = 50 * time.Millisecond
	ttlPollRetry      = 100 * time.Millisecond // 与 LockOptions.withDefaults 的 Retry 一致
)

func main() {
	fs := flag.NewFlagSet("lockexp", flag.ExitOnError)
	ttlList := fs.String("ttls", "6s,30s", "要核对的 TTL 端点（逗号分隔）")
	hb := fs.Duration("hb", defaultHB, "心跳间隔")
	waitCap := fs.Duration("wait-cap", defaultWaitCap, "生产默认启动等待上限")
	stress := fs.Duration("stress", defaultStress, "心跳抖动满核采样时长")
	freshRounds := fs.Int("fresh-rounds", 10, "全新启动抢锁采样次数")
	takeoverRounds := fs.Int("takeover-rounds", 8, "崩溃后有检测接管采样次数")
	ttlWaitRounds := fs.Int("ttl-wait-rounds", 3, "崩溃后仅 TTL 等到期的采样次数（每个端点）")
	defaultWaitRounds := fs.Int("default-wait-rounds", 1, "仅 TTL + 等待上限放弃启动的轮数")
	stallRounds := fs.Int("stall-rounds", 1, "停顿/健康误抢场景轮数（每个场景）")
	mixTotal := fs.Int("mix", defaultMixTotal, "混合负载启动总数")
	mixCrash := fs.Int("mix-crash", defaultMixCrash, "混合负载中崩溃残留的数量")
	workers := fs.Int("workers", defaultWorkers, "混合负载并发 worker 数")
	out := fs.String("out", "", "Markdown 报告输出路径")
	jsonOut := fs.String("json", "", "原始结果 JSON 输出路径")
	fromJSON := fs.String("from-json", "", "从已有原始 JSON 重新渲染 Markdown（不重跑实验）")
	keepDir := fs.Bool("keep-dir", false, "保留临时锁目录（调试）")

	// 内部子进程参数。
	child := fs.Bool("child", false, "内部：持锁子进程模式")
	cPath := fs.String("child-path", "", "内部：锁路径")
	cMode := fs.String("child-mode", "hold", "内部：hold|exit")
	cHold := fs.Duration("child-hold", 0, "内部：持锁时长（exit 模式用）")
	cHB := fs.Duration("child-hb", defaultHB, "内部：子进程心跳间隔")

	_ = fs.Parse(os.Args[1:])
	if *child {
		runChild(*cMode, *cPath, *cHold, *cHB)
		return
	}
	// 仅渲染模式：用已保存的原始 JSON 重新生成报告（调整文案/模板后无需重跑几分钟实验）。
	if *fromJSON != "" {
		data, err := os.ReadFile(*fromJSON)
		if err != nil {
			fatal(err)
		}
		var exp Experiment
		if err := json.Unmarshal(data, &exp); err != nil {
			fatal(err)
		}
		// Params 的 Duration 字段标了 json:"-"（JSON 里只有 *_ms），
		// 重新渲染前由毫秒值还原，否则报告里的心跳/等待上限会显示成 0。
		exp.Params.Heartbeat = time.Duration(exp.Params.HeartbeatMS * float64(time.Millisecond))
		exp.Params.WaitCap = time.Duration(exp.Params.WaitCapMS * float64(time.Millisecond))
		md := renderReport(&exp)
		target := *out
		if target == "" {
			target = "artifacts/lock-expiry-report.md"
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			fatal(err)
		}
		if err := os.WriteFile(target, []byte(md), 0o644); err != nil {
			fatal(err)
		}
		fmt.Printf("已从 %s 重新渲染报告 -> %s\n", *fromJSON, target)
		return
	}
	if runtime.GOOS != "linux" {
		fmt.Fprintln(os.Stderr, "lockexp 的存活检测依赖 /proc，仅支持 Linux")
		os.Exit(1)
	}

	ttls, err := parseDurationList(*ttlList)
	if err != nil {
		fmt.Fprintln(os.Stderr, "ttls 参数错误：", err)
		os.Exit(2)
	}
	if *mixCrash > *mixTotal {
		fmt.Fprintln(os.Stderr, "mix-crash 不能大于 mix")
		os.Exit(2)
	}

	dir, err := os.MkdirTemp("", "lockexp-")
	if err != nil {
		fatal(err)
	}
	if !*keepDir {
		defer os.RemoveAll(dir)
	} else {
		fmt.Fprintln(os.Stderr, "保留临时目录：", dir)
	}

	p := Params{
		Argv:              "lockexp " + strings.Join(os.Args[1:], " "),
		TTLStrings:        strings.Split(*ttlList, ","),
		Heartbeat:         *hb,
		HeartbeatMS:       float64(*hb / time.Millisecond),
		WaitCap:           *waitCap,
		WaitCapMS:         float64(*waitCap / time.Millisecond),
		Stress:            *stress,
		StressSeconds:     stress.Seconds(),
		FreshRounds:       *freshRounds,
		TakeoverRounds:    *takeoverRounds,
		TTLWaitRounds:     *ttlWaitRounds,
		DefaultWaitRounds: *defaultWaitRounds,
		StallRounds:       *stallRounds,
		MixTotal:          *mixTotal,
		MixCrash:          *mixCrash,
		Workers:           *workers,
	}
	r := &Runner{dir: dir, p: p, t0: time.Now()}

	exp := &Experiment{
		Schema:    1,
		StartedAt: r.t0,
		Host:      hostFacts(),
		GoVersion: runtime.Version(),
		GitSHA:    gitSHA(),
		Params:    p,
	}
	r.progressf("采集锁文件样例与心跳抖动（%s 满核采样）", *stress)
	exp.SampleLockJSON = r.captureSample()
	exp.Jitter = measureHeartbeatJitter(filepath.Join(dir, "jitter.lock"), *hb, *stress)

	for _, ttl := range ttls {
		r.progressf("==== TTL 端点 %s ====", ttl)
		exp.Endpoints = append(exp.Endpoints, r.runEndpoint(ttl))
	}
	exp.FinishedAt = time.Now()

	md := renderReport(exp)
	if *out != "" {
		if err := os.MkdirAll(filepath.Dir(*out), 0o755); err != nil {
			fatal(err)
		}
		if err := os.WriteFile(*out, []byte(md), 0o644); err != nil {
			fatal(err)
		}
		r.progressf("报告已写入 %s", *out)
	}
	if *jsonOut != "" {
		if err := os.MkdirAll(filepath.Dir(*jsonOut), 0o755); err != nil {
			fatal(err)
		}
		data, err := json.MarshalIndent(exp, "", "  ")
		if err != nil {
			fatal(err)
		}
		if err := os.WriteFile(*jsonOut, data, 0o644); err != nil {
			fatal(err)
		}
		r.progressf("原始数据已写入 %s", *jsonOut)
	}
	fmt.Printf("lockexp 完成：%d 个 TTL 端点，用时 %s；混合负载 %d 次（崩溃残留 %d）\n",
		len(exp.Endpoints), time.Since(r.t0).Round(time.Millisecond), *mixTotal, *mixCrash)
	for _, e := range exp.Endpoints {
		fmt.Printf("  TTL=%-4s 有检测接管 p50=%-10s 仅TTL等待 p50=%-10s 混合失败 有检测=%d/%d 仅TTL=%d/%d\n",
			e.TTL, fmtMS(p50(e.CrashLivenessMS)), fmtMS(p50(e.CrashTTLWaitMS)),
			e.MixLivenessFails, e.MixTotal, e.MixTTLFails, e.MixTotal)
	}
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "lockexp:", err)
	os.Exit(1)
}

func parseDurationList(s string) ([]time.Duration, error) {
	var out []time.Duration
	for _, part := range strings.Split(s, ",") {
		d, err := time.ParseDuration(strings.TrimSpace(part))
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, nil
}

// runChild 是锁exp 自举的持锁子进程：真实持有生产 FileLock，直到被信号/时长结束。
func runChild(mode, path string, hold, hb time.Duration) {
	if path == "" {
		fmt.Fprintln(os.Stderr, "child 需要 -child-path")
		os.Exit(2)
	}
	l := lifecycle.NewFileLock(lifecycle.LockOptions{Path: path, Heartbeat: hb, TTL: lifecycle.DefaultTTL})
	ok, h, err := l.Acquire()
	if !ok || err != nil {
		fmt.Fprintln(os.Stderr, "child acquire:", ok, h, err)
		os.Exit(3)
	}
	fmt.Printf("ready pid=%d\n", os.Getpid())
	if f, err := os.Stdout.Stat(); err == nil {
		_ = f
	}
	_ = os.Stdout.Sync()

	if mode == "exit" {
		time.Sleep(hold)
		_ = l.Release()
		return
	}
	if hold > 0 {
		time.Sleep(hold)
		_ = l.Release()
		return
	}
	// hold 且无时长：等到 SIGINT/SIGTERM 正常释放；SIGKILL 由父场景直接发。
	ch := make(chan os.Signal, 1)
	signal.Notify(ch, syscall.SIGINT, syscall.SIGTERM)
	<-ch
	_ = l.Release()
}

// Runner 持有一次实验的共享状态。
type Runner struct {
	dir string
	p   Params
	t0  time.Time
}

func (r *Runner) progressf(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "[lockexp %7s] %s\n", time.Since(r.t0).Round(time.Millisecond), fmt.Sprintf(format, args...))
}

// Params 记录本次实验参数（同时进 JSON）。
type Params struct {
	Argv              string        `json:"argv"`
	TTLStrings        []string      `json:"ttls"`
	Heartbeat         time.Duration `json:"-"`
	HeartbeatMS       float64       `json:"heartbeat_ms"`
	WaitCap           time.Duration `json:"-"`
	WaitCapMS         float64       `json:"wait_cap_ms"`
	Stress            time.Duration `json:"-"`
	StressSeconds     float64       `json:"stress_seconds"`
	FreshRounds       int           `json:"fresh_rounds"`
	TakeoverRounds    int           `json:"takeover_rounds"`
	TTLWaitRounds     int           `json:"ttl_wait_rounds"`
	DefaultWaitRounds int           `json:"default_wait_rounds"`
	StallRounds       int           `json:"stall_rounds"`
	MixTotal          int           `json:"mix_total"`
	MixCrash          int           `json:"mix_crash"`
	Workers           int           `json:"workers"`
}

// HostFacts 记录实验机信息。
type HostFacts struct {
	CPU    int    `json:"cpu"`
	Kernel string `json:"kernel"`
	Host   string `json:"host"`
}

func hostFacts() HostFacts {
	out, _ := exec.Command("uname", "-r").Output()
	h, _ := os.Hostname()
	return HostFacts{CPU: runtime.NumCPU(), Kernel: strings.TrimSpace(string(out)), Host: h}
}

func gitSHA() string {
	out, err := exec.Command("git", "rev-parse", "--short", "HEAD").Output()
	if err != nil {
		return "unknown"
	}
	return strings.TrimSpace(string(out))
}

// Experiment 是完整结果。
type Experiment struct {
	Schema         int         `json:"schema"`
	StartedAt      time.Time   `json:"started_at"`
	FinishedAt     time.Time   `json:"finished_at,omitempty"`
	Host           HostFacts   `json:"host"`
	GoVersion      string      `json:"go_version"`
	GitSHA         string      `json:"git_sha"`
	Params         Params      `json:"params"`
	SampleLockJSON string      `json:"sample_lock_json"`
	Jitter         Jitter      `json:"jitter"`
	Endpoints      []*Endpoint `json:"endpoints"`
}

// Endpoint 是一个 TTL 端点的全部实测。
type Endpoint struct {
	TTL    string  `json:"ttl"`
	TTLMS  float64 `json:"ttl_ms"`
	Rounds int     `json:"matrix_rounds"`

	FreshAcquireMS       []float64 `json:"fresh_acquire_ms"`
	CrashLivenessMS      []float64 `json:"crash_liveness_takeover_ms"`
	CrashTTLWaitMS       []float64 `json:"crash_ttl_wait_ms"`
	TTLDefaultWaitFails  int       `json:"ttl_default_wait_fails"`
	TTLDefaultWaitRounds int       `json:"ttl_default_wait_rounds"`

	HealthyFalse         int       `json:"healthy_ttl_false_takeovers"`
	HealthyRounds        int       `json:"healthy_rounds"`
	Stop3TTLFalse        int       `json:"stop3s_ttl_false_takeovers"`
	Stop3Rounds          int       `json:"stop3s_rounds"`
	Stop10TTLFalse       int       `json:"stop10s_ttl_false_takeovers"`
	Stop10Rounds         int       `json:"stop10s_rounds"`
	Stop10TTLTakesMS     []float64 `json:"stop10s_ttl_takeover_ms"`
	Stop10LivenessFalse  int       `json:"stop10s_liveness_false_takeovers"`
	Stop10LivenessRounds int       `json:"stop10s_liveness_rounds"`

	ExitLeftover int `json:"normal_exit_leftover_files"`
	ExitRounds   int `json:"normal_exit_rounds"`

	ReuseDetected   int       `json:"pid_reuse_generation_detected"`
	ReuseRounds     int       `json:"pid_reuse_rounds"`
	ReuseTTLBlocked int       `json:"pid_reuse_ttl_blocked"`
	ReuseProbeMS    []float64 `json:"pid_reuse_probe_ms"`

	MixTotal         int     `json:"mix_total"`
	MixCrash         int     `json:"mix_crash"`
	MixLivenessFails int     `json:"mix_liveness_startup_fails"`
	MixTTLFails      int     `json:"mix_ttl_startup_fails"`
	MixWallMS        float64 `json:"mix_wall_ms"`
}

func (r *Runner) runEndpoint(ttl time.Duration) *Endpoint {
	e := &Endpoint{TTL: ttl.String(), TTLMS: float64(ttl / time.Millisecond), Rounds: r.p.StallRounds}
	base := filepath.Join(r.dir, "ep-"+strings.ReplaceAll(ttl.String(), "/", "_"))
	mustMkdir(base)

	// 1) 全新启动抢锁（无残留）。
	for i := 0; i < r.p.FreshRounds; i++ {
		e.FreshAcquireMS = append(e.FreshAcquireMS, r.freshAcquire(filepath.Join(base, "fresh.lock"), ttl))
	}
	r.progressf("TTL=%s 全新抢锁 %d 次完成 p50=%s", ttl, r.p.FreshRounds, fmtMS(p50(e.FreshAcquireMS)))

	// 2) 崩溃残留：有存活检测立即接管。
	for i := 0; i < r.p.TakeoverRounds; i++ {
		e.CrashLivenessMS = append(e.CrashLivenessMS, r.crashLiveness(filepath.Join(base, "crash-live.lock"), ttl))
	}
	r.progressf("TTL=%s 崩溃+存活检测接管 %d 次 p50=%s", ttl, r.p.TakeoverRounds, fmtMS(p50(e.CrashLivenessMS)))

	// 3) 崩溃残留：仅 TTL，等到期才能接管（耗时应≈TTL）。
	for i := 0; i < r.p.TTLWaitRounds; i++ {
		e.CrashTTLWaitMS = append(e.CrashTTLWaitMS, r.crashTTLWait(filepath.Join(base, "crash-ttl.lock"), ttl))
	}
	r.progressf("TTL=%s 崩溃+仅TTL等到期 %d 次 p50=%s", ttl, r.p.TTLWaitRounds, fmtMS(p50(e.CrashTTLWaitMS)))

	// 4) 崩溃残留 + 生产等待上限 5s：仅 TTL 应放弃启动。
	e.TTLDefaultWaitRounds = r.p.DefaultWaitRounds
	for i := 0; i < r.p.DefaultWaitRounds; i++ {
		if r.crashTTLDefaultWait(filepath.Join(base, "crash-cap.lock"), ttl) {
			e.TTLDefaultWaitFails++
		}
	}
	r.progressf("TTL=%s 仅TTL+等待上限 %s 放弃 %d/%d", ttl, r.p.WaitCap, e.TTLDefaultWaitFails, e.TTLDefaultWaitRounds)

	// 5) 误抢矩阵：健康 / 停顿3s / 停顿10s，分别走仅 TTL 与带存活检测。
	for i := 0; i < r.p.StallRounds; i++ {
		e.HealthyRounds++
		if r.stallFalseTakeover(filepath.Join(base, fmt.Sprintf("healthy-%d.lock", i)), ttl, 0, false) {
			e.HealthyFalse++
		}
		e.Stop3Rounds++
		if r.stallFalseTakeover(filepath.Join(base, fmt.Sprintf("stop3-%d.lock", i)), ttl, 3*time.Second, false) {
			e.Stop3TTLFalse++
		}
		e.Stop10Rounds++
		if taken, at := r.stallProbe(filepath.Join(base, fmt.Sprintf("stop10-ttl-%d.lock", i)), ttl, 10*time.Second, false); taken {
			e.Stop10TTLFalse++
			e.Stop10TTLTakesMS = append(e.Stop10TTLTakesMS, at)
		}
		e.Stop10LivenessRounds++
		if r.stallFalseTakeover(filepath.Join(base, fmt.Sprintf("stop10-probe-%d.lock", i)), ttl, 10*time.Second, true) {
			e.Stop10LivenessFalse++
		}
	}
	r.progressf("TTL=%s 误抢矩阵完成：健康 %d/%d，停顿3s(仅TTL) %d/%d，停顿10s(仅TTL) %d/%d，停顿10s(有检测) %d/%d",
		ttl, e.HealthyFalse, e.HealthyRounds, e.Stop3TTLFalse, e.Stop3Rounds,
		e.Stop10TTLFalse, e.Stop10Rounds, e.Stop10LivenessFalse, e.Stop10LivenessRounds)

	// 6) 正常退出后不应残留锁文件。
	e.ExitRounds = 1
	if left := r.exitLeftover(filepath.Join(base, "exit.lock")); left == 1 {
		e.ExitLeftover++
	}
	r.progressf("TTL=%s 正常退出残留锁文件 %d/%d", ttl, e.ExitLeftover, e.ExitRounds)

	// 7) 同号 pid 但启动 tick 不同：带启动时间应认出"前一代"；仅 TTL 会被新鲜记录挡住。
	if detected, blocked, probeMS, ok := r.reusedPID(filepath.Join(base, "reuse.lock"), ttl); ok {
		e.ReuseRounds = 1
		e.ReuseDetected = detected
		e.ReuseTTLBlocked = blocked
		e.ReuseProbeMS = append(e.ReuseProbeMS, probeMS)
	}
	r.progressf("TTL=%s pid 复用代际识别 detected=%d blocked(仅TTL)=%d", ttl, e.ReuseDetected, e.ReuseTTLBlocked)

	// 8) 混合启动负载：100 次中精确 13 次前面刚崩溃，87 次干净；两版各跑一遍。
	mixStart := time.Now()
	lf, tf := r.runMix(ttl)
	e.MixTotal = r.p.MixTotal
	e.MixCrash = r.p.MixCrash
	e.MixLivenessFails = lf
	e.MixTTLFails = tf
	e.MixWallMS = msf(time.Since(mixStart))
	r.progressf("TTL=%s 混合负载 %d 次（崩溃残留 %d）：有检测失败 %d，仅TTL失败 %d，用时 %s",
		ttl, e.MixTotal, e.MixCrash, lf, tf, time.Duration(e.MixWallMS*float64(time.Millisecond)).Round(time.Millisecond))
	return e
}

func mustMkdir(p string) {
	if err := os.MkdirAll(p, 0o700); err != nil {
		fatal(err)
	}
}

func msf(d time.Duration) float64 { return float64(d.Microseconds()) / 1000.0 }

// captureSample 取一份真实锁文件内容作为报告里的格式样例。
func (r *Runner) captureSample() string {
	path := filepath.Join(r.dir, "sample.lock")
	l := lifecycle.NewFileLock(lifecycle.LockOptions{Path: path, Heartbeat: r.p.Heartbeat, TTL: lifecycle.DefaultTTL})
	ok, _, err := l.Acquire()
	if !ok || err != nil {
		return ""
	}
	data, _ := os.ReadFile(path)
	_ = l.Release()
	return string(data)
}

// spawnHolder 起一个真实持锁子进程并完成 ready 握手；kill 返回 SIGKILL+Wait。
func (r *Runner) spawnHolder(path string) (*exec.Cmd, func(), error) {
	self, err := os.Executable()
	if err != nil {
		return nil, nil, err
	}
	cmd := exec.Command(self, "-child", "-child-path", path,
		"-child-mode", "hold", "-child-hb", r.p.Heartbeat.String())
	pr, pw, err := os.Pipe()
	if err != nil {
		return nil, nil, err
	}
	cmd.Stdout = pw
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		_ = pw.Close()
		_ = pr.Close()
		return nil, nil, err
	}
	_ = pw.Close() // 父进程关闭写端，子进程持有自己的副本
	ready := make(chan error, 1)
	go func() {
		defer pr.Close()
		br := bufio.NewReader(pr)
		line, err := br.ReadString('\n')
		if err != nil {
			ready <- err
			return
		}
		if !strings.HasPrefix(strings.TrimSpace(line), "ready") {
			ready <- fmt.Errorf("子进程就绪行异常: %q", line)
			return
		}
		ready <- nil
	}()
	select {
	case err := <-ready:
		if err != nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
			return nil, nil, err
		}
	case <-time.After(readyTimeout):
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return nil, nil, fmt.Errorf("持锁子进程 %s 未在 %s 内就绪", path, readyTimeout)
	}
	kill := func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	}
	return cmd, kill, nil
}

// spawnExitHolder 起一个持锁 hold 后正常 Release 退出的子进程。
func (r *Runner) spawnExitHolder(path string, hold time.Duration) (*exec.Cmd, error) {
	self, err := os.Executable()
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(self, "-child", "-child-path", path,
		"-child-mode", "exit", "-child-hold", hold.String(), "-child-hb", r.p.Heartbeat.String())
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return cmd, nil
}

// freshAcquire 测一次无残留全新抢锁的耗时。
func (r *Runner) freshAcquire(path string, ttl time.Duration) float64 {
	_ = os.Remove(path)
	l := lifecycle.NewFileLock(lifecycle.LockOptions{
		Path: path, Heartbeat: r.p.Heartbeat, TTL: ttl,
		Wait: time.Second, Retry: 5 * time.Millisecond,
	})
	t0 := time.Now()
	ok, _, err := l.Acquire()
	if err != nil || !ok {
		return -1
	}
	d := msf(time.Since(t0))
	_ = l.Release()
	return d
}

// crashLiveness：持锁子进程被 SIGKILL 后，带存活检测（+flock 释放）的新实例应立即接管。
func (r *Runner) crashLiveness(path string, ttl time.Duration) float64 {
	_ = os.Remove(path)
	_, kill, err := r.spawnHolder(path)
	if err != nil {
		r.progressf("spawnHolder 失败：%v", err)
		return -1
	}
	kill()
	l := lifecycle.NewFileLock(lifecycle.LockOptions{
		Path: path, Heartbeat: r.p.Heartbeat, TTL: ttl,
		Wait: 30 * time.Second, Retry: 5 * time.Millisecond,
	})
	t0 := time.Now()
	ok, h, err := l.AcquireWait()
	d := msf(time.Since(t0))
	if !ok || err != nil {
		r.progressf("crashLiveness 接管失败 ok=%v err=%v holder=%v", ok, err, h)
		return -1
	}
	_ = l.Release()
	return d
}

// crashTTLWait：同样的 SIGKILL 残留，仅 TTL 版必须等心跳年龄越过 TTL 才能接管。
func (r *Runner) crashTTLWait(path string, ttl time.Duration) float64 {
	_ = os.Remove(path)
	_, kill, err := r.spawnHolder(path)
	if err != nil {
		return -1
	}
	kill()
	l := lifecycle.NewHeartbeatLock(lifecycle.LockOptions{
		Path: path, Heartbeat: r.p.Heartbeat, TTL: ttl,
		Wait: 2*ttl + 5*time.Second, // Retry 留默认 100ms，与生产 AcquireWait 一致
	})
	t0 := time.Now()
	ok, _, err := l.AcquireWait()
	d := msf(time.Since(t0))
	if !ok || err != nil {
		r.progressf("crashTTLWait 接管失败：%v", err)
		return -1
	}
	_ = l.Release()
	return d
}

// crashTTLDefaultWait：仅 TTL 版 + 生产等待上限；返回 true 表示 5s 内没拿到锁（启动失败）。
func (r *Runner) crashTTLDefaultWait(path string, ttl time.Duration) bool {
	_ = os.Remove(path)
	_, kill, err := r.spawnHolder(path)
	if err != nil {
		return true
	}
	kill()
	l := lifecycle.NewHeartbeatLock(lifecycle.LockOptions{
		Path: path, Heartbeat: r.p.Heartbeat, TTL: ttl, Wait: r.p.WaitCap,
	})
	ok, _, err := l.AcquireWait()
	if ok {
		_ = l.Release()
		return false
	}
	return true
}

// stallProbe 起真实持有者；pause>0 时 SIGSTOP 整整 pause 时长后 SIGCONT，
// 观察窗 = pause + 1.5s。窗内反复尝试抢锁，返回是否误抢与首次得锁耗时。
// probe=true 用 FileLock（pid+启动时间+flock 存活判据），false 用 HeartbeatLock（仅 TTL）。
func (r *Runner) stallProbe(path string, ttl time.Duration, pause time.Duration, probe bool) (bool, float64) {
	_ = os.Remove(path)
	cmd, kill, err := r.spawnHolder(path)
	if err != nil {
		return false, -1
	}
	defer kill()

	start := time.Now()
	stopped := pause > 0
	resumed := false
	if stopped {
		if err := cmd.Process.Signal(syscall.SIGSTOP); err != nil {
			stopped = false
		}
	}
	observe := 1200 * time.Millisecond
	if pause > 0 {
		observe = pause + 1500*time.Millisecond
	}
	deadline := start.Add(observe)
	for time.Now().Before(deadline) {
		if stopped && !resumed && time.Since(start) >= pause {
			_ = cmd.Process.Signal(syscall.SIGCONT)
			resumed = true
		}
		var ok bool
		if probe {
			l := lifecycle.NewFileLock(lifecycle.LockOptions{
				Path: path, Heartbeat: r.p.Heartbeat, TTL: ttl,
				Wait: time.Second, Retry: 20 * time.Millisecond,
			})
			ok, _, _ = l.Acquire()
			if ok {
				_ = l.Release()
			}
		} else {
			l := lifecycle.NewHeartbeatLock(lifecycle.LockOptions{
				Path: path, Heartbeat: r.p.Heartbeat, TTL: ttl, Wait: time.Second,
			})
			ok, _, _ = l.Acquire()
			if ok {
				at := msf(time.Since(start))
				_ = l.Release()
				if stopped && !resumed {
					_ = cmd.Process.Signal(syscall.SIGCONT)
				}
				return true, at
			}
		}
		time.Sleep(probePollInterval)
	}
	if stopped && !resumed {
		_ = cmd.Process.Signal(syscall.SIGCONT)
	}
	return false, -1
}

func (r *Runner) stallFalseTakeover(path string, ttl time.Duration, pause time.Duration, probe bool) bool {
	taken, _ := r.stallProbe(path, ttl, pause, probe)
	return taken
}

// exitLeftover 让持有者正常 Release 退出，检查锁文件是否残留；残留则验证可接管。
// 返回残留文件数（0 或 1）；子进程启动失败返回 -1。
func (r *Runner) exitLeftover(path string) int {
	_ = os.Remove(path)
	cmd, err := r.spawnExitHolder(path, 50*time.Millisecond)
	if err != nil {
		return -1
	}
	_ = cmd.Wait()
	time.Sleep(100 * time.Millisecond)
	if _, err := os.Stat(path); os.IsNotExist(err) {
		return 0
	}
	l := lifecycle.NewFileLock(lifecycle.LockOptions{
		Path: path, Heartbeat: r.p.Heartbeat, TTL: lifecycle.DefaultTTL, Wait: time.Second,
	})
	ok, _, aerr := l.Acquire()
	if ok {
		_ = l.Release()
	}
	if aerr != nil || !ok {
		return 1
	}
	return 1
}

// reusedPID 构造"记录里的 pid 就是本进程（存活）但启动 tick 多 1"的同号跨代场景：
// 带启动时间的 Inspect 必须判为前一代（PIDReused）；仅 TTL 版会把新鲜记录当活人而阻塞。
func (r *Runner) reusedPID(path string, ttl time.Duration) (detected, blocked int, probeMS float64, ok bool) {
	_ = os.Remove(path)
	rec := lifecycle.Owner{
		Schema: 1, Token: "previous-generation", PID: os.Getpid(), StartTick: selfTick() + 1,
		BootID: bootID(), Host: "linux",
		AcquiredNS: time.Now().UnixNano(), HeartbeatNS: time.Now().UnixNano(),
	}
	r.writeFakeOwner(path, rec, time.Now())

	h, err := lifecycle.Inspect(path)
	if err != nil || h == nil {
		return 0, 0, 0, false
	}
	if h.PIDReused && !h.Alive {
		detected = 1
	}
	hb := lifecycle.NewHeartbeatLock(lifecycle.LockOptions{
		Path: path, Heartbeat: r.p.Heartbeat, TTL: ttl, Wait: time.Second,
	})
	if got, _, aerr := hb.Acquire(); aerr != nil {
		return detected, 0, 0, false
	} else if !got {
		blocked = 1
	} else {
		_ = hb.Release()
	}

	_ = os.Remove(path)
	r.writeFakeOwner(path, rec, time.Now())
	l := lifecycle.NewFileLock(lifecycle.LockOptions{
		Path: path, Heartbeat: r.p.Heartbeat, TTL: ttl, Wait: time.Second, Retry: 5 * time.Millisecond,
	})
	t0 := time.Now()
	got, _, aerr := l.Acquire()
	probeMS = msf(time.Since(t0))
	if aerr != nil || !got {
		return detected, blocked, probeMS, false
	}
	_ = l.Release()
	return detected, blocked, probeMS, true
}

func (r *Runner) writeFakeOwner(path string, rec lifecycle.Owner, mtime time.Time) {
	b, err := json.Marshal(rec)
	if err != nil {
		fatal(err)
	}
	mustMkdir(filepath.Dir(path))
	if err := os.WriteFile(path, b, 0o600); err != nil {
		fatal(err)
	}
	if err := os.Chtimes(path, mtime, mtime); err != nil {
		fatal(err)
	}
}

// mixCaseOut 是单个混合负载用例的结果。
type mixCaseOut struct {
	liveFail int
	ttlFail  int
}

// runMix 构造 mixTotal 次启动，其中 mixCrash 次的前一实例刚被 SIGKILL（崩溃残留），
// 其余干净；13 个崩溃点均匀撒开。两版锁在各自独立的锁路径上各跑一次。
func (r *Runner) runMix(ttl time.Duration) (liveFails, ttlFails int) {
	total, crash := r.p.MixTotal, r.p.MixCrash
	crashSet := make(map[int]bool, crash)
	for k := 0; k < crash; k++ {
		crashSet[k*total/crash] = true
	}
	jobs := make(chan int)
	var wg sync.WaitGroup
	var mu sync.Mutex
	for w := 0; w < r.p.Workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range jobs {
				out := r.runMixCase(i, crashSet[i], ttl)
				mu.Lock()
				liveFails += out.liveFail
				ttlFails += out.ttlFail
				mu.Unlock()
			}
		}()
	}
	for i := 0; i < total; i++ {
		jobs <- i
	}
	close(jobs)
	wg.Wait()
	return liveFails, ttlFails
}

func (r *Runner) runMixCase(i int, stale bool, ttl time.Duration) mixCaseOut {
	cd := filepath.Join(r.dir, "mix", fmt.Sprintf("case-%03d", i))
	lpath := filepath.Join(cd, "live.lock")
	tpath := filepath.Join(cd, "ttl.lock")
	if stale {
		// 每种锁路径各造一个真实崩溃残留（独立子进程）。
		if _, kill, err := r.spawnHolder(lpath); err == nil {
			kill()
		} else {
			r.progressf("mix case %d live 残留构造失败：%v", i, err)
		}
		if _, kill, err := r.spawnHolder(tpath); err == nil {
			kill()
		} else {
			r.progressf("mix case %d ttl 残留构造失败：%v", i, err)
		}
	} else {
		_ = os.Remove(lpath)
		_ = os.Remove(tpath)
	}

	out := mixCaseOut{}
	l := lifecycle.NewFileLock(lifecycle.LockOptions{
		Path: lpath, Heartbeat: r.p.Heartbeat, TTL: ttl,
		Wait: r.p.WaitCap, Retry: 20 * time.Millisecond,
	})
	if ok, _, err := l.AcquireWait(); !ok || err != nil {
		out.liveFail = 1
	} else {
		_ = l.Release()
	}

	h := lifecycle.NewHeartbeatLock(lifecycle.LockOptions{
		Path: tpath, Heartbeat: r.p.Heartbeat, TTL: ttl, Wait: r.p.WaitCap,
	})
	if ok, _, err := h.AcquireWait(); !ok || err != nil {
		out.ttlFail = 1
	} else {
		_ = h.Release()
	}
	return out
}

// selfTick 读本进程 /proc/self/stat 的 starttime（第 22 字段，开机以来 tick）。
func selfTick() uint64 {
	data, err := os.ReadFile("/proc/self/stat")
	if err != nil {
		return 0
	}
	i := strings.LastIndexByte(string(data), ')')
	if i < 0 {
		return 0
	}
	fields := strings.Fields(string(data)[i+1:])
	if len(fields) < 20 {
		return 0
	}
	v, _ := strconv.ParseUint(fields[19], 10, 64)
	return v
}

// bootID 读本次开机的 boot id。
func bootID() string {
	b, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}
