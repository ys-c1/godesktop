package update

import (
	"context"
	"crypto/ed25519"
	crand "crypto/rand"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func newTestSigningKey(t *testing.T) (ed25519.PublicKey, ed25519.PrivateKey) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(crand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return pub, priv
}

// TestApplyHappyPathAtomicSwitch 端到端：旧版本在线 → 暂存新包（签名）→
// 校验通过 → 原子切换 → Root 变成新版本，暂存/日志/备份全部收尾。
func TestApplyHappyPathAtomicSwitch(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "app")
	pkg := filepath.Join(base, "pkg")
	work := filepath.Join(base, "update")
	pub, priv := newTestSigningKey(t)

	oldM, err := buildFixtureTree(root, expOldVersion, nil)
	if err != nil {
		t.Fatal(err)
	}
	newM, err := buildFixtureTree(pkg, expNewVersion, priv)
	if err != nil {
		t.Fatal(err)
	}
	fpOld, err := TreeFingerprint(root)
	if err != nil {
		t.Fatal(err)
	}

	u := NewUpdater(Config{Root: root, WorkRoot: work, RunID: "happy-1", SigningKey: pub})
	out, err := u.Apply(context.Background(), Request{SourceDir: pkg, Version: expNewVersion})
	if err != nil {
		t.Fatalf("Apply 应成功: %v", err)
	}
	if out.Status != StatusCommitted {
		t.Fatalf("状态应为 committed，实为 %s（report=%s）", out.Status, out.Report.FailureSummary())
	}
	if out.Report == nil || !out.Report.OK {
		t.Fatalf("校验报告应全部通过: %+v", out.Report)
	}

	// live 目录已是新版本并可通过启动自检。
	liveM, err := LaunchProbe(root)
	if err != nil {
		t.Fatalf("切换后启动自检失败: %v", err)
	}
	if liveM.Version != expNewVersion {
		t.Fatalf("live 版本应为 %s，实为 %s", expNewVersion, liveM.Version)
	}
	gotSHA, _, err := hashFileSHA256(filepath.Join(root, filepath.FromSlash(ExpUnitPaths[90])))
	if err != nil {
		t.Fatal(err)
	}
	if gotSHA != newM.Entries[90].SHA256 {
		t.Fatal("关键文件内容应为新版")
	}
	if _, err := os.Lstat(filepath.Join(root, MarkerFileName)); !os.IsNotExist(err) {
		t.Fatal("切换后 live 根不应残留内部 stage.json 标记")
	}
	// 暂存目录已随 rename 成为 live；工作根下不应再有运行目录/日志/备份。
	for _, p := range []string{
		filepath.Join(work, stagingDirName, "happy-1"),
		filepath.Join(work, JournalFileName),
		filepath.Join(work, backupDirName, "happy-1"),
	} {
		if pathExists(p) {
			t.Fatalf("收尾后不应存在 %s", p)
		}
	}
	fpNew, err := TreeFingerprint(root)
	if err != nil {
		t.Fatal(err)
	}
	if fpNew == fpOld {
		t.Fatal("切换后目录指纹应变化")
	}
	_ = oldM
}

// TestApplyVerifyFailureRollsBackLive 校验失败时：Apply 返回 ErrIntegrityCheck，
// 暂存被删除，原 Root 指纹逐字节不变，旧版本启动探针仍通过。
func TestApplyVerifyFailureRollsBackLive(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "app")
	pkg := filepath.Join(base, "pkg")
	work := filepath.Join(base, "update")
	pub, priv := newTestSigningKey(t)

	if _, err := buildFixtureTree(root, expOldVersion, nil); err != nil {
		t.Fatal(err)
	}
	newM, err := buildFixtureTree(pkg, expNewVersion, priv)
	if err != nil {
		t.Fatal(err)
	}
	// 破坏一个关键文件内容（清单哈希不再匹配）。
	target := filepath.Join(pkg, filepath.FromSlash(newM.Entries[85].Path))
	if err := os.WriteFile(target, []byte("corrupt!!"), 0o755); err != nil {
		t.Fatal(err)
	}
	fpBefore, err := TreeFingerprint(root)
	if err != nil {
		t.Fatal(err)
	}

	u := NewUpdater(Config{Root: root, WorkRoot: work, RunID: "rb-1", SigningKey: pub})
	out, err := u.Apply(context.Background(), Request{SourceDir: pkg, Version: expNewVersion})
	if !errors.Is(err, ErrIntegrityCheck) {
		t.Fatalf("应返回 ErrIntegrityCheck，实为 %v", err)
	}
	if out == nil || out.Status != StatusVerifyFailed || !out.RolledBack {
		t.Fatalf("应是 verify-failed 且已回滚，out=%+v", out)
	}
	if out.Report == nil || out.Report.OK || !hasFailedField(out.Report, "file:units/u085.dat:sha256") {
		t.Fatalf("报告应指出 u085 哈希失败: %+v", out.Report)
	}
	if pathExists(out.StageDir) {
		t.Fatal("校验失败后暂存区应被删除")
	}
	if n := countDirEntries(filepath.Join(work, stagingDirName)); n != 0 {
		t.Fatalf("staging 根应无运行目录，实为 %d", n)
	}
	fpAfter, err := TreeFingerprint(root)
	if err != nil {
		t.Fatal(err)
	}
	if fpAfter != fpBefore {
		t.Fatal("校验失败回滚后原安装目录指纹必须不变")
	}
	liveM, err := LaunchProbe(root)
	if err != nil {
		t.Fatalf("旧版本应仍可启动: %v", err)
	}
	if liveM.Version != expOldVersion {
		t.Fatalf("live 应仍是旧版本 %s，实为 %s", expOldVersion, liveM.Version)
	}
	if pathExists(filepath.Join(work, JournalFileName)) {
		t.Fatal("校验失败发生在写日志之前，不应有切换日志")
	}
}

