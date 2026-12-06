package handoff

import (
	"net/url"
	"os"
	"path/filepath"
	"testing"

	"godesktop/internal/model"
	"godesktop/internal/window"
)

// newProofDispatcher 用真实窗口管理器与台账夹具建派发器。
func newProofDispatcher(t *testing.T, root string) *Dispatcher {
	t.Helper()
	if err := PrepareFixtures(root); err != nil {
		t.Fatalf("准备夹具: %v", err)
	}
	return NewDispatcher(window.New(model.Rect{X: 0, Y: 0, W: 1920, H: 1080}), nil)
}

func itemByStatus(rec Receipt, status string) *ItemResult {
	for i := range rec.Items {
		if rec.Items[i].Status == status {
			return &rec.Items[i]
		}
	}
	return nil
}

// TestWitnessPathsRequired 证明：缺少 Paths，文件关联/命令行带文件类
// 打开方式没有任何目标可开，回执只剩激活项。
func TestWitnessPathsRequired(t *testing.T) {
	root := t.TempDir()
	d := newProofDispatcher(t, root)
	pdf := filepath.Join(root, "invoices", "2026-11.pdf")

	// 完整参数：Paths 携带绝对路径 -> 文件被打开并落到主窗口。
	full := d.Handle(Request{ID: "w-paths-full", Action: ActionOpen, Paths: []string{pdf}})
	if it := itemByStatus(full, "opened"); it == nil || it.Window != "main" {
		t.Fatalf("带 Paths 应在主窗口打开文件，回执=%+v", full.Items)
	}

	// 同一类启动若转交集合里少了 Paths（例如只转交了动作），
	// 主实例只能激活主窗口，文件根本不会被打开。
	d2 := NewDispatcher(window.New(model.Rect{W: 1920, H: 1080}), nil)
	missing := d2.Handle(Request{ID: "w-paths-gone", Action: ActionOpen})
	if len(missing.Items) != 1 || missing.Items[0].Kind != "activate" {
		t.Fatalf("少了 Paths 应退化为纯激活，回执=%+v", missing.Items)
	}
	for _, w := range d2.Wins.Snapshot() {
		if w.Kind == "file" {
			t.Fatalf("少了 Paths 不应打开任何文件窗口，却有 %+v", w)
		}
	}
}

// TestWitnessCWDRequired 证明：相对路径打开方式（终端启动、部分文件管理器）
// 依赖 CWD；同一条 "report.pdf" 带 CWD 能解析到夹具文件，不带 CWD 则缺失。
func TestWitnessCWDRequired(t *testing.T) {
	root := t.TempDir()
	d := newProofDispatcher(t, root)
	docs := filepath.Join(root, "docs")
	wantTarget := filepath.Join(docs, "report.pdf")

	// 真实 CLI 路径：ParseArgs 保留相对 Paths，CWD 取第二实例 os.Getwd。
	req := ParseArgs([]string{"report.pdf"}, docs)
	rec := d.Handle(req)
	it := itemByStatus(rec, "opened")
	if it == nil {
		t.Fatalf("带 CWD 的相对路径应打开，回执=%+v", rec.Items)
	}
	if it.Target != wantTarget {
		t.Fatalf("应按 CWD 解析为 %s，实为 %s", wantTarget, it.Target)
	}
	if _, err := os.Stat(wantTarget); err != nil {
		t.Fatalf("解析目标应真实存在: %v", err)
	}

	// 反证：转交载荷少了 CWD 字段（或共享文件方案只抄了 argv），
	// 同一个相对 token 被解析到主实例进程目录 -> 文件不存在 -> missing。
	d2 := NewDispatcher(window.New(model.Rect{W: 1920, H: 1080}), nil)
	bad := d2.Handle(Request{ID: "w-cwd-gone", Action: ActionOpen, Paths: []string{"report.pdf"}})
	mi := itemByStatus(bad, "missing")
	if mi == nil {
		t.Fatalf("缺少 CWD 时相对路径应判定 missing，回执=%+v", bad.Items)
	}
	if mi.Target != "report.pdf" {
		t.Fatalf("CWD 为空时目标应退化为裸相对路径，实为 %q", mi.Target)
	}
}

