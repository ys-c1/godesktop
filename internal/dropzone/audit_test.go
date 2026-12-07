package dropzone

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRunComparisonReconciles43PctAnd100Pct(t *testing.T) {
	cmp, err := RunComparison(AuditConfig{
		Root:           filepath.Join(t.TempDir(), "audit"),
		Files:          1000,
		Seed:           20261208,
		OverwriteRatio: 0.43,
	})
	if err != nil {
		t.Fatal(err)
	}
	if cmp.OverwriteCount != 430 {
		t.Fatalf("1000 语料应恰有 430 起覆盖，实为 %d", cmp.OverwriteCount)
	}
	if cmp.Legacy.Failed != 430 || cmp.Legacy.Restored != 570 {
		t.Fatalf("不可撤销版应为 570 恢复 / 430 失败：%+v", cmp.Legacy)
	}
	if cmp.Legacy.FailRate != 0.43 {
		t.Fatalf("不可撤销版失败率应为 0.43，实为 %v", cmp.Legacy.FailRate)
	}
	if cmp.Revocable.Restored != 1000 || cmp.Revocable.Failed != 0 || cmp.Revocable.SuccessRate != 1 {
		t.Fatalf("可撤销版应 1000/1000 恢复：%+v", cmp.Revocable)
	}
	if d := cmp.SuccessRateDelta - 0.43; d > 1e-12 || d < -1e-12 {
		t.Fatalf("成功率差值应为 +0.43，实为 %v", cmp.SuccessRateDelta)
	}
	if cmp.DiskDeltaBytes <= 0 || cmp.ReclaimedBytes <= 0 {
		t.Fatalf("磁盘差值与回收量都应为正：delta=%d reclaimed=%d", cmp.DiskDeltaBytes, cmp.ReclaimedBytes)
	}
	if cmp.Revocable.StoreBytesAfterExpiry != 0 {
		t.Fatalf("TTL 清除后批次工件应为 0，实为 %d", cmp.Revocable.StoreBytesAfterExpiry)
	}
	for _, ch := range cmp.Checks {
		if !ch.OK {
			t.Errorf("检查项未通过：%s — %s", ch.Name, ch.Detail)
		}
	}
	if !cmp.AllChecksOK() {
		t.Fatal("AllChecksOK 应为 true")
	}
}

func TestRunComparisonIsDeterministic(t *testing.T) {
	c1, err := RunComparison(AuditConfig{Root: filepath.Join(t.TempDir(), "a"), Files: 120, Seed: 7})
	if err != nil {
		t.Fatal(err)
	}
	c2, err := RunComparison(AuditConfig{Root: filepath.Join(t.TempDir(), "b"), Files: 120, Seed: 7})
	if err != nil {
		t.Fatal(err)
	}
	if c1.OverwriteCount != c2.OverwriteCount || c1.DiskDeltaBytes != c2.DiskDeltaBytes {
		t.Fatalf("同种子结果应确定：%d/%d bytes %d/%d",
			c1.OverwriteCount, c2.OverwriteCount, c1.DiskDeltaBytes, c2.DiskDeltaBytes)
	}
}

func TestRenderMarkdownAndWriteReports(t *testing.T) {
	cmp, err := RunComparison(AuditConfig{
		Root:  filepath.Join(t.TempDir(), "audit"),
		Files: 200,
		Seed:  11,
	})
	if err != nil {
		t.Fatal(err)
	}
	md := RenderMarkdown(cmp)
	for _, want := range []string{
		"可撤销版 vs 不可撤销版",
		"四成三",
		"43.0%",
		"place-copy-overwrite",
		"place-move-overwrite",
		"✅ PASS",
		"成功率差值",
	} {
		if !strings.Contains(md, want) {
			t.Errorf("报告缺少关键内容 %q", want)
		}
	}
	out := filepath.Join(t.TempDir(), "report", "undo-report")
	jsonPath, mdPath, err := WriteReports(cmp, out)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(jsonPath); err != nil {
		t.Fatalf("JSON 报告未写出：%v", err)
	}
	if _, err := os.Stat(mdPath); err != nil {
		t.Fatalf("MD 报告未写出：%v", err)
	}
}
