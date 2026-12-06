// Command channelproof 用同一组并发"第二实例"负载，对照两种转交通道：
//
//	A) 单一共享命令文件 command.json —— 朴素共享文件方案的"负责任实现"
//	   （写方用临时文件 + 原子 rename 覆盖同一目标，主实例 5ms 轮询、
//	   读后删除，写方写后即退、没有回执）；
//	B) internal/handoff 的 Unix domain socket —— 每连接独立请求/回执帧。
//
// 同时复现"主实例卡住 -> 第二实例在超时内拿到 model.ErrTimeout 并可报错退出"。
// 产出 artifacts/channel-proof.md 与 artifacts/channel-proof.json。
//
// 注意：A 组刻意使用原子 rename（比直接 truncate 写更可靠），若连这种
// 最佳化的共享文件方案都在并发下丢参，朴素写法只会更差（还可能 JSON 撕裂）。
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"godesktop/internal/handoff"
	"godesktop/internal/model"
)

const (
	proofN      = 32 // 每轮并发第二实例数
	proofRounds = 5
	filePollMS  = 5
)

// RoundResult 是一轮对照的计数。
type RoundResult struct {
	Round         int `json:"round"`
	FileWriters   int `json:"file_writers"`
	FileConsumed  int `json:"file_consumed_unique"`
	FileLost      int `json:"file_lost"`
	SocketClients int `json:"socket_clients"`
	SocketAcked   int `json:"socket_acked"`
	SocketLost    int `json:"socket_lost"`
}

// TimeoutCase 记录卡住主实例下的超时行为。
type TimeoutCase struct {
	TimeoutMS int    `json:"timeout_ms"`
	Detected  bool   `json:"detected_timeout"`
	ElapsedMS int64  `json:"elapsed_ms"`
	Error     string `json:"error,omitempty"`
}

// Report 是完整实验报告。
type Report struct {
	GeneratedAt     time.Time     `json:"generated_at"`
	N               int           `json:"n_per_round"`
	Rounds          int           `json:"rounds"`
	FilePollMS      int           `json:"file_poll_interval_ms"`
	RoundsResults   []RoundResult `json:"round_results"`
	FileTotalLost   int           `json:"file_total_lost"`
	SocketTotalLost int           `json:"socket_total_lost"`
	Timeout         *TimeoutCase  `json:"timeout_case"`
}

func main() {
	outDir := flag.String("out", "artifacts", "报告输出目录")
	keep := flag.Bool("keep", false, "保留临时实验目录")
	flag.Parse()

	rep, tmp, err := RunExperiment()
	if err != nil {
		fmt.Fprintln(os.Stderr, "channelproof:", err)
		os.Exit(1)
	}
	if *keep {
		fmt.Println("实验目录（保留）:", tmp)
	} else {
		_ = os.RemoveAll(tmp)
	}
	if err := writeReports(*outDir, rep); err != nil {
		fmt.Fprintln(os.Stderr, "写报告失败:", err)
		os.Exit(1)
	}
	printSummary(rep)
	if rep.SocketTotalLost != 0 {
		os.Exit(1)
	}
}

// RunExperiment 在临时目录中执行全部对照轮次与超时用例。
// 拆成独立函数以便 main_test.go 做回归断言。
func RunExperiment() (*Report, string, error) {
	dir, err := os.MkdirTemp("", "channel-proof-*")
	if err != nil {
		return nil, "", err
	}

	// Socket 侧：一个真实 handoff.Server 承载全部轮次。
	sock := filepath.Join(dir, handoff.SocketName)
	var handled int
	var hmu sync.Mutex
	srv, err := handoff.Listen(sock, func(req handoff.Request) handoff.Receipt {
		hmu.Lock()
		handled++
		hmu.Unlock()
		return handoff.Receipt{ID: req.ID, OK: true, Action: req.Action,
			Items: []handoff.ItemResult{{Status: "opened", Window: "main"}}}
	})
	if err != nil {
		return nil, dir, err
	}
	go func() { _ = srv.Serve() }()

	rep := &Report{GeneratedAt: time.Now(), N: proofN, Rounds: proofRounds, FilePollMS: filePollMS}
	for r := 1; r <= proofRounds; r++ {
		consumed := runFileRound(filepath.Join(dir, fmt.Sprintf("file-round-%d", r)), proofN)
		acked := runSocketRound(sock, proofN, r)
		rr := RoundResult{
			Round: r, FileWriters: proofN, FileConsumed: consumed, FileLost: proofN - consumed,
			SocketClients: proofN, SocketAcked: acked, SocketLost: proofN - acked,
		}
		rep.RoundsResults = append(rep.RoundsResults, rr)
		rep.FileTotalLost += rr.FileLost
		rep.SocketTotalLost += rr.SocketLost
	}
	_ = srv.Close()

	tc, err := runTimeoutCase(filepath.Join(dir, "stuck.sock"))
	if err != nil {
		return nil, dir, err
	}
	rep.Timeout = tc
	return rep, dir, nil
}

