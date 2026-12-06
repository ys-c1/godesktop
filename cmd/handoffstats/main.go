// Command handoffstats 对"带转交 vs 不带转交"做逐条统计：
// 用 handoff.BuildLedger 的 20 条第二次启动记录，在真实 Unix socket
// 通道 + 真实夹具文件上跑生产代码路径，产出：
//
//	artifacts/handoff-stats.md    逐条对照表与 60% 口径
//	artifacts/handoff-stats.json  机器可读全量结果
//
// 用法：go run ./cmd/handoffstats [-out artifacts] [-keep]
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"godesktop/internal/handoff"
	"godesktop/internal/model"
	"godesktop/internal/window"
)

type statsFile struct {
	GeneratedAt time.Time     `json:"generated_at"`
	Tally       handoff.Tally `json:"tally"`
	Rows        []handoff.Row `json:"rows"`
}

func main() {
	outDir := flag.String("out", "artifacts", "报告输出目录")
	keep := flag.Bool("keep", false, "保留临时夹具目录（打印路径）")
	timeoutMS := flag.Int("timeout-ms", 3000, "每条转交等待回执的超时毫秒")
	flag.Parse()

	if err := run(*outDir, *keep, time.Duration(*timeoutMS)*time.Millisecond); err != nil {
		fmt.Fprintln(os.Stderr, "handoffstats:", err)
		os.Exit(1)
	}
}

func run(outDir string, keep bool, timeout time.Duration) error {
	root, err := os.MkdirTemp("", "godesktop-ledger-*")
	if err != nil {
		return err
	}
	if keep {
		fmt.Println("夹具目录（保留）:", root)
	} else {
		defer os.RemoveAll(root)
	}

	if err := handoff.PrepareFixtures(root); err != nil {
		return fmt.Errorf("准备夹具: %w", err)
	}
	cases := handoff.BuildLedger(root)

	sock := filepath.Join(root, handoff.SocketName)
	disp := handoff.NewDispatcher(window.New(model.Rect{X: 0, Y: 0, W: 1920, H: 1080}), nil)
	srv, err := handoff.Listen(sock, disp.Handle)
	if err != nil {
		return err
	}
	go func() { _ = srv.Serve() }()
	defer srv.Close()

	rows := handoff.RunLedger(context.Background(), cases, sock, timeout)
	tally := handoff.TallyRows(rows)

	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return err
	}
	md := handoff.RenderStatsMarkdown(rows, tally)
	mdPath := filepath.Join(outDir, "handoff-stats.md")
	if err := os.WriteFile(mdPath, []byte(md), 0o644); err != nil {
		return err
	}

	jf := statsFile{GeneratedAt: time.Now(), Tally: tally, Rows: rows}
	jb, err := json.MarshalIndent(jf, "", "  ")
	if err != nil {
		return err
	}
	jsonPath := filepath.Join(outDir, "handoff-stats.json")
	if err := os.WriteFile(jsonPath, append(jb, '\n'), 0o644); err != nil {
		return err
	}

	fmt.Print(md)
	fmt.Printf("\n[handoffstats] 已写入 %s 与 %s\n", mdPath, jsonPath)

	// 口径自检：必须复现 12/20 = 60% 丢失、带转交 0 失败。
	if tally.BaselineLost != 12 || tally.BaselineLossRate != 0.6 {
		return fmt.Errorf("基线丢失口径异常: %+v", tally)
	}
	if tally.HandoffFailed != 0 {
		return fmt.Errorf("带转交存在失败记录: %+v", tally)
	}
	return nil
}
