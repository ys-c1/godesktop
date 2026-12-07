package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"

	"godesktop/api"
	"godesktop/internal/crashreport"
)

func main() {
	args := os.Args[1:]
	cmd := "demo"
	if len(args) > 0 {
		cmd = args[0]
		args = args[1:]
	}

	switch cmd {
	case "demo":
		runDemo()
	case "crash-evidence":
		runCrashEvidence(args)
	case "redact-preview":
		runRedactPreview(args)
	case "help", "-h", "--help":
		usage(os.Stdout)
	default:
		fmt.Fprintf(os.Stderr, "未知子命令 %q\n\n", cmd)
		usage(os.Stderr)
		os.Exit(2)
	}
}

func usage(w *os.File) {
	fmt.Fprintln(w, "usage: godesktop <command> [args]")
	fmt.Fprintln(w, "")
	fmt.Fprintln(w, "commands:")
	fmt.Fprintln(w, "  demo                         运行原有桌面骨架演示")
	fmt.Fprintln(w, "  crash-evidence [outdir]      生成脱敏两版/台账/审计/报告到 outdir（默认 artifacts/crash-redaction）")
	fmt.Fprintln(w, "  redact-preview <raw.json> [redacted.json]")
	fmt.Fprintln(w, "                               上传前本地预览脱敏结果；预览失败退出码 3")
}

// runDemo 保持初始演示行为与输出不变。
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

// runCrashEvidence 生成完整证据产物并打印结论；闸门/核对不过则非零退出。
func runCrashEvidence(args []string) {
	dir := "artifacts/crash-redaction"
	if len(args) > 0 {
		dir = args[0]
	}
	repoRoot := crashreport.FindRepoRoot(".")
	roots := crashreport.Roots{RepoRoot: repoRoot}
	opt := crashreport.DefaultOptions()

	ev, sum, err := crashreport.WriteEvidence(dir, opt, roots)
	if err != nil {
		fmt.Fprintln(os.Stderr, "生成证据失败:", err)
		os.Exit(1)
	}
	fmt.Println(ev.Census.Headline)
	fmt.Printf("全量 JSON 叶子：%d，敏感实例 %d（%.1f%%）\n", sum.LeafTotal, sum.LeafSensitive, 100*float64(sum.LeafSensitive)/float64(sum.LeafTotal))
	fmt.Printf("残留泄漏命中：%d；预览闸门：%s；源码坐标核对：%d/%d\n",
		sum.ResidualLeaks, gateCN(sum.PreviewOK), sum.LocationsOK, sum.LocationsTotal)
	fmt.Println("产物目录:", sum.Dir)
	for name, path := range ev.Files {
		fmt.Printf("  - %s -> %s\n", name, path)
	}
	if !sum.PreviewOK || sum.LocationsOK != sum.LocationsTotal {
		fmt.Fprintln(os.Stderr, "证据校验未通过：预览闸门或坐标核对失败，请查看 REPORT.md / preview.txt")
		os.Exit(1)
	}
	fmt.Println("OK：脱敏证据生成并自检通过。")
}

// runRedactPreview 读取一份原始转储 JSON，脱敏并本地预览；可选写出脱敏版。
func runRedactPreview(args []string) {
	if len(args) < 1 {
		usage(os.Stderr)
		os.Exit(2)
	}
	rawPath := args[0]
	data, err := os.ReadFile(rawPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "读取转储失败:", err)
		os.Exit(1)
	}
	var raw crashreport.Report
	if err := json.Unmarshal(data, &raw); err != nil {
		fmt.Fprintln(os.Stderr, "转储 JSON 解析失败:", err)
		os.Exit(2)
	}

	opt := crashreport.DefaultOptions()
	if root := crashreport.FindRepoRoot("."); root != "" {
		opt.ProjectRoots = []string{root}
	}
	red, audit := crashreport.Sanitize(&raw, opt)
	pr := crashreport.Preview(&raw, red, audit)
	audit.Preview = pr

	fmt.Print(crashreport.RenderPreview(pr, red))

	if len(args) >= 2 {
		outPath := args[1]
		var buf bytes.Buffer
		enc := json.NewEncoder(&buf)
		enc.SetEscapeHTML(false)
		enc.SetIndent("", "  ")
		if err := enc.Encode(red); err != nil {
			fmt.Fprintln(os.Stderr, "序列化脱敏结果失败:", err)
			os.Exit(1)
		}
		if err := os.WriteFile(outPath, buf.Bytes(), 0o644); err != nil {
			fmt.Fprintln(os.Stderr, "写出脱敏结果失败:", err)
			os.Exit(1)
		}
		fmt.Fprintf(os.Stderr, "脱敏版已写出：%s\n", outPath)
	}
	if !pr.OK {
		fmt.Fprintln(os.Stderr, "预览未通过，已阻止上传。")
		os.Exit(3)
	}
}

func gateCN(ok bool) string {
	if ok {
		return "通过"
	}
	return "未通过"
}
