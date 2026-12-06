// Command godesktop 是桌面骨架的命令行入口。
//
// 单实例转交流程：
//   - 首次启动（锁空闲）：本进程成为主实例，监听 Unix socket，并直接
//     打开本次自带的文件参数；
//   - 第二次启动（锁被持有）：把完整启动参数编码为 handoff.Request，
//     经 socket 发给主实例，同步等待 Receipt 回执；
//   - 超时（主实例卡住）退出码 4，通道/回执失败退出码 3，
//     绝不静默退出让用户误以为文件已打开。
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"godesktop/api"
	"godesktop/internal/handoff"
	"godesktop/internal/model"
)

const appVersion = "1.3.0-handoff"

// 进程退出码。
const (
	exitOK         = 0
	exitUsage      = 2
	exitHandoff    = 3 // 通道失败 / 主实例回执报告失败
	exitTimeout    = 4 // 等待回执超时（主实例可能卡住）
	exitUnexpected = 1
)

func main() { os.Exit(run(os.Args[1:])) }

func run(argv []string) int {
	if len(argv) > 0 {
		switch argv[0] {
		case "demo":
			runDemo()
			return exitOK
		case "version", "--version", "-v":
			fmt.Printf("godesktop %s\n", appVersion)
			return exitOK
		case "help", "--help", "-h":
			printUsage(os.Stdout)
			return exitOK
		case "serve":
			// 显式以主实例常驻（e2e/脚本用）；其余参数仍按启动参数解析。
			return runLaunch(argv[1:])
		}
	}
	return runLaunch(argv)
}

// runLaunch 实现"能当主实例就当主实例，否则做第二实例转交"的分流。
func runLaunch(argv []string) int {
	rest, jsonOut, timeoutMS := handoff.StripGlobalFlags(argv)
	cwd, _ := os.Getwd()
	home := handoff.HomeDir()

	app := api.New(api.DefaultOptions())
	disp := handoff.NewDispatcher(app.Windows, handoff.DefaultAllowExt)
	handler := disp.Handle
	if os.Getenv("GODESKTOP_STUCK") == "1" {
		// 测试钩子：主实例处理器卡死，用于验证第二实例超时报错退出。
		handler = func(req handoff.Request) handoff.Receipt {
			time.Sleep(10 * time.Second)
			return disp.Handle(req)
		}
	}

	srv, err := handoff.AcquirePrimary(home, handler)
	if err == nil {
		return runAsPrimary(srv, app, disp, rest, cwd, jsonOut)
	}
	if !errors.Is(err, handoff.ErrLocked) {
		fmt.Fprintf(os.Stderr, "godesktop: 初始化单实例失败（家目录 %s）: %v\n", home, err)
		return exitUnexpected
	}
	return runAsSecondary(home, rest, cwd, timeoutMS, jsonOut)
}

