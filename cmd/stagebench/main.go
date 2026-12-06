// Command stagebench 跑“就地覆盖 vs 暂存切换”两版并排故障注入对照实验，
// 打印对照表并把结构化结果落盘到 artifacts/staged-update/result.json。
//
// 用法：
//
//	go run ./cmd/stagebench [输出目录]
//	make stagebench
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"godesktop/internal/update"
)

func main() {
	outDir := "artifacts/staged-update"
	if len(os.Args) > 1 {
		outDir = os.Args[1]
	}

	report, err := update.RunCompare()
	if err != nil {
		fmt.Fprintln(os.Stderr, "对照实验失败:", err)
		os.Exit(1)
	}
	fmt.Print(report.FormatReport())

	if err := os.MkdirAll(outDir, 0o755); err != nil {
		fmt.Fprintln(os.Stderr, "创建输出目录失败:", err)
		os.Exit(1)
	}
	data, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		fmt.Fprintln(os.Stderr, "序列化结果失败:", err)
		os.Exit(1)
	}
	outPath := filepath.Join(outDir, "result.json")
	if err := os.WriteFile(outPath, data, 0o644); err != nil {
		fmt.Fprintln(os.Stderr, "写结果文件失败:", err)
		os.Exit(1)
	}
	fmt.Printf("\n结果已写入 %s\n", outPath)

	// 锚点不成立说明实现/语料被破坏，CI 应失败。
	if report.Naive.NoStart != 17 || report.Naive.NoStartRate != 0.17 ||
		report.Staged.NoStart != 0 || report.Rollback.Rate != 1.0 ||
		report.SwitchCrash.Rate != 1.0 || report.CrossVersion.StagingRemoved != 4 {
		fmt.Fprintln(os.Stderr, "锚点核对未通过，请检查实验语料与实现")
		os.Exit(2)
	}
}