// TestApplyRejectsDowngrade 降级默认拒绝且不动原目录；AllowDowngrade 放行。
func TestApplyRejectsDowngrade(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "app")
	pkg := filepath.Join(base, "pkg")
	work := filepath.Join(base, "update")
	pub, priv := newTestSigningKey(t)
	if _, err := buildFixtureTree(root, "2.0.0", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := buildFixtureTree(pkg, "1.0.0", priv); err != nil {
		t.Fatal(err)
	}
	u := NewUpdater(Config{Root: root, WorkRoot: work, RunID: "down-1", SigningKey: pub})
	out, err := u.Apply(context.Background(), Request{SourceDir: pkg, Version: "1.0.0"})
	if !errors.Is(err, ErrDowngrade) {
		t.Fatalf("应拒绝降级，实为 %v", err)
	}
	if out.Status != StatusVerifyFailed {
		t.Fatalf("降级拒绝应归类 verify-failed，实为 %s", out.Status)
	}
	m, err := LaunchProbe(root)
	if err != nil || m.Version != "2.0.0" {
		t.Fatalf("拒绝降级后应仍是 2.0.0，m=%v err=%v", m, err)
	}

	// 显式允许降级后可以完成。
	u2 := NewUpdater(Config{Root: root, WorkRoot: work, RunID: "down-2", SigningKey: pub})
	out2, err := u2.Apply(context.Background(), Request{SourceDir: pkg, Version: "1.0.0", AllowDowngrade: true})
	if err != nil || out2.Status != StatusCommitted {
		t.Fatalf("允许降级后应提交: out=%+v err=%v", out2, err)
	}
}

// TestApplyFromTarGz 走归档入口：先核整体摘要再安全解压、校验、切换。
func TestApplyFromTarGz(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "app")
	pkg := filepath.Join(base, "pkg")
	arc := filepath.Join(base, "update-pkg.tar.gz")
	work := filepath.Join(base, "update")
	pub, priv := newTestSigningKey(t)
	if _, err := buildFixtureTree(root, expOldVersion, nil); err != nil {
		t.Fatal(err)
	}
	newM, err := buildFixtureTree(pkg, expNewVersion, priv)
	if err != nil {
		t.Fatal(err)
	}
	makeTarGz(t, pkg, arc)
	sum, size, err := hashFileSHA256(arc)
	if err != nil {
		t.Fatal(err)
	}

	u := NewUpdater(Config{Root: root, WorkRoot: work, RunID: "tar-1", SigningKey: pub})
	out, err := u.Apply(context.Background(), Request{
		ArchivePath: arc, PackageSHA256: sum, PackageSize: size, Version: expNewVersion,
	})
	if err != nil {
		t.Fatalf("tar 包安装应成功: %v", err)
	}
	if out.Status != StatusCommitted {
		t.Fatalf("状态 %s: %s", out.Status, out.Report.FailureSummary())
	}
	liveM, err := LaunchProbe(root)
	if err != nil {
		t.Fatal(err)
	}
	if liveM.Version != expNewVersion {
		t.Fatalf("应为新版，实为 %s", liveM.Version)
	}
	_ = newM
}

// TestApplyBadArchiveDigest 归档摘要不符时拒绝，原目录不变。
func TestApplyBadArchiveDigest(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "app")
	arc := filepath.Join(base, "bad.tar.gz")
	work := filepath.Join(base, "update")
	if _, err := buildFixtureTree(root, expOldVersion, nil); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(arc, []byte("not a real tar"), 0o644); err != nil {
		t.Fatal(err)
	}
	fpBefore, _ := TreeFingerprint(root)
	u := NewUpdater(Config{Root: root, WorkRoot: work, RunID: "bad-arc"})
	_, err := u.Apply(context.Background(), Request{
		ArchivePath: arc, PackageSHA256: stringsRepeatA(64), PackageSize: 13, Version: expNewVersion,
	})
	if !errors.Is(err, ErrPackageDigest) {
		t.Fatalf("应报归档摘要错误，实为 %v", err)
	}
	fpAfter, _ := TreeFingerprint(root)
	if fpAfter != fpBefore {
		t.Fatal("归档校验失败不得触碰原目录")
	}
}

func stringsRepeatA(n int) string {
	b := make([]byte, n)
	for i := range b {
		b[i] = 'a'
	}
	return string(b)
}