// runAsPrimary 运行主实例：服务转交通道、处理首次启动参数、等待退出信号。
func runAsPrimary(srv *handoff.Server, app *api.App, disp *handoff.Dispatcher,
	rest []string, cwd string, jsonOut bool) int {
	go func() {
		if err := srv.Serve(); err != nil && !errors.Is(err, net.ErrClosed) {
			fmt.Fprintf(os.Stderr, "godesktop: 转交通道异常: %v\n", err)
		}
	}()
	fmt.Fprintf(os.Stdout, "godesktop: 主实例已就绪 socket=%s\n", srv.Addr())

	// 第一次启动就带文件参数：本进程即主实例，直接派发，不经过 socket。
	if len(rest) > 0 {
		req := handoff.ParseArgs(rest, cwd)
		rec := disp.Handle(req)
		printReceipt(os.Stdout, rec, jsonOut, "首次启动参数已处理")
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	<-ctx.Done()

	fmt.Fprintln(os.Stderr, "godesktop: 收到退出信号，进入排空并释放单实例锁…")
	app.Life.BeginDrain()
	app.Life.Save(api.State{Windows: app.Windows.Snapshot(), LastMsg: "handoff-primary-shutdown"})
	_ = srv.Close()
	return exitOK
}

// runAsSecondary 是第二次启动：发送转交请求，必须拿到回执或明确超时失败。
func runAsSecondary(home string, rest []string, cwd string, timeoutMS int, jsonOut bool) int {
	timeout := handoff.DefaultTimeout
	if env := os.Getenv("GODESKTOP_HANDOFF_TIMEOUT_MS"); env != "" {
		if ms, err := strconv.Atoi(env); err == nil && ms > 0 {
			timeout = time.Duration(ms) * time.Millisecond
		}
	}
	if timeoutMS > 0 {
		timeout = time.Duration(timeoutMS) * time.Millisecond
	}

	req := handoff.ParseArgs(rest, cwd)
	rec, err := handoff.Send(context.Background(), handoff.SocketPath(home), req, timeout)
	if err != nil {
		if errors.Is(err, model.ErrTimeout) {
			fmt.Fprintf(os.Stderr,
				"godesktop: 转交超时（%s 内无回执）：主实例可能卡住，参数未送达。请求 ID=%s\n",
				timeout, req.ID)
			fmt.Fprintf(os.Stderr, "  未送达参数: %v（cwd=%s）\n", rest, cwd)
			return exitTimeout
		}
		fmt.Fprintf(os.Stderr, "godesktop: 转交失败，参数未送达: %v\n", err)
		fmt.Fprintf(os.Stderr, "  请求 ID=%s，参数: %v（cwd=%s）\n", req.ID, rest, cwd)
		return exitHandoff
	}

	printReceipt(os.Stdout, *rec, jsonOut, "已转交主实例")
	if !rec.OK {
		fmt.Fprintf(os.Stderr, "godesktop: 主实例回执报告处理失败: %s（请求 %s）\n", rec.Err, rec.ID)
		return exitHandoff
	}
	return exitOK
}

// printReceipt 输出回执：--json 时输出完整 JSON（供脚本/评测解析），
// 否则输出逐条人类可读明细。
func printReceipt(w io.Writer, rec handoff.Receipt, jsonOut bool, prefix string) {
	if jsonOut {
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		_ = enc.Encode(rec)
		return
	}
	fmt.Fprintf(w, "%s：请求 %s action=%s ok=%v", prefix, rec.ID, rec.Action, rec.OK)
	if rec.Cached {
		fmt.Fprint(w, "（幂等缓存命中）")
	}
	fmt.Fprintln(w)
	for _, it := range rec.Items {
		fmt.Fprintf(w, "  - [%s] %s", it.Status, it.Input)
		if it.Target != "" && it.Target != it.Input {
			fmt.Fprintf(w, " -> %s", it.Target)
		}
		if it.Window != "" {
			fmt.Fprintf(w, "  窗口=%s", it.Window)
		}
		if it.Reason != "" {
			fmt.Fprintf(w, "  原因=%s", it.Reason)
		}
		fmt.Fprintln(w)
	}
	if rec.Err != "" {
		fmt.Fprintf(w, "  派发错误: %s\n", rec.Err)
	}
}

func printUsage(w io.Writer) {
	fmt.Fprint(w, `godesktop — 桌面骨架（窗口栈 / IPC 配对 / 托盘 / 生命周期 / 单实例转交）

用法:
  godesktop demo                          运行骨架内置演示
  godesktop serve                         显式以主实例常驻并监听转交通道
  godesktop [选项] [文件|目录|godesktop://URI ...]
                                          首次启动：本进程即主实例并打开参数；
                                          已有主实例：经 Unix socket 转交并等待回执
  godesktop version | help

转交选项:
  --json                                  以 JSON 输出回执
  --handoff-timeout-ms=<毫秒>             等待回执超时（默认 2500；
                                          环境变量 GODESKTOP_HANDOFF_TIMEOUT_MS）

环境:
  GODESKTOP_HOME            单实例锁与 handoff.sock 目录（默认 ~/.cache/godesktop）
  GODESKTOP_STUCK=1         测试钩子：主实例处理器卡住，验证第二实例超时退出

退出码:
  0 成功（含回执中逐条 rejected/missing 的业务结果）
  2 用法错误
  3 转交失败 / 主实例回执报告失败（参数未确认送达）
  4 转交超时（主实例卡住，第二实例报错退出）
`)
}

// runDemo 保留 initial import 的演示输出，`make test` 与 README 文档依赖它。
func runDemo() {
	app := api.New(api.DefaultOptions())
	app.Windows.Open(api.Window{ID: "main", Title: "主页", Bounds: api.Rect{X: 100, Y: 100, W: 800, H: 600}})
	app.Windows.Open(api.Window{ID: "prefs", Title: "设置", Bounds: api.Rect{X: 3000, Y: 2000, W: 400, H: 300}})
	fmt.Println("top:", app.Windows.Top())
	snap := app.Windows.Snapshot()
	for _, w := range snap {
		fmt.Printf("  %s z=%d bounds=%v\n", w.ID, w.Z, w.Bounds)
	}

	_ = app.IPC.Register("ping", func(p string) (string, error) { return "pong:" + p, nil })
	out, err := app.IPC.Call("ping", "hi")
	fmt.Println("ipc:", out, err)

	menu := api.NewTray([]api.TrayItem{{ID: "open", Label: "打开", Enabled: true}, {ID: "exit", Label: "退出", Enabled: true}})
	menu.Rule(func(it api.TrayItem) bool { return it.ID != "exit" })
	fmt.Println("tray enabled:", menu.Enabled(), "check:", menu.SetChecked("open", true))

	plan := api.Plan{Version: "1.2.0", Percent: 10}
	fmt.Println("offer:", plan.ShouldOffer("user-1"), "decide:", api.DecideUpdate(1, 5, &plan), "percent:", plan.Percent)
}
