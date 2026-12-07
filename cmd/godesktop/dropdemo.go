package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"godesktop/api"
	"godesktop/internal/dropzone"
	"godesktop/internal/recycle"
)

// runDropDemo 在临时工作区里完整演练同名策略链路：
//  1. 三个同名文件首次投放 → 无记忆，IPC 返回 NeedDecision（不静默覆盖）；
//  2. 模拟对话框选择“自动改名并记住” → 三份全部保留；
//  3. 第二批同名文件 → 凭记忆零弹窗自动改名；
//  4. 显式覆盖一次 → 旧文件进回收目录 → 通过 recycle.restore 一键找回；
//  5. 回收窗口已在窗口栈中打开（对应界面里的“回收目录”面板）。
func runDropDemo() error {
	root, err := os.MkdirTemp("", "godesktop-drop-")
	if err != nil {
		return err
	}
	// 演示目录保留在磁盘上，路径打印出来供查看。
	dataDir := filepath.Join(root, "data")
	target := filepath.Join(dataDir, "inbox")

	app := api.New(api.Options{IPCTimeoutMS: 2000, ScreenW: 1280, ScreenH: 800, DataDir: dataDir})
	if app.DropErr != nil {
		return app.DropErr
	}
	if err := app.RegisterDropIPC(); err != nil {
		return err
	}
	// 回收窗口（窗口栈中的一个面板），渲染层订阅 recycle.list 渲染条目与“找回”按钮。
	app.Windows.Open(api.Window{ID: "recycle", Title: "回收目录 · 一键找回", Kind: "recycle-panel",
		Bounds: api.Rect{X: 200, Y: 120, W: 560, H: 420}})

	mkSrc := func(group, name, content string) string {
		p := filepath.Join(root, "src", group, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			panic(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			panic(err)
		}
		return p
	}

	section := func(s string) { fmt.Printf("\n=== %s ===\n", s) }

	section("场景 0：事故复刻——三个来自不同目录的同名文件 合影.jpg")
	a := mkSrc("a", "合影.jpg", "我是第一个副本 A，不该被吞掉")
	b := mkSrc("b", "合影.jpg", "我是第二个副本 B")
	c := mkSrc("c", "合影.jpg", "我是第三个副本 C")
	fmt.Println("源文件：")
	for _, p := range []string{a, b, c} {
		fmt.Println("  ", p)
	}

	section("场景 1：首次投放且无策略记忆 → 系统必须询问，拒绝静默覆盖")
	_, err = ipcJSON(app, "drop.run", map[string]any{"sources": []string{a, b, c}})
	if errors.Is(err, dropzone.ErrNeedDecision) {
		fmt.Println("  IPC 返回 ErrNeedDecision：", err.Error())
		fmt.Println("  → 界面弹出同名策略对话框（本次演示由脚本代答）")
	} else if err != nil {
		return fmt.Errorf("预期 NeedDecision，实际：%w", err)
	} else {
		return errors.New("无记忆时必须返回 NeedDecision")
	}
	if names := dirNames(target); len(names) != 0 {
		return fmt.Errorf("待决策期间目标目录应为空，实际 %v", names)
	}
	fmt.Println("  目标目录在决策前没有任何文件落地 ✓")

	section("场景 2：用户选择「自动改名」并勾选记住")
	out, err := ipcJSON(app, "drop.run", map[string]any{
		"sources": []string{a, b, c}, "strategy": string(dropzone.StrategyRename), "remember": true,
	})
	if err != nil {
		return err
	}
	var rep dropzone.Report
	if err := json.Unmarshal(out, &rep); err != nil {
		return err
	}
	fmt.Printf("  计数：投放 %d，直接放入 %d，改名 %d，覆盖 %d，跳过 %d\n",
		rep.Counts.Total, rep.Counts.Place, rep.Counts.Rename, rep.Counts.Replace, rep.Counts.Skip)
	printTargetTree(target)

	section("场景 3：第二批三个同名 季度报表.xlsx——凭记忆零弹窗")
	d := mkSrc("d", "季度报表.xlsx", "Q1")
	e := mkSrc("e", "季度报表.xlsx", "Q2")
	f := mkSrc("f", "季度报表.xlsx", "Q3")
	out, err = ipcJSON(app, "drop.run", map[string]any{"sources": []string{d, e, f}})
	if err != nil {
		return err
	}
	if err := json.Unmarshal(out, &rep); err != nil {
		return err
	}
	fmt.Printf("  计数：改名 %d，覆盖 %d（没有任何询问返回）\n", rep.Counts.Rename, rep.Counts.Replace)
	polOut, _ := app.IPC.Call("drop.policy.get", "")
	var pol dropzone.Policy
	_ = json.Unmarshal([]byte(polOut), &pol)
	fmt.Printf("  已记住策略：%s（remember=%v）\n", pol.Strategy.Label(), pol.Remember)
	printTargetTree(target)

	section("场景 4：显式覆盖 notes.md——旧文件先进回收目录，窗口一键找回")
	noteTarget := filepath.Join(target, "notes.md")
	if err := os.WriteFile(noteTarget, []byte("这是旧版笔记，覆盖前必须保住我\n"), 0o644); err != nil {
		return err
	}
	noteNew := mkSrc("g", "notes.md", "这是新版笔记内容\n")
	out, err = ipcJSON(app, "drop.run", map[string]any{
		"sources": []string{noteNew}, "strategy": string(dropzone.StrategyOverwrite),
	})
	if err != nil {
		return err
	}
	if err := json.Unmarshal(out, &rep); err != nil {
		return err
	}
	if rep.Counts.Replace != 1 || len(rep.Entries) != 1 {
		return fmt.Errorf("应覆盖 1 次并回收 1 件，got %+v entries=%d", rep.Counts, len(rep.Entries))
	}
	fmt.Printf("  覆盖完成；旧件已移入回收：%s\n", rep.Entries[0].ID)

	listOut, err := app.IPC.Call("recycle.list", "")
	if err != nil {
		return err
	}
	var list struct {
		Entries []recycle.Entry `json:"entries"`
	}
	if err := json.Unmarshal([]byte(listOut), &list); err != nil {
		return err
	}
	fmt.Printf("  回收窗口（窗口栈 Top=%s）列出 %d 条：\n", app.Windows.Top(), len(list.Entries))
	for _, e := range list.Entries {
		fmt.Printf("    - %s  原名=%s  回收于=%s\n", e.ID, e.Name, e.RecycledAt.Format("15:04:05"))
	}

	// 模拟用户在回收窗口点击该条目的“找回”按钮。
	rid := rep.Entries[0].ID
	restOut, err := app.IPC.Call("recycle.restore", `{"id":"`+rid+`"}`)
	if err != nil {
		return err
	}
	var restored struct {
		Path string `json:"path"`
	}
	if err := json.Unmarshal([]byte(restOut), &restored); err != nil {
		return err
	}
	oldContent, err := os.ReadFile(restored.Path)
	if err != nil {
		return err
	}
	fmt.Printf("  点击「找回」→ 旧件恢复到：%s\n", restored.Path)
	fmt.Printf("  找回内容：%s", strings.TrimSpace(string(oldContent)))
	cur, _ := os.ReadFile(noteTarget)
	fmt.Printf("  当前位置 notes.md 内容：%s", strings.TrimSpace(string(cur)))

	section("完成")
	fmt.Println("  工作区（含回收目录与策略记忆，可自行查看）：", root)
	fmt.Println("  策略核对表：go run ./cmd/strategyreport  或  godesktop report")
	return nil
}

// ipcJSON 用 JSON 载荷调用通道并返回原始回包。
func ipcJSON(app *api.App, channel string, payload any) ([]byte, error) {
	data, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	out, err := app.IPC.Call(channel, string(data))
	return []byte(out), err
}

func dirNames(dir string) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	sort.Strings(names)
	return names
}

func printTargetTree(target string) {
	names := dirNames(target)
	fmt.Printf("  目标目录 %s 现有 %d 个名字：\n", target, len(names))
	for _, n := range names {
		info, err := os.Stat(filepath.Join(target, n))
		size := int64(-1)
		if err == nil {
			size = info.Size()
		}
		fmt.Printf("    %-28s %4d B\n", n, size)
	}
}
