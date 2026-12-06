package update

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestRecoverSweepsStagingAcrossVersions 核心需求：暂存目录靠 stage.json
// 标记识别，清扫不按版本过滤——1.0/1.1/1.2 的旧暂存在 2.x 启动时全部清除；
// 无标记且非本应用的目录必须保留。
func TestRecoverSweepsStagingAcrossVersions(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "app")
	work := filepath.Join(base, ".godesktop-update")
	if _, err := buildFixtureTree(root, expNewVersion, nil); err != nil {
		t.Fatal(err)
	}

	oldVersions := []string{"1.0.0", "1.1.0", "1.2.0", "2.0.0-beta"}
	for _, v := range oldVersions {
		sd := filepath.Join(work, stagingDirName, "run-"+v)
		if err := os.MkdirAll(sd, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(sd, "copy.bin"), make([]byte, 1024), 0o644); err != nil {
			t.Fatal(err)
		}
		mk := StageMarker{
			SchemaVersion: ManifestSchemaVersion, AppID: DefaultAppID, RunID: "run-" + v,
			Version: v, StageDir: sd, State: MarkerStaged, CreatedAt: time.Now().UTC(),
		}
		if err := WriteMarker(filepath.Join(sd, MarkerFileName), mk); err != nil {
			t.Fatal(err)
		}
	}
	// 空目录（崩溃在 Mkdir 之后、标记写入之前）。
	if err := os.MkdirAll(filepath.Join(work, stagingDirName, "empty-run"), 0o755); err != nil {
		t.Fatal(err)
	}
	// 外来目录：无标记、无本应用清单，不得误删。
	foreign := filepath.Join(work, stagingDirName, "some-other-tool")
	if err := os.MkdirAll(foreign, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(foreign, "keep.txt"), []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}

	rec, err := NewUpdater(Config{Root: root, WorkRoot: work}).Recover(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if rec.StagingRecognized != len(oldVersions) {
		t.Fatalf("应识别 %d 个标记暂存，实为 %d", len(oldVersions), rec.StagingRecognized)
	}
	if rec.StagingRemoved != len(oldVersions)+1 { // 4 标记 + 1 空目录
		t.Fatalf("应删除 %d 个暂存目录，实为 %d", len(oldVersions)+1, rec.StagingRemoved)
	}
	if n := countDirEntries(filepath.Join(work, stagingDirName)); n != 1 {
		t.Fatalf("staging 下应只剩外来目录，实为 %d 个", n)
	}
	if _, err := os.Stat(filepath.Join(foreign, "keep.txt")); err != nil {
		t.Fatalf("外来目录不应被删除: %v", err)
	}
	if rec.StagingBytesFreed < int64(len(oldVersions)*1024) {
		t.Fatalf("释放字节统计偏小: %d", rec.StagingBytesFreed)
	}
	if !rec.LiveStartable || rec.LiveVersion != expNewVersion {
		t.Fatalf("live 应可启动且为 %s: %+v", expNewVersion, rec)
	}
}

// TestRecoverOnStartupDefaultLayout 验证公开入口 RecoverOnStartup 能按
// Root 父目录推导默认 WorkRoot 并完成清扫（真实启动调用形态）。
func TestRecoverOnStartupDefaultLayout(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "godesktop")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	stale := filepath.Join(base, "."+DefaultAppID+"-update", stagingDirName, "crashed-run")
	if err := os.MkdirAll(stale, 0o755); err != nil {
		t.Fatal(err)
	}
	mk := StageMarker{
		SchemaVersion: ManifestSchemaVersion, AppID: DefaultAppID, RunID: "crashed-run",
		Version: "9.9.9", State: MarkerStaged,
	}
	if err := WriteMarker(filepath.Join(stale, MarkerFileName), mk); err != nil {
		t.Fatal(err)
	}
	rec, err := RecoverOnStartup(root)
	if err != nil {
		t.Fatal(err)
	}
	if rec.StagingRemoved != 1 {
		t.Fatalf("默认布局下应清理 1 个遗留暂存，报告 %+v", rec)
	}
	if pathExists(stale) {
		t.Fatal("遗留暂存应已删除")
	}
}

