// Command snapshot-check 跑窗口快照“有无校验”两版对照实验，
// 把结构化结果落盘到 artifacts/snapshot/result.json，并在终端打印对照表。
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"godesktop/internal/window"
)

func main() {
	outDir := "artifacts/snapshot"
	if len(os.Args) > 1 {
		outDir = os.Args[1]
	}

	report := window.RunExperiment()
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
}
