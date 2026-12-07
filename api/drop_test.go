package api

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"godesktop/internal/dropzone"
	"godesktop/internal/recycle"
)

// setupDropApp 装配一个带临时数据目录和 IPC 通道的 App。
func setupDropApp(t *testing.T) *App {
	t.Helper()
	app := New(Options{
		IPCTimeoutMS: 2000, ScreenW: 800, ScreenH: 600,
		DataDir: t.TempDir(),
	})
	if app.DropErr != nil {
		t.Fatalf("投放能力装配失败：%v", app.DropErr)
	}
	if app.Drop == nil || app.Recycle == nil {
		t.Fatal("DataDir 非空时应装配 Drop 与 Recycle")
	}
	if err := app.RegisterDropIPC(); err != nil {
		t.Fatal(err)
	}
	// 重复注册必须报错（通道唯一）。
	if err := app.RegisterDropIPC(); err == nil {
		t.Fatal("重复注册通道应失败")
	}
	return app
}

func ipcCall[T any](t *testing.T, app *App, channel, payload string) T {
	t.Helper()
	out, err := app.IPC.Call(channel, payload)
	if err != nil {
		t.Fatalf("IPC %s 失败：%v", channel, err)
	}
	var v T
	if err := json.Unmarshal([]byte(out), &v); err != nil {
		t.Fatalf("IPC %s 回包不是 JSON：%v\nout=%s", channel, err, out)
	}
	return v
}

func writeDropFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestIPCPolicyGetSet(t *testing.T) {
	app := setupDropApp(t)

	// 首次：无记忆。
	pol := ipcCall[dropzone.Policy](t, app, "drop.policy.get", "")
	if pol.Valid() {
		t.Fatalf("首次不应有有效记忆：%+v", pol)
	}

	// 设置并记住 rename。
	set := ipcCall[dropzone.Policy](t, app, "drop.policy.set",
		`{"strategy":"rename","remember":true}`)
	if set.Strategy != dropzone.StrategyRename || !set.Remember {
		t.Fatalf("策略设置回包不对：%+v", set)
	}
	got := ipcCall[dropzone.Policy](t, app, "drop.policy.get", "")
	if got.Strategy != dropzone.StrategyRename || !got.Remember {
		t.Fatalf("记忆应可读回：%+v", got)
	}

	// 非法策略被拒。
	if _, err := app.IPC.Call("drop.policy.set", `{"strategy":"always-overwrite"}`); err == nil {
		t.Fatal("非法策略应被 IPC 拒绝")
	}
}

func TestIPCDropNeedDecisionThenChooseAndRecycleRestore(t *testing.T) {
	app := setupDropApp(t)
	target := app.Drop.TargetDir()
	writeDropFile(t, filepath.Join(target, "报告.pdf"), "旧报告")
	srcDir := t.TempDir()
	src := filepath.Join(srcDir, "报告.pdf")
	writeDropFile(t, src, "新报告")

	// 1) 无记忆、未带策略：drop.run 返回 ErrNeedDecision（经 IPC 原样回传错误）。
	_, err := app.IPC.Call("drop.run", `{"sources":["`+src+`"]}`)
	if !errors.Is(err, dropzone.ErrNeedDecision) {
		t.Fatalf("应经 IPC 返回 NeedDecision，got %v", err)
	}

	// 2) drop.plan 能拿到冲突清单供对话框渲染。
	plan := ipcCall[dropzone.Plan](t, app, "drop.plan", `{"sources":["`+src+`"]}`)
	if len(plan.Asks) != 1 || plan.Counts.Ask != 1 {
		t.Fatalf("规划应含 1 个待确认冲突：%+v", plan.Counts)
	}
	if plan.Asks[0].Name != "报告.pdf" {
		t.Fatalf("冲突名不对：%+v", plan.Asks[0])
	}

	// 3) 用户在对话框选“覆盖”并记住：带 strategy/remember 再跑。
	run := ipcCall[dropzone.Report](t, app, "drop.run",
		`{"sources":["`+src+`"],"strategy":"overwrite","remember":true}`)
	if run.Counts.Replace != 1 || len(run.Entries) != 1 {
		t.Fatalf("应覆盖 1 次并产生 1 条回收：%+v entries=%d", run.Counts, len(run.Entries))
	}
	if got, _ := os.ReadFile(filepath.Join(target, "报告.pdf")); string(got) != "新报告" {
		t.Fatalf("目标应为新内容，got %q", got)
	}

	// 4) 回收窗口列出条目。
	list := ipcCall[recycleListResult](t, app, "recycle.list", "")
	if len(list.Entries) != 1 || list.Entries[0].Name != "报告.pdf" {
		t.Fatalf("回收列表不对：%+v", list.Entries)
	}
	var id string = list.Entries[0].ID

	// 5) 一键找回：原位置被新报告占用 → 落到带“恢复”后缀的路径，旧内容回来。
	restored := ipcCall[restoreResult](t, app, "recycle.restore", `{"id":"`+id+`"}`)
	if restored.Path == filepath.Join(target, "报告.pdf") {
		t.Fatal("原位置被占时恢复应改落点")
	}
	old, err := os.ReadFile(restored.Path)
	if err != nil || string(old) != "旧报告" {
		t.Fatalf("找回的旧报告内容不对：%s err=%v", old, err)
	}
	cur, _ := os.ReadFile(filepath.Join(target, "报告.pdf"))
	if string(cur) != "新报告" {
		t.Fatal("当前新报告不应被恢复操作破坏")
	}

	// 6) 记忆已生效：再来一个同名文件，不带策略也不弹窗，直接按记住的 overwrite 执行。
	src2Dir := t.TempDir()
	src2 := filepath.Join(src2Dir, "报告.pdf")
	writeDropFile(t, src2, "更新报告2")
	run2 := ipcCall[dropzone.Report](t, app, "drop.run", `{"sources":["`+src2+`"]}`)
	if run2.Counts.Replace != 1 {
		t.Fatalf("记忆 overwrite 应自动覆盖，got %+v", run2.Counts)
	}

	// recycle 包仅用于类型断言文档化：列表元素是 recycle.Entry。
	var _ recycle.Entry = list.Entries[0]
}
