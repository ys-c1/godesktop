package dropzone

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"time"
)

// RenderMarkdown 把两版对照结果渲染成可摊开核对的 Markdown 报告。
func RenderMarkdown(c *Comparison) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# 投放撤销能力对照报告（可撤销版 vs 不可撤销版）\n\n")
	fmt.Fprintf(&b, "- 生成时间：%s\n", c.GeneratedAt.Format(time.RFC3339))
	fmt.Fprintf(&b, "- 确定性语料：%d 起投放事故，种子 %d；同名覆盖 %d 起（设定占比 %.1f%%，对齐现场“误覆盖恢复失败占比四成三”）\n",
		c.Files, c.Seed, c.OverwriteCount, c.OverwriteRatio*100)
	fmt.Fprintf(&b, "- 撤销窗口 TTL：%s（超过一天不再保留）\n\n", c.TTL)

	b.WriteString("## 1. 两版摊开\n\n")
	b.WriteString("| 维度 | 不可撤销版（现状：直接覆盖，无日志/备份/回收站） | 可撤销版（本方案：日志+暂存+前态备份+批次级联+TTL） |\n")
	b.WriteString("| --- | --- | --- |\n")
	fmt.Fprintf(&b, "| 投放审计日志 | 无 | journal.jsonl 只追加记录 drop/undo/redrop/expire |\n")
	fmt.Fprintf(&b, "| 同名覆盖前态 | 直接销毁，无备份 | prev/ 逐字节备份 + SHA-256 校验，可还原 |\n")
	fmt.Fprintf(&b, "| 投放载荷保留 | 不保留 | payload/ 暂存副本，撤回后可重新投放且不依赖原文件 |\n")
	fmt.Fprintf(&b, "| 撤销粒度 | 无撤销入口 | 以批次为单位，同一批多文件一次级联退回 |\n")
	fmt.Fprintf(&b, "| 撤销窗口 | — | %s，到期整批清除并拒绝撤销 |\n", c.TTL)
	fmt.Fprintf(&b, "| 恢复成功 / 失败 | %d / %d | %d / %d |\n",
		c.Legacy.Restored, c.Legacy.Failed, c.Revocable.Restored, c.Revocable.Failed)
	fmt.Fprintf(&b, "| 恢复成功率 | %.1f%% | %.1f%% |\n", c.Legacy.SuccessRate*100, c.Revocable.SuccessRate*100)
	fmt.Fprintf(&b, "| 误覆盖恢复失败率 | %.1f%% | %.1f%% |\n", c.Legacy.FailRate*100, c.Revocable.FailRate*100)
	fmt.Fprintf(&b, "| 撤销保留物磁盘占用（投放后） | 0 B | %s |\n", humanBytes(c.Revocable.StoreBytesAfterDrop))
	fmt.Fprintf(&b, "| 其中审计日志 | 0 B | %s |\n", humanBytes(c.Revocable.JournalBytes))
	fmt.Fprintf(&b, "| 超过 TTL 清除后批次工件 | 0 B | %s（回收 %s） |\n\n",
		humanBytes(c.Revocable.StoreBytesAfterExpiry), humanBytes(c.ReclaimedBytes))

	b.WriteString("## 2. 成功率与磁盘占用的差值核对\n\n")
	fmt.Fprintf(&b, "- 成功率差值：**%+.1f 个百分点**（%.1f%% → %.1f%%），失败面收敛 %d 起。\n",
		c.SuccessRateDelta*100, c.Legacy.SuccessRate*100, c.Revocable.SuccessRate*100, c.Legacy.Failed-c.Revocable.Failed)
	fmt.Fprintf(&b, "- 磁盘占用差值：可撤销版额外保留 **%s**（平均每起事故 %.1f B；批次目录含元数据、一份投放载荷暂存，覆盖类再加一份前态备份），相对零保留的不可撤销版。\n",
		humanBytes(c.DiskDeltaBytes), float64(c.DiskDeltaBytes)/float64(c.Files))
	fmt.Fprintf(&b, "- 该差值在 TTL（%s）到期后随批次目录整体清除，实测回收 **%s**；journal 仅留路径与哈希的审计行（%s），不含文件字节。\n\n",
		c.TTL, humanBytes(c.ReclaimedBytes), humanBytes(c.Revocable.JournalBytes))

	b.WriteString("## 3. 必须支持撤销的投放操作集合\n\n")
	b.WriteString("| 操作类别 | 含义 | 撤销必须还原的前态 | 级联 |\n")
	b.WriteString("| --- | --- | --- | --- |\n")
	for _, op := range MandatoryUndoSet() {
		fmt.Fprintf(&b, "| `%s` | %s | %s | 同一 BatchID 整批退回 |\n", op.Kind, op.Label, op.Need)
	}
	b.WriteString("\n不在集合内：扩展名/文件头判定被拒、悬停状态等未落盘操作（无状态变更）；以及超过 TTL 已清除的批次（按约定不再保留，撤销返回 ErrExpired）。\n\n")

	b.WriteString("## 4. 可证明的检查项（真实文件系统 + 哈希校验）\n\n")
	for _, ch := range c.Checks {
		mark := "✅ PASS"
		if !ch.OK {
			mark = "❌ FAIL"
		}
		fmt.Fprintf(&b, "- **%s `%s`**：%s\n", mark, ch.Name, ch.Detail)
	}
	b.WriteString("\n## 5. 复现方式\n\n")
	b.WriteString("```bash\nmake test\ngo run ./cmd/undoreport -out artifacts/undo-report\n```\n\n")
	b.WriteString("报告 JSON 与本 Markdown 由同一运行写出；所有检查项亦由 `internal/dropzone/undo_test.go` 与 `audit_test.go` 以 `go test` 固化。\n")
	return b.String()
}

// WriteReports 把对照结果写成 <outPath>.json 与 <outPath>.md（outPath 不含扩展名）。
func WriteReports(c *Comparison, outPath string) (jsonPath, mdPath string, err error) {
	if err := ensureDir(filepath.Dir(outPath)); err != nil {
		return "", "", err
	}
	jsonPath = outPath + ".json"
	mdPath = outPath + ".md"
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return "", "", err
	}
	if err := writeFileAtomic(jsonPath, append(data, '\n'), 0o644); err != nil {
		return "", "", err
	}
	if err := writeFileAtomic(mdPath, []byte(RenderMarkdown(c)), 0o644); err != nil {
		return "", "", err
	}
	return jsonPath, mdPath, nil
}

// humanBytes 把字节数格式化为易读单位。
func humanBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for v := n / unit; v >= unit; v /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(div), "KMGTPE"[exp])
}
