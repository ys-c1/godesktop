package api

import (
	"os"
	"path/filepath"
	"testing"
)

// TestRecoverUpdateStagingEntry 验证对外入口能在启动时清掉遗留暂存。
func TestRecoverUpdateStagingEntry(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "godesktop")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	stale := filepath.Join(base, ".godesktop-update", "staging", "old-failed-run")
	if err := os.MkdirAll(stale, 0o755); err != nil {
		t.Fatal(err)
	}
	marker := `{"schemaVersion":1,"appId":"godesktop","runId":"old-failed-run","version":"1.9.0","state":"staged"}`
	if err := os.WriteFile(filepath.Join(stale, "stage.json"), []byte(marker), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stale, "payload.bin"), make([]byte, 4096), 0o644); err != nil {
		t.Fatal(err)
	}

	rep, err := RecoverUpdateStaging(root)
	if err != nil {
		t.Fatalf("RecoverUpdateStaging: %v", err)
	}
	if rep.StagingRemoved != 1 {
		t.Fatalf("应清理 1 个遗留暂存，报告: %+v", rep)
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Fatal("遗留暂存目录应被删除")
	}
}
