// Command strategyreport 用固定语料核对每种同名策略下的覆盖次数与确认率，
// 输出 Markdown 表格（go run ./cmd/strategyreport）。
package main

import (
	"fmt"
	"os"

	"godesktop/internal/dropzone"
)

func main() {
	rep := dropzone.BuildReport()
	if len(os.Args) > 1 && os.Args[1] == "--json" {
		fmt.Println(rep.RenderMarkdown())
		return
	}
	fmt.Print(rep.RenderMarkdown())
}
