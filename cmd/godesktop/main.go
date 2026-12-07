// Command godesktop 是桌面骨架的命令行入口。
//
// 子命令：
//
//	godesktop demo                 走完整启动路径：先抢跨进程单实例锁，再跑演示
//	godesktop lock status          查看默认锁文件的持有者与存活状态
//	godesktop lock clear [--force] 手工清理残留锁（默认拒绝清理存活持有者）
//	godesktop lock hold [--path P] 持锁等待信号，用于手工复现崩溃/清理流程
//
// 锁文件默认在 $XDG_CONFIG_HOME/godesktop/instance.lock
// （Linux 上即 ~/.config/godesktop/instance.lock）。
// 崩溃残留的锁通常会被新进程凭 pid+启动时间+心跳自动接管；
// 极端情况下也可以直接删除该文件，无需重启系统：
//
//	rm -f ~/.config/godesktop/instance.lock
package main

import (
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"godesktop/api"
	"godesktop/internal/lifecycle"
)

func main() {
	if len(os.Args) < 2 {
		usage(os.Stderr)
		os.Exit(2)
	}
	var code int
	switch os.Args[1] {
	case "demo":
		code = runDemo(os.Args[2:])
	case "lock":
		code = runLock(os.Args[2:])
	case "help", "-h", "--help":
		usage(os.Stdout)
	default:
		fmt.Fprintf(os.Stderr, "未知命令 %q\n\n", os.Args[1])
		usage(os.Stderr)
		code = 2
	}
	os.Exit(code)
}

func usage(w *os.File) {
	fmt.Fprintln(w, "usage:")
	fmt.Fprintln(w, "  godesktop demo [--lock-path PATH]")
	fmt.Fprintln(w, "  godesktop lock status [--path PATH]")
	fmt.Fprintln(w, "  godesktop lock clear [--force] [--path PATH]")
	fmt.Fprintln(w, "  godesktop lock hold [--path PATH] [--duration DURATION]")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "默认锁路径：", lifecycle.DefaultLockPath())
	fmt.Fprintln(w, "手工清理：  rm -f", lifecycle.DefaultLockPath())
}

// runDemo 走一次完整启动路径：先抢单实例锁，抢不到就说明是谁占着并退出，绝不干等。
func runDemo(args []string) int {
	fs := flag.NewFlagSet("demo", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	lockPath := fs.String("lock-path", "", "单实例锁路径（空=默认配置目录）")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	opt := api.DefaultOptions()
	opt.LockPath = *lockPath
	app := api.New(opt)

	res := app.Life.TryStart()
	switch res.Verdict {
	case lifecycle.StartAlreadyRunning:
		fmt.Fprintf(os.Stderr, "已有实例在运行，应激活它的窗口后退出。\n持有者：%s\n", res.Holder.Describe())
		return 1
	case lifecycle.StartFailed:
		fmt.Fprintf(os.Stderr, "单实例锁不可用：%v\n", res.Err)
		fmt.Fprintf(os.Stderr, "可执行 `godesktop lock status` 查看，或 `godesktop lock clear` 手工清理；\n")
		fmt.Fprintf(os.Stderr, "也可直接删除锁文件：rm -f %s\n", lifecycle.DefaultLockPath())
		return 1
	}
	defer func() { _ = app.Life.Release() }()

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
	return 0
}

// runLock 处理 lock 子命令。
func runLock(args []string) int {
	if len(args) == 0 {
		usage(os.Stderr)
		return 2
	}
	sub := args[0]
	rest := args[1:]

	fs := flag.NewFlagSet("lock "+sub, flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	path := fs.String("path", lifecycle.DefaultLockPath(), "锁文件路径")
	force := fs.Bool("force", false, "强制清理（即使持有者仍存活）")
	duration := fs.Duration("duration", 10*time.Minute, "hold 子命令的持锁时长；0 表示直到收到信号")
	if err := fs.Parse(rest); err != nil {
		return 2
	}

	switch sub {
	case "status":
		s, err := api.LockStatus(*path)
		if err != nil {
			fmt.Fprintln(os.Stderr, "读取锁失败：", err)
			return 1
		}
		fmt.Printf("锁文件：%s\n状态：%s\n", *path, s)
		return 0

	case "clear":
		msg, err := api.ClearLock(*path, *force)
		if err != nil {
			fmt.Fprintln(os.Stderr, "清理失败：", err)
			if h, ierr := lifecycle.Inspect(*path); ierr == nil && h != nil {
				fmt.Fprintf(os.Stderr, "当前持有者：%s\n若确认它已卡死（崩溃残留/无响应），可加 --force，或直接 rm 该文件。\n", h.Describe())
			}
			return 1
		}
		fmt.Printf("锁文件：%s\n%s\n", *path, msg)
		return 0

	case "hold":
		return runHold(*path, *duration)

	case "help", "-h", "--help":
		usage(os.Stdout)
		return 0

	default:
		fmt.Fprintf(os.Stderr, "未知 lock 子命令 %q（可用：status | clear | hold）\n", sub)
		return 2
	}
}

// runHold 以生产路径持锁并阻塞，用于手工制造"存活持有者/崩溃残留"场景。
// 收到 SIGINT/SIGTERM 或到达 duration 时正常释放；被 SIGKILL 时锁文件残留，
// 正好用来验证新进程的存活检测接管与 `lock clear` / rm 清理。
func runHold(path string, d time.Duration) int {
	l := lifecycle.NewFileLock(lifecycle.LockOptions{Path: path})
	ok, h, err := l.Acquire()
	if !ok || err != nil {
		fmt.Fprintf(os.Stderr, "持锁失败：%v（持有者：%v）\n", err, h)
		return 3
	}
	fmt.Printf("ready path=%s pid=%d start_tick=%d\n", path, os.Getpid(), l.Owner().StartTick)
	// fmt 直接写 os.File（无用户态缓冲），重定向到管道/文件时 ready 行立即可见。

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	var timer <-chan time.Time
	if d > 0 {
		t := time.NewTimer(d)
		defer t.Stop()
		timer = t.C
	}
	select {
	case sig := <-stop:
		fmt.Fprintf(os.Stderr, "收到 %s，释放锁并退出\n", sig)
	case <-timer:
		fmt.Fprintln(os.Stderr, "持锁时长到达，释放锁并退出")
	}
	if err := l.Release(); err != nil {
		fmt.Fprintln(os.Stderr, "释放锁出错：", err)
		return 1
	}
	return 0
}