// TestWitnessActionRequired 证明：--new-window 打开方式依赖 Action 字段；
// 只转交 Paths（动作被丢掉）会退化为在主窗口打开，新窗口语义失效。
func TestWitnessActionRequired(t *testing.T) {
	root := t.TempDir()
	pdf := filepath.Join(root, "invoices", "2026-11.pdf")

	// 完整：ParseArgs 从 --new-window 得到 Action=new-window。
	dNew := newProofDispatcher(t, root)
	reqNew := ParseArgs([]string{"--new-window", pdf}, "/")
	if reqNew.Action != ActionNewWindow {
		t.Fatalf("前置解析应得到 new-window")
	}
	recNew := dNew.Handle(reqNew)
	wantWin := "file:" + hashOf(pdf)
	if top := dNew.Wins.(*window.Manager).Top(); top != wantWin {
		t.Fatalf("new-window 后顶层应为独立窗口 %s，实为 %s；回执=%+v", wantWin, top, recNew.OpenedWindows)
	}
	found := false
	for _, w := range dNew.Wins.Snapshot() {
		if w.ID == wantWin && w.Kind == "file" {
			found = true
		}
	}
	if !found {
		t.Fatalf("应存在独立文件窗口 %s，快照=%+v", wantWin, dNew.Wins.Snapshot())
	}

	// 反证：载荷只有 Paths、Action 缺失（零值按 open 处理）-> 复用 main。
	dOpen := NewDispatcher(window.New(model.Rect{W: 1920, H: 1080}), nil)
	recOpen := dOpen.Handle(Request{ID: "w-action-gone", Paths: []string{pdf}})
	if top := dOpen.Wins.(*window.Manager).Top(); top != "main" {
		t.Fatalf("Action 丢失时应落入主窗口 main，实为 %s", top)
	}
	for _, w := range dOpen.Wins.Snapshot() {
		if w.ID == wantWin {
			t.Fatalf("Action 丢失不应创建独立新窗口 %s", wantWin)
		}
	}
	if it := itemByStatus(recOpen, "opened"); it == nil || it.Window != "main" {
		t.Fatalf("退化打开应落在 main，回执=%+v", recOpen.Items)
	}

	// --activate 同样依赖 Action：缺动作时带空 Paths 的请求只会按 open 处理
	// （无目标 -> 激活 main），这里直接验证 activate 显式置顶语义。
	dAct := NewDispatcher(window.New(model.Rect{W: 1920, H: 1080}), nil)
	dAct.Handle(Request{ID: "act-seed", Action: ActionOpen, Paths: []string{pdf}}) // 先开 main
	// 造一个新窗口在顶层，再 activate 应把 main 拉回顶层。
	dAct.Handle(Request{ID: "act-new", Action: ActionNewWindow, Paths: []string{filepath.Join(root, "photos", "cover.jpg")}})
	if top := dAct.Wins.(*window.Manager).Top(); top == "main" {
		t.Fatal("前置条件：新窗口应在顶层")
	}
	recAct := dAct.Handle(Request{ID: "w-activate", Action: ActionActivate})
	if dAct.Wins.(*window.Manager).Top() != "main" {
		t.Fatalf("activate 应置顶 main，回执=%+v", recAct.Items)
	}
}

// TestWitnessURIsRequired 证明：godesktop:// 深链打开方式依赖 URIs 字段/
// 协议分类；深链 token 若被当成普通路径会 stat 失败。
func TestWitnessURIsRequired(t *testing.T) {
	root := t.TempDir()
	d := newProofDispatcher(t, root)
	target := filepath.Join(root, "deep", "notice.pdf")
	uri := "godesktop://open?path=" + url.QueryEscape(target)

	rec := d.Handle(Request{ID: "w-uri-full", Action: ActionOpen, URIs: []string{uri}})
	it := itemByStatus(rec, "opened")
	if it == nil || it.Target != target || it.Kind != "uri" {
		t.Fatalf("完整 URIs 应解析深链并打开目标，回执=%+v", rec.Items)
	}

	// 反证一：URIs 字段缺失 -> 没有任何深链被处理。
	d2 := NewDispatcher(window.New(model.Rect{W: 1920, H: 1080}), nil)
	rec2 := d2.Handle(Request{ID: "w-uri-gone", Action: ActionOpen})
	if len(rec2.Items) != 1 || rec2.Items[0].Kind != "activate" {
		t.Fatalf("少了 URIs 深链类打开失效，回执=%+v", rec2.Items)
	}

	// 反证二：没有 URI 分类，深链串被塞进 Paths -> 当作文件 stat -> missing。
	d3 := NewDispatcher(window.New(model.Rect{W: 1920, H: 1080}), nil)
	rec3 := d3.Handle(Request{ID: "w-uri-as-path", Action: ActionOpen, Paths: []string{uri}})
	if mi := itemByStatus(rec3, "missing"); mi == nil {
		t.Fatalf("深链被当路径应 missing，回执=%+v", rec3.Items)
	}
}

// TestDispatcherPolicyAndDirectory 覆盖白名单拒绝、目录打开与缺失文件。
func TestDispatcherPolicyAndDirectory(t *testing.T) {
	root := t.TempDir()
	d := newProofDispatcher(t, root)

	// L13：c.txt 不在白名单 -> rejected 且带原因；png/jpg opened。
	rec := d.Handle(ParseArgs([]string{"a.png", "b.jpg", "c.txt"}, filepath.Join(root, "batch")))
	var opened, rejected int
	var rejectReason string
	for _, it := range rec.Items {
		switch it.Status {
		case "opened":
			opened++
		case "rejected":
			rejected++
			rejectReason = it.Reason
		}
	}
	if opened != 2 || rejected != 1 || rejectReason == "" {
		t.Fatalf("批量判定应为 2 开 1 拒且有原因，实际 opened=%d rejected=%d reason=%q items=%+v",
			opened, rejected, rejectReason, rec.Items)
	}

	// L14：目录 -> dir:<hash> 窗口。
	recDir := d.Handle(Request{ID: "dir", Action: ActionOpen, Paths: []string{filepath.Join(root, "project")}})
	di := itemByStatus(recDir, "opened")
	if di == nil || di.Kind != "dir" || len(di.Window) == 0 || di.Window[:4] != "dir:" {
		t.Fatalf("目录应开文件夹窗口，回执=%+v", recDir.Items)
	}

	// 不存在的路径 -> missing，且回执 OK 仍为 true（通道成功，业务逐条上报）。
	recMiss := d.Handle(Request{ID: "miss", Action: ActionOpen, Paths: []string{filepath.Join(root, "nope.pdf")}})
	if recMiss.OK != true || itemByStatus(recMiss, "missing") == nil {
		t.Fatalf("缺失文件应逐条 missing 且回执整体 OK，回执=%+v", recMiss)
	}

	// 未知 action -> 回执 OK=false（派发级失败必须能被第二实例识别）。
	recBad := d.Handle(Request{ID: "bad-action", Action: "frobnicate"})
	if recBad.OK || recBad.Err == "" {
		t.Fatalf("未知 action 应 OK=false 并带错误，回执=%+v", recBad)
	}
}