// TestRecoverCompletesSwitchAfterPowerLoss 模拟断电落在 Root→Backup 之后：
// 下次启动 Recover 应复检暂存并补完切换，live 变成新版本且无残留。
func TestRecoverCompletesSwitchAfterPowerLoss(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "app")
	pkg := filepath.Join(base, "pkg")
	work := filepath.Join(base, "work")
	pub, priv := newTestSigningKey(t)
	if _, err := buildFixtureTree(root, expOldVersion, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := buildFixtureTree(pkg, expNewVersion, priv); err != nil {
		t.Fatal(err)
	}
	runID := "crash-switch-1"
	u := NewUpdater(Config{
		Root: root, WorkRoot: work, RunID: runID, SigningKey: pub,
		Faults: FaultHooks{SwitchPoint: func(point string) error {
			if point == "backup-moved" {
				return ErrCrashInjected
			}
			return nil
		}},
	})
	_, err := u.Apply(context.Background(), Request{SourceDir: pkg, Version: expNewVersion})
	if !errors.Is(err, ErrCrashInjected) {
		t.Fatalf("应注入断电，实为 %v", err)
	}
	// 断电现场：Root 路径不存在，旧目录在 backup，新暂存在 staging。
	if pathExists(root) {
		t.Fatal("断电点 Root 应已 rename 走")
	}
	if !pathExists(filepath.Join(work, backupDirName, runID)) {
		t.Fatal("备份目录应存在")
	}
	if !pathExists(filepath.Join(work, stagingDirName, runID)) {
		t.Fatal("暂存目录应存在")
	}

	rec, err := NewUpdater(Config{Root: root, WorkRoot: work}).Recover(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if rec.SwitchOutcome != "completed" {
		t.Fatalf("应补完切换，outcome=%s actions=%+v", rec.SwitchOutcome, rec.Actions)
	}
	m, err := LaunchProbe(root)
	if err != nil {
		t.Fatalf("恢复后新版本应可启动: %v", err)
	}
	if m.Version != expNewVersion {
		t.Fatalf("应补完到 %s，实为 %s", expNewVersion, m.Version)
	}
	if pathExists(filepath.Join(work, JournalFileName)) ||
		countDirEntries(filepath.Join(work, stagingDirName)) != 0 ||
		countDirEntries(filepath.Join(work, backupDirName)) != 0 {
		t.Fatal("恢复后日志/暂存/备份都应收尾")
	}
}

// TestRecoverRestoresBackupWhenStageLost 切换窗口内暂存损坏/丢失时，
// Recover 必须把旧备份还原回 Root，保证程序仍能打开。
func TestRecoverRestoresBackupWhenStageLost(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "app")
	pkg := filepath.Join(base, "pkg")
	work := filepath.Join(base, "work")
	pub, priv := newTestSigningKey(t)
	if _, err := buildFixtureTree(root, expOldVersion, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := buildFixtureTree(pkg, expNewVersion, priv); err != nil {
		t.Fatal(err)
	}
	runID := "crash-restore-1"
	u := NewUpdater(Config{
		Root: root, WorkRoot: work, RunID: runID, SigningKey: pub,
		Faults: FaultHooks{SwitchPoint: func(point string) error {
			if point == "backup-moved" {
				return ErrCrashInjected
			}
			return nil
		}},
	})
	if _, err := u.Apply(context.Background(), Request{SourceDir: pkg, Version: expNewVersion}); !errors.Is(err, ErrCrashInjected) {
		t.Fatalf("应注入断电，实为 %v", err)
	}
	// 重启前发现暂存区已丢失（磁盘损伤）。
	if err := os.RemoveAll(filepath.Join(work, stagingDirName, runID)); err != nil {
		t.Fatal(err)
	}
	rec, err := NewUpdater(Config{Root: root, WorkRoot: work}).Recover(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if rec.SwitchOutcome != "restored" {
		t.Fatalf("应还原旧版本，outcome=%s", rec.SwitchOutcome)
	}
	m, err := LaunchProbe(root)
	if err != nil {
		t.Fatalf("还原后旧版本应可启动: %v", err)
	}
	if m.Version != expOldVersion {
		t.Fatalf("Root 应还原为 %s，实为 %s", expOldVersion, m.Version)
	}
}

// TestRecoverPrunesOldReleasesAcrossVersions 升级后，releases 里多个旧版本
// 副本按保留窗口裁剪，且不影响最新一份。
func TestRecoverPrunesOldReleasesAcrossVersions(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "app")
	work := filepath.Join(base, "work")
	if _, err := buildFixtureTree(root, expNewVersion, nil); err != nil {
		t.Fatal(err)
	}
	names := []string{"godesktop-1.0.0-a", "godesktop-1.5.0-b", "godesktop-2.0.0-c"}
	for i, n := range names {
		d := filepath.Join(work, releasesDirName, n)
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(d, "x"), []byte("y"), 0o644); err != nil {
			t.Fatal(err)
		}
		ts := time.Date(2026, 1, i+1, 0, 0, 0, 0, time.UTC)
		_ = os.Chtimes(d, ts, ts)
	}
	rec, err := NewUpdater(Config{Root: root, WorkRoot: work, KeepBackup: true, KeepReleases: 1}).Recover(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if rec.ReleasesPruned != 2 {
		t.Fatalf("应裁剪 2 份旧副本，实为 %d", rec.ReleasesPruned)
	}
	if !pathExists(filepath.Join(work, releasesDirName, "godesktop-2.0.0-c")) {
		t.Fatal("最新版本副本应保留")
	}
	if pathExists(filepath.Join(work, releasesDirName, "godesktop-1.0.0-a")) {
		t.Fatal("最旧副本应被裁剪")
	}
}
