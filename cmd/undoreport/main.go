// Command undoreport 运行“可撤销 vs 不可撤销”投放对照实验，
// 在真实临时文件树上核对撤销成功率与磁盘占用差值，并写出 Markdown/JSON 报告。
//
//	go run ./cmd/undoreport [-n 1000] [-seed 20261208] [-ratio 0.43]
//	                        [-work artifacts/undo-audit-work] [-out artifacts/undo-report]
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"godesktop/internal/dropzone"
)

func main() {
	work := flag.String("work", "artifacts/undo-audit-work", "对照实验的工作根目录（每次运行前清空）")
	out := flag.String("out", "artifacts/undo-report", "报告输出路径前缀（生成 .md 与 .json）")
	n := flag.Int("n", 1000, "语料事故数")
	seed := flag.Int64("seed", 20261208, "场景随机种子")
	ratio := flag.Float64("ratio", 0.43, "同名覆盖占比（对齐现场四成三）")
	ttlHours := flag.Duration("ttl", 24*time.Hour, "撤销窗口")
	flag.Parse()

	absWork, err := filepath.Abs(*work)
	if err != nil {
		fatal(err)
	}
	absOut, err := filepath.Abs(*out)
	if err != nil {
		fatal(err)
	}
	// 工作目录是本命令生成物，清空以保证磁盘核算不受历史运行污染。
	if err := os.RemoveAll(absWork); err != nil {
		fatal(err)
	}

	cmp, err := dropzone.RunComparison(dropzone.AuditConfig{
		Root:           absWork,
		Files:          *n,
		Seed:           *seed,
		OverwriteRatio: *ratio,
		TTL:            *ttlHours,
	})
	if err != nil {
		fatal(err)
	}

	jsonPath, mdPath, err := dropzone.WriteReports(cmp, absOut)
	if err != nil {
		fatal(err)
	}

	fmt.Printf("== 投放撤销对照（n=%d seed=%d 覆盖=%.1f%% TTL=%s）==\n",
		cmp.Files, cmp.Seed, cmp.OverwriteRatio*100, cmp.TTL)
	fmt.Printf("不可撤销版：恢复 %d / 失败 %d，成功率 %.1f%%，失败率 %.1f%%\n",
		cmp.Legacy.Restored, cmp.Legacy.Failed, cmp.Legacy.SuccessRate*100, cmp.Legacy.FailRate*100)
	fmt.Printf("可撤销版　：恢复 %d / 失败 %d，成功率 %.1f%%\n",
		cmp.Revocable.Restored, cmp.Revocable.Failed, cmp.Revocable.SuccessRate*100)
	fmt.Printf("差值：成功率 %+.1f 个百分点；撤销保留物 %d 字节（TTL 后回收 %d）\n",
		cmp.SuccessRateDelta*100, cmp.DiskDeltaBytes, cmp.ReclaimedBytes)
	for _, ch := range cmp.Checks {
		mark := "PASS"
		if !ch.OK {
			mark = "FAIL"
		}
		fmt.Printf("  [%s] %s — %s\n", mark, ch.Name, ch.Detail)
	}
	fmt.Printf("报告：%s\n      %s\n", mdPath, jsonPath)

	if !cmp.AllChecksOK() {
		os.Exit(1)
	}
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "undoreport: ", err)
	os.Exit(2)
}