// runFileRound 跑一轮共享单文件方案，返回主实例实际消费到的不同请求 ID 数。
func runFileRound(dir string, n int) int {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return 0
	}
	cmdPath := filepath.Join(dir, "command.json")
	_ = os.Remove(cmdPath)

	var mu sync.Mutex
	consumed := map[string]bool{}
	stop := make(chan struct{})

	// 朴素主实例：固定间隔轮询同一个命令文件，读到就记账并删除。
	go func() {
		ticker := time.NewTicker(time.Duration(filePollMS) * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				return
			case <-ticker.C:
				data, err := os.ReadFile(cmdPath)
				if err != nil {
					continue
				}
				var msg struct {
					ID string `json:"id"`
				}
				if json.Unmarshal(data, &msg) == nil && msg.ID != "" {
					mu.Lock()
					consumed[msg.ID] = true
					mu.Unlock()
				}
				// 消费后删除，准备接收下一条——但删除可能删掉更新的 rename。
				_ = os.Remove(cmdPath)
			}
		}
	}()

	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			id := fmt.Sprintf("f-%d", i)
			payload, _ := json.Marshal(map[string]string{"id": id, "argv": fmt.Sprintf("/file/%d.pdf", i)})
			tmp := filepath.Join(dir, fmt.Sprintf("command.json.tmp-%d-%d", i, time.Now().UnixNano()))
			_ = os.WriteFile(tmp, payload, 0o644)
			// 每个写者原子替换同一个目标路径：最终只有一个载荷存活。
			_ = os.Rename(tmp, cmdPath)
		}(i)
	}
	wg.Wait()

	// 等轮询器把突发结束后的最后一代文件消费掉。
	time.Sleep(300 * time.Millisecond)
	close(stop)
	_ = os.Remove(cmdPath)

	mu.Lock()
	defer mu.Unlock()
	return len(consumed)
}

// runSocketRound 跑一轮 socket 并发转交，返回拿到匹配回执的客户端数。
func runSocketRound(sock string, n, round int) int {
	var wg sync.WaitGroup
	ackCh := make(chan string, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			req := handoff.Request{
				ID:     fmt.Sprintf("s-r%d-%d", round, i),
				Action: handoff.ActionOpen,
				Paths:  []string{fmt.Sprintf("/socket/%d.pdf", i)},
			}
			rec, err := handoff.Send(context.Background(), sock, req, 3*time.Second)
			if err == nil && rec != nil && rec.OK && rec.ID == req.ID {
				ackCh <- req.ID
			}
		}(i)
	}
	wg.Wait()
	close(ackCh)
	acked := 0
	for range ackCh {
		acked++
	}
	return acked
}

// runTimeoutCase 启动一个卡住的主实例，验证客户端在超时后拿到 model.ErrTimeout。
func runTimeoutCase(sockPath string) (*TimeoutCase, error) {
	srv, err := handoff.Listen(sockPath, func(handoff.Request) handoff.Receipt {
		time.Sleep(6 * time.Second) // 模拟主实例事件循环卡住
		return handoff.Receipt{OK: true}
	})
	if err != nil {
		return nil, err
	}
	go func() { _ = srv.Serve() }()
	defer srv.Close()

	const timeoutMS = 200
	start := time.Now()
	_, err = handoff.Send(context.Background(), sockPath,
		handoff.Request{ID: "timeout-proof", Action: handoff.ActionActivate},
		time.Duration(timeoutMS)*time.Millisecond)
	elapsed := time.Since(start)
	tc := &TimeoutCase{TimeoutMS: timeoutMS, ElapsedMS: elapsed.Milliseconds()}
	if err != nil {
		tc.Error = err.Error()
		tc.Detected = errors.Is(err, model.ErrTimeout)
	}
	return tc, nil
}

func writeReports(outDir string, rep *Report) error {
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return err
	}
	jb, err := json.MarshalIndent(rep, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(outDir, "channel-proof.json"), append(jb, '\n'), 0o644); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(outDir, "channel-proof.md"), []byte(renderMarkdown(rep)), 0o644); err != nil {
		return err
	}
	return nil
}

func renderMarkdown(rep *Report) string {
	var b []byte
	w := func(format string, args ...any) { b = append(b, fmt.Sprintf(format, args...)...) }
	w("# 转交通道对照实验：共享文件 vs Unix socket\n\n")
	w("实验时间：%s  \n", rep.GeneratedAt.Format(time.RFC3339))
	w("负载：每轮 **%d** 个并发第二实例，共 **%d** 轮；共享文件侧轮询间隔 %dms，写方采用原子 rename（共享文件方案的最佳化写法）。\n\n",
		rep.N, rep.Rounds, rep.FilePollMS)
	w("## 逐条轮次结果\n\n")
	w("| 轮次 | 共享文件：主实例消费到 | 共享文件：丢参 | Socket：拿到回执 | Socket：丢回执 |\n")
	w("|---|---|---|---|---|\n")
	for _, r := range rep.RoundsResults {
		w("| %d | %d/%d（唯一 ID） | **%d** | %d/%d | %d |\n",
			r.Round, r.FileConsumed, r.FileWriters, r.FileLost,
			r.SocketAcked, r.SocketClients, r.SocketLost)
	}
	w("| **合计** | — | **%d / %d** | — | **%d / %d** |\n\n",
		rep.FileTotalLost, rep.N*rep.Rounds, rep.SocketTotalLost, rep.N*rep.Rounds)
	w("## 超时与回执\n\n")
	if rep.Timeout != nil {
		w("- 主实例处理器卡住（sleep 6s），客户端超时设为 %dms：", rep.Timeout.TimeoutMS)
		if rep.Timeout.Detected {
			w("**在 %dms 后得到包装 `model.ErrTimeout` 的错误**，第二实例可据此以退出码 4 报错退出，不会静默。\n", rep.Timeout.ElapsedMS)
		} else {
			w("未检测到超时：%s\n", rep.Timeout.Error)
		}
	}
	w("\n## 结论\n\n")
	w("1. **单一共享命令文件在并发启动下必然丢参**：所有写者 rename 同一目标路径，")
	w("同一时刻只有一个载荷存活；轮询消费与删除还会删掉更新一代的命令。")
	w("实验中共享文件侧合计丢失 %d/%d 条参数，而 socket 侧 %d/%d 条全部拿到一一对应的回执。\n",
		rep.FileTotalLost, rep.N*rep.Rounds, rep.N*rep.Rounds-rep.SocketTotalLost, rep.N*rep.Rounds)
	w("2. **共享文件是单向、无回执的**：写方写后即退，无法知道主实例是否读到、是否处理成功；")
	w("要补回执就得再建一个共享 ack 文件并做 ID 关联，于是重新引入并发覆盖、陈旧回执、崩溃残留等同一类竞态。\n")
	w("3. **Unix domain socket 是内核提供的双向进程间通道**：每条连接独立帧配对，")
	w("天然携带请求/回执；配合客户端超时，主实例卡住时第二实例能明确报错退出。\n")
	w("4. 单实例锁本身用 flock（锁文件）只回答“有没有主实例”；**参数转交必须走通道**，")
	w("锁与通道职责分离：flock 负责互斥选举，socket 负责带回执的参数投递。\n")
	return string(b)
}

func printSummary(rep *Report) {
	fmt.Printf("channelproof: 共享文件丢参 %d/%d；socket 丢回执 %d/%d；超时检测=%v（%dms）\n",
		rep.FileTotalLost, rep.N*rep.Rounds,
		rep.SocketTotalLost, rep.N*rep.Rounds,
		rep.Timeout != nil && rep.Timeout.Detected,
		func() int64 {
			if rep.Timeout != nil {
				return rep.Timeout.ElapsedMS
			}
			return 0
		}())
	fmt.Println("报告: artifacts/channel-proof.md, artifacts/channel-proof.json")
}
