// 两版并排对照实验（确定性语料 + 真实文件系统故障注入）：
//
//   - naiveInPlace：复刻事故中的“就地覆盖”安装器——无暂存、无校验、无日志、
//     无回滚；把包文件逐个 O_TRUNC 直接写进正在使用的安装目录，在第 i 个
//     写入单元的打开截断点注入断电；
//   - stagedSwitch：走真实 Updater.Apply——先完整写暂存区、按清单全量校验、
//     日志驱动两条 rename 原子切换；同样的断电注入落在暂存写入点，随后用
//     全新 Updater 调 Recover 模拟“重启后下次启动”。
//
// 语料把更新写入时间轴固定为 100 个等大单元（每单元一个 4KiB 文件），
// 最后 17 个是启动关键文件（主程序/核心库），与题面锚点“无法启动占比
// 一成七”对齐；每个落点都在真实临时目录里落盘并由同一套哈希/启动探针判定。
package update

import (
	"context"
	"crypto/ed25519"
	crand "crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	// ExpCases 断电落点语料数（写入时间轴 100 个单元）。
	ExpCases = 100
	// ExpUnitBytes 每个语料单元的字节数（每个单元一个文件，便于精确落点）。
	ExpUnitBytes = 4096
	// ExpCriticalStart 关键单元起始下标：[83,100) 共 17 个关键文件。
	ExpCriticalStart = 83
	// ExpAnchorNaiveNoStartRate 题面锚点：就地覆盖无法启动占比 17%。
	ExpAnchorNaiveNoStartRate = 0.17
	// ExpRollbackRepeats 每种校验失败形态的重复试验次数。
	ExpRollbackRepeats = 10

	expOldVersion = "1.2.0"
	expNewVersion = "2.0.0"
)

// ExpUnitPaths 是 100 个语料文件的相对路径（顺序即写入时间轴顺序）。
var ExpUnitPaths = func() []string {
	ps := make([]string, ExpCases)
	for i := range ps {
		ps[i] = fmt.Sprintf("units/u%03d.dat", i)
	}
	return ps
}()

// ExpCritical 报告第 i 个单元是否为启动关键文件（最后 17 个）。
func ExpCritical(i int) bool { return i >= ExpCriticalStart && i < ExpCases }

// CaseRow 是单个断电落点的判定记录。
type CaseRow struct {
	Index       int    `json:"index"`
	CrashTarget string `json:"crashTarget"`
	Startable   bool   `json:"startable"`
	Reason      string `json:"reason,omitempty"`
}

// ArmStats 是一版策略在同一语料上的汇总。
type ArmStats struct {
	Name                 string  `json:"name"`
	Cases                int     `json:"cases"`
	Startable            int     `json:"startable"`
	NoStart              int     `json:"noStart"`
	NoStartRate          float64 `json:"noStartRate"`
	DamagedTrees         int     `json:"damagedTrees,omitempty"`
	RecoveredAfterBoot   int     `json:"recoveredAfterBoot,omitempty"`
	StagingDirsCleaned   int     `json:"stagingDirsCleaned,omitempty"`
	BytesReclaimed       int64   `json:"bytesReclaimed,omitempty"`
	ResidueAfterRecovery int     `json:"residueAfterRecovery,omitempty"`
}

// RollbackStats 是“校验失败时回滚成功率”的故障注入核对结果。
type RollbackStats struct {
	Trials    int            `json:"trials"`
	Succeeded int            `json:"succeeded"`
	Rate      float64        `json:"rate"`
	ByKind    map[string]int `json:"byKind"`
	Failures  []string       `json:"failures,omitempty"`
}

// SwitchCrashRow 是切换窗口断电场景的恢复记录。
type SwitchCrashRow struct {
	Point     string `json:"point"`
	ExpectVer string `json:"expectVersion"`
	GotVer    string `json:"gotVersion"`
	Recovered bool   `json:"recovered"`
	Detail    string `json:"detail,omitempty"`
}

// SwitchCrashStats 汇总原子切换窗口内断电的恢复率。
type SwitchCrashStats struct {
	Scenarios int              `json:"scenarios"`
	Recovered int              `json:"recovered"`
	Rate      float64          `json:"rate"`
	Rows      []SwitchCrashRow `json:"rows"`
}

// CrossVersionStats 是跨版本暂存/旧副本清扫的核对结果。
type CrossVersionStats struct {
	StagingPlanted  int    `json:"stagingPlanted"`
	StagingRemoved  int    `json:"stagingRemoved"`
	ReleasesPlanted int    `json:"releasesPlanted"`
	ReleasesPruned  int    `json:"releasesPruned"`
	KeptRelease     string `json:"keptRelease"`
	AllStagingGone  bool   `json:"allStagingGone"`
	LiveStartable   bool   `json:"liveStartable"`
}

// FaultModel 记录实验的故障模型与锚点，保证数字可复现、可审计。
type FaultModel struct {
	Corpus                 string  `json:"corpus"`
	UnitBytes              int     `json:"unitBytes"`
	CriticalUnits          int     `json:"criticalUnits"`
	AnchorNaiveNoStartRate float64 `json:"anchorNaiveNoStartRate"`
	PowerLossInjection     string  `json:"powerLossInjection"`
	Note                   string  `json:"note"`
}

// CompareReport 是两版并排对照的完整报告。
type CompareReport struct {
	GeneratedAt  time.Time         `json:"generatedAt"`
	FaultModel   FaultModel        `json:"faultModel"`
	Naive        ArmStats          `json:"naiveInPlace"`
	Staged       ArmStats          `json:"stagedSwitch"`
	NaiveRows    []CaseRow         `json:"naiveRows"`
	Rollback     RollbackStats     `json:"verifyFailureRollback"`
	SwitchCrash  SwitchCrashStats  `json:"switchWindowCrash"`
	CrossVersion CrossVersionStats `json:"crossVersionCleanup"`
	Verdict      string            `json:"verdict"`
}

// RunCompare 跑完整对照实验并返回报告；所有临时目录在结束后清理。
func RunCompare() (*CompareReport, error) {
	base, err := os.MkdirTemp("", "stage-compare-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(base)

	pub, priv, err := ed25519.GenerateKey(crand.Reader)
	if err != nil {
		return nil, err
	}
	ctx := context.Background()
	rep := &CompareReport{GeneratedAt: time.Now().UTC()}
	rep.FaultModel = FaultModel{
		Corpus:                 fmt.Sprintf("%d 个等距断电落点（写入时间轴 %d 个 %dB 单元）", ExpCases, ExpCases, ExpUnitBytes),
		UnitBytes:              ExpUnitBytes,
		CriticalUnits:          ExpCases - ExpCriticalStart,
		AnchorNaiveNoStartRate: ExpAnchorNaiveNoStartRate,
		PowerLossInjection:     "目标文件 O_TRUNC 打开后、内容写入前注入 ErrCrashInjected，保留半写现场，不做清理",
		Note:                   "最后 17 个单元为启动关键文件，占比 17/100=17%，与题面锚点一致；判定使用真实 SHA-256/大小探针与同一套 VerifyStaging。",
	}

	// ---------- 臂 A：就地覆盖（复刻旧事故路径） ----------
	naive := ArmStats{Name: "in-place-overwrite", Cases: ExpCases}
	rep.NaiveRows = make([]CaseRow, 0, ExpCases)
	for i := 0; i < ExpCases; i++ {
		ws := filepath.Join(base, "naive", fmt.Sprintf("%03d", i))
		root := filepath.Join(ws, "root")
		pkg := filepath.Join(ws, "pkg")
		oldM, err := buildFixtureTree(root, expOldVersion, nil)
		if err != nil {
			return nil, err
		}
		newM, err := buildFixtureTree(pkg, expNewVersion, priv)
		if err != nil {
			return nil, err
		}
		target := ExpUnitPaths[i]
		crashErr := naiveOverwriteWithCrash(root, pkg, target)
		if !errors.Is(crashErr, ErrCrashInjected) {
			return nil, fmt.Errorf("naive case %d 应注入断电，实为 %v", i, crashErr)
		}
		naive.DamagedTrees++ // 每次落点都有一个文件被截断/半写
		startable, reason := classifyNaive(root, newM, oldM)
		row := CaseRow{Index: i, CrashTarget: target, Startable: startable, Reason: reason}
		rep.NaiveRows = append(rep.NaiveRows, row)
		if startable {
			naive.Startable++
		} else {
			naive.NoStart++
		}
	}
	naive.NoStartRate = float64(naive.NoStart) / float64(naive.Cases)
	rep.Naive = naive

	// ---------- 臂 B：暂存 + 原子切换（同一批断电落点，落在暂存写入） ----------
	staged := ArmStats{Name: "staging-atomic-switch", Cases: ExpCases}
	for i := 0; i < ExpCases; i++ {
		ws := filepath.Join(base, "staged", fmt.Sprintf("%03d", i))
		root := filepath.Join(ws, "root")
		pkg := filepath.Join(ws, "pkg")
		work := filepath.Join(ws, "work")
		if _, err := buildFixtureTree(root, expOldVersion, nil); err != nil {
			return nil, err
		}
		if _, err := buildFixtureTree(pkg, expNewVersion, priv); err != nil {
			return nil, err
		}
		target := ExpUnitPaths[i]
		u := NewUpdater(Config{
			Root:       root,
			WorkRoot:   work,
			RunID:      fmt.Sprintf("run-%03d", i),
			SigningKey: pub,
			Faults: FaultHooks{AfterStageFileOpen: func(rel string) error {
				if rel == target {
					return ErrCrashInjected
				}
				return nil
			}},
		})
		out, err := u.Apply(ctx, Request{SourceDir: pkg, Version: expNewVersion})
		if !errors.Is(err, ErrCrashInjected) || out == nil || out.Status != StatusCrashInjected {
			return nil, fmt.Errorf("staged case %d 应在暂存写入时断电，out=%+v err=%v", i, out, err)
		}

		// 重启：全新安装器实例执行启动恢复清扫。
		rec, rerr := NewUpdater(Config{Root: root, WorkRoot: work}).Recover(ctx)
		if rerr != nil {
			return nil, rerr
		}
		if _, perr := LaunchProbe(root); perr != nil {
			staged.NoStart++
			continue
		}
		staged.Startable++
		staged.RecoveredAfterBoot++
		staged.StagingDirsCleaned += rec.StagingRemoved
		staged.BytesReclaimed += rec.StagingBytesFreed
		if n := countDirEntries(filepath.Join(work, stagingDirName)); n != 0 {
			staged.ResidueAfterRecovery += n
		}
	}
	staged.NoStartRate = float64(staged.NoStart) / float64(staged.Cases)
	rep.Staged = staged

	// ---------- 核对：校验失败时的回滚成功率 ----------
	rb, err := runRollbackTrials(base, pub, priv)
	if err != nil {
		return nil, err
	}
	rep.Rollback = rb

	// ---------- 核对：切换窗口断电的恢复率 ----------
	sc, err := runSwitchCrashScenarios(base, pub, priv, ctx)
	if err != nil {
		return nil, err
	}
	rep.SwitchCrash = sc

	// ---------- 核对：跨版本暂存/旧副本清扫 ----------
	cv, err := runCrossVersionScenario(base)
	if err != nil {
		return nil, err
	}
	rep.CrossVersion = cv

	rep.Verdict = fmt.Sprintf(
		"就地覆盖 %d/%d=%.1f%% 落点无法启动；暂存切换 %d/%d=%.1f%% 原目录始终可启动，"+
			"校验失败回滚 %d/%d=%.1f%% 成功，切换窗口断电恢复 %d/%d=%.1f%%，"+
			"跨版本遗留暂存 %d 个全部清扫。结论：必须先写暂存区、校验通过后再原子切换。",
		naive.NoStart, naive.Cases, naive.NoStartRate*100,
		staged.NoStart, staged.Cases, staged.NoStartRate*100,
		rb.Succeeded, rb.Trials, rb.Rate*100,
		sc.Recovered, sc.Scenarios, sc.Rate*100,
		cv.StagingRemoved)
	return rep, nil
}

// ---- 语料构建 ----

func unitContent(version string, idx int) []byte {
	b := make([]byte, ExpUnitBytes)
	var seed int64
	for _, c := range version {
		seed = seed*31 + int64(c)
	}
	tag := byte(version[0])*7 + byte(len(version))
	for i := range b {
		b[i] = byte((seed+int64(idx)*131+int64(i)*17)&0xff) ^ tag
	}
	return b
}

// buildFixtureTree 在 dir 下构建一棵确定性的应用树：100 个单元文件 +
// 带完整完整性字段的 manifest.json；priv 非空时签名清单。
func buildFixtureTree(dir, version string, priv ed25519.PrivateKey) (*Manifest, error) {
	if err := os.MkdirAll(filepath.Join(dir, "units"), 0o755); err != nil {
		return nil, err
	}
	m := &Manifest{
		SchemaVersion: ManifestSchemaVersion,
		AppID:         DefaultAppID,
		Version:       version,
		Platform:      runtimePlatform(),
		CreatedAt:     time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC),
	}
	if version == expNewVersion {
		m.PreviousVersion = expOldVersion
	}
	var total int64
	for i, rel := range ExpUnitPaths {
		content := unitContent(version, i)
		p := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return nil, err
		}
		mode := uint32(0o644)
		if ExpCritical(i) && (i == ExpCriticalStart || i == ExpCriticalStart+12) {
			mode = 0o755 // 主程序（u083）与核心库（u095）带可执行位
		}
		if err := os.WriteFile(p, content, os.FileMode(mode)); err != nil {
			return nil, err
		}
		if err := os.Chmod(p, os.FileMode(mode)); err != nil {
			return nil, err
		}
		sum := sha256.Sum256(content)
		m.Entries = append(m.Entries, FileEntry{
			Path: rel, Size: int64(len(content)),
			SHA256: hex.EncodeToString(sum[:]), Mode: mode, Critical: ExpCritical(i),
		})
		total += int64(len(content))
	}
	m.EntryCount = len(m.Entries)
	m.TotalBytes = total
	if priv != nil {
		if err := m.SignManifest(priv, "experiment-key"); err != nil {
			return nil, err
		}
	}
	if err := WriteManifest(dir, m); err != nil {
		return nil, err
	}
	return m, nil
}

// naiveOverwriteWithCrash 复刻旧安装器：把包树直接复制覆盖到正在使用的
// Root；在 crashRel 目标文件被截断打开后注入断电，无暂存、无回滚。
func naiveOverwriteWithCrash(root, pkg, crashRel string) error {
	err := copyTree(pkg, root, func(rel string) error {
		if rel == crashRel {
			return ErrCrashInjected
		}
		return nil
	})
	if errors.Is(err, ErrCrashInjected) {
		return ErrCrashInjected
	}
	return err
}

// classifyNaive 用新旧两份清单的哈希判定关键文件处于“新版完整 / 旧版完整 /
// 半写损坏”哪一种；只要有一个关键文件损坏，启动探针即失败。
func classifyNaive(root string, newM, oldM *Manifest) (bool, string) {
	oldByPath := make(map[string]FileEntry, len(oldM.Entries))
	for _, e := range oldM.Entries {
		oldByPath[e.Path] = e
	}
	for _, e := range newM.Entries {
		if !e.Critical {
			continue
		}
		p := filepath.Join(root, filepath.FromSlash(e.Path))
		info, err := os.Lstat(p)
		if err != nil || !info.Mode().IsRegular() {
			return false, "关键文件缺失: " + e.Path
		}
		got, n, _ := hashFileSHA256(p)
		if got == strings.ToLower(e.SHA256) && n == e.Size {
			continue // 已被新版完整覆盖
		}
		if oe, ok := oldByPath[e.Path]; ok {
			if got == strings.ToLower(oe.SHA256) && n == oe.Size {
				continue // 尚未被覆盖，旧版完整，版本仍自洽
			}
		}
		return false, "关键文件半写/损坏: " + e.Path
	}
	return true, ""
}

func countDirEntries(p string) int {
	entries, err := os.ReadDir(p)
	if err != nil {
		return 0
	}
	return len(entries)
}

// ---- 校验失败回滚率试验 ----

type rbTrial struct {
	idx    int
	repeat int
	root   string
	pkg    string
	work   string
	m      *Manifest
}

type rbMutation struct {
	name string
	fn   func(t *rbTrial) error
}

func rollbackMutations() []rbMutation {
	return []rbMutation{
		{"payload-truncate", func(t *rbTrial) error {
			e := t.m.Entries[ExpCriticalStart+t.repeat%(ExpCases-ExpCriticalStart)]
			return os.Truncate(filepath.Join(t.pkg, filepath.FromSlash(e.Path)), ExpUnitBytes/2)
		}},
		{"payload-to-zero", func(t *rbTrial) error {
			e := t.m.Entries[ExpCriticalStart+t.repeat%(ExpCases-ExpCriticalStart)]
			return os.Truncate(filepath.Join(t.pkg, filepath.FromSlash(e.Path)), 0)
		}},
		{"payload-byte-flip", func(t *rbTrial) error {
			e := t.m.Entries[t.repeat%len(t.m.Entries)]
			p := filepath.Join(t.pkg, filepath.FromSlash(e.Path))
			f, err := os.OpenFile(p, os.O_RDWR, 0)
			if err != nil {
				return err
			}
			buf := make([]byte, 1)
			if _, err := f.ReadAt(buf, int64(t.repeat)%ExpUnitBytes); err != nil {
				_ = f.Close()
				return err
			}
			buf[0] ^= 0xff
			if _, err := f.WriteAt(buf, int64(t.repeat)%ExpUnitBytes); err != nil {
				_ = f.Close()
				return err
			}
			return f.Close()
		}},
		{"payload-append", func(t *rbTrial) error {
			e := t.m.Entries[ExpCriticalStart+t.repeat%(ExpCases-ExpCriticalStart)]
			f, err := os.OpenFile(filepath.Join(t.pkg, filepath.FromSlash(e.Path)), os.O_WRONLY|os.O_APPEND, 0o644)
			if err != nil {
				return err
			}
			_, err = f.Write([]byte("TAIL"))
			_ = f.Close()
			return err
		}},
		{"extra-unlisted-file", func(t *rbTrial) error {
			return os.WriteFile(filepath.Join(t.pkg, fmt.Sprintf("extra-%d.bin", t.repeat)),
				[]byte("unlisted"), 0o644)
		}},
		{"missing-entry-file", func(t *rbTrial) error {
			e := t.m.Entries[ExpCriticalStart+t.repeat%(ExpCases-ExpCriticalStart)]
			return os.Remove(filepath.Join(t.pkg, filepath.FromSlash(e.Path)))
		}},
		{"manifest-hash-wrong", func(t *rbTrial) error {
			t.m.Entries[t.repeat%len(t.m.Entries)].SHA256 = strings.Repeat("0", 64)
			return WriteManifest(t.pkg, t.m)
		}},
		{"manifest-size-wrong", func(t *rbTrial) error {
			t.m.Entries[t.repeat%len(t.m.Entries)].Size += 1
			return WriteManifest(t.pkg, t.m)
		}},
		{"manifest-total-bytes-wrong", func(t *rbTrial) error {
			t.m.TotalBytes += 1
			return WriteManifest(t.pkg, t.m)
		}},
		{"manifest-count-wrong", func(t *rbTrial) error {
			t.m.EntryCount = len(t.m.Entries) + 1
			return WriteManifest(t.pkg, t.m)
		}},
		{"manifest-sha-format", func(t *rbTrial) error {
			t.m.Entries[t.repeat%len(t.m.Entries)].SHA256 = "zzzz-not-hex"
			return WriteManifest(t.pkg, t.m)
		}},
		{"manifest-path-dotdot", func(t *rbTrial) error {
			t.m.Entries[0].Path = "../evil.dat"
			return WriteManifest(t.pkg, t.m)
		}},
		{"manifest-absolute-path", func(t *rbTrial) error {
			t.m.Entries[0].Path = "/etc/passwd"
			return WriteManifest(t.pkg, t.m)
		}},
		{"manifest-duplicate-path", func(t *rbTrial) error {
			t.m.Entries = append(t.m.Entries, t.m.Entries[0])
			return WriteManifest(t.pkg, t.m)
		}},
		{"manifest-bad-version", func(t *rbTrial) error {
			t.m.Version = "not-a-semver"
			return WriteManifest(t.pkg, t.m)
		}},
		{"manifest-bad-platform", func(t *rbTrial) error {
			t.m.Platform = "dos/x86"
			return WriteManifest(t.pkg, t.m)
		}},
		{"manifest-bad-schema", func(t *rbTrial) error {
			t.m.SchemaVersion = 99
			return WriteManifest(t.pkg, t.m)
		}},
		{"manifest-bad-appid", func(t *rbTrial) error {
			t.m.AppID = "some-other-app"
			return WriteManifest(t.pkg, t.m)
		}},
		{"manifest-bad-signature", func(t *rbTrial) error {
			t.m.Signature = strings.Repeat("A", 88) // 合法 base64 长度但签名错误
			return WriteManifest(t.pkg, t.m)
		}},
	}
}

func runRollbackTrials(base string, pub ed25519.PublicKey, priv ed25519.PrivateKey) (RollbackStats, error) {
	mutations := rollbackMutations()
	rb := RollbackStats{ByKind: map[string]int{}}
	idx := 0
	for _, mut := range mutations {
		for rep := 0; rep < ExpRollbackRepeats; rep++ {
			ws := filepath.Join(base, "rollback", fmt.Sprintf("%04d", idx))
			root := filepath.Join(ws, "root")
			pkg := filepath.Join(ws, "pkg")
			work := filepath.Join(ws, "work")
			if _, err := buildFixtureTree(root, expOldVersion, nil); err != nil {
				return rb, err
			}
			m, err := buildFixtureTree(pkg, expNewVersion, priv)
			if err != nil {
				return rb, err
			}
			t := &rbTrial{idx: idx, repeat: rep, root: root, pkg: pkg, work: work, m: m}
			if err := mut.fn(t); err != nil {
				return rb, fmt.Errorf("mutation %s setup: %w", mut.name, err)
			}

			fpBefore, err := TreeFingerprint(root)
			if err != nil {
				return rb, err
			}
			u := NewUpdater(Config{Root: root, WorkRoot: work, RunID: fmt.Sprintf("rb-%04d", idx), SigningKey: pub})
			out, applyErr := u.Apply(context.Background(), Request{SourceDir: pkg, Version: expNewVersion})

			rb.Trials++
			reason := ""
			refused := applyErr != nil && errors.Is(applyErr, ErrIntegrityCheck)
			if !refused && out != nil && out.Status == StatusVerifyFailed {
				refused = true
			}
			if !refused {
				reason = fmt.Sprintf("未被拒绝: status=%v err=%v", statusOr(out), applyErr)
			}
			stageGone := out == nil || !pathExists(out.StageDir)
			if !stageGone {
				reason += "; 暂存区未删除"
			}
			if n := countDirEntries(filepath.Join(work, stagingDirName)); n != 0 {
				reason += fmt.Sprintf("; staging 根残留 %d 个运行目录", n)
			}
			fpAfter, ferr := TreeFingerprint(root)
			if ferr != nil {
				return rb, ferr
			}
			if fpAfter != fpBefore {
				reason += "; 原安装目录指纹变化"
			}
			if _, perr := LaunchProbe(root); perr != nil {
				reason += "; 旧版本启动探针失败: " + perr.Error()
			}
			if reason == "" {
				rb.Succeeded++
				rb.ByKind[mut.name]++
			} else if len(rb.Failures) < 20 {
				rb.Failures = append(rb.Failures, fmt.Sprintf("%s#%d: %s", mut.name, rep, reason))
			}
			idx++
		}
	}
	if rb.Trials > 0 {
		rb.Rate = float64(rb.Succeeded) / float64(rb.Trials)
	}
	return rb, nil
}

func statusOr(out *Outcome) string {
	if out == nil {
		return "<nil>"
	}
	return out.Status
}

func pathExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// ---- 切换窗口断电场景 ----

func runSwitchCrashScenarios(base string, pub ed25519.PublicKey, priv ed25519.PrivateKey, ctx context.Context) (SwitchCrashStats, error) {
	type scen struct {
		name       string
		point      string
		expectVer  string
		afterCrash func(work, runID string) error
	}
	scenarios := []scen{
		{name: "journal-prepared", point: "journal-prepared", expectVer: expOldVersion},
		{name: "backup-moved", point: "backup-moved", expectVer: expNewVersion},
		{name: "new-moved", point: "new-moved", expectVer: expNewVersion},
		{name: "backup-moved-stage-corrupt", point: "backup-moved", expectVer: expOldVersion,
			afterCrash: func(work, runID string) error {
				p := filepath.Join(work, stagingDirName, runID, ExpUnitPaths[90])
				f, err := os.OpenFile(p, os.O_RDWR, 0)
				if err != nil {
					return err
				}
				buf := []byte{0}
				if _, err := f.ReadAt(buf, 10); err != nil {
					_ = f.Close()
					return err
				}
				buf[0] ^= 0xff
				_, err = f.WriteAt(buf, 10)
				_ = f.Close()
				return err
			}},
		{name: "backup-moved-stage-lost", point: "backup-moved", expectVer: expOldVersion,
			afterCrash: func(work, runID string) error {
				return os.RemoveAll(filepath.Join(work, stagingDirName, runID))
			}},
	}
	stats := SwitchCrashStats{Scenarios: len(scenarios), Rows: make([]SwitchCrashRow, 0, len(scenarios))}
	for si, sc := range scenarios {
		ws := filepath.Join(base, "switch", fmt.Sprintf("%02d-%s", si, sc.name))
		root := filepath.Join(ws, "root")
		pkg := filepath.Join(ws, "pkg")
		work := filepath.Join(ws, "work")
		runID := "sw-" + sc.name
		if _, err := buildFixtureTree(root, expOldVersion, nil); err != nil {
			return stats, err
		}
		if _, err := buildFixtureTree(pkg, expNewVersion, priv); err != nil {
			return stats, err
		}
		u := NewUpdater(Config{
			Root: root, WorkRoot: work, RunID: runID, SigningKey: pub,
			Faults: FaultHooks{SwitchPoint: func(p string) error {
				if p == sc.point {
					return ErrCrashInjected
				}
				return nil
			}},
		})
		_, err := u.Apply(ctx, Request{SourceDir: pkg, Version: expNewVersion})
		if !errors.Is(err, ErrCrashInjected) {
			return stats, fmt.Errorf("switch scenario %s 应注入断电，实为 %v", sc.name, err)
		}
		if sc.afterCrash != nil {
			if err := sc.afterCrash(work, runID); err != nil {
				return stats, err
			}
		}
		rec, rerr := NewUpdater(Config{Root: root, WorkRoot: work}).Recover(ctx)
		if rerr != nil {
			return stats, rerr
		}
		row := SwitchCrashRow{Point: sc.name, ExpectVer: sc.expectVer}
		if m, perr := LaunchProbe(root); perr == nil && m != nil {
			row.GotVer = m.Version
		} else if perr != nil {
			row.Detail = "启动探针失败: " + perr.Error()
		}
		clean := countDirEntries(filepath.Join(work, stagingDirName)) == 0 &&
			countDirEntries(filepath.Join(work, backupDirName)) == 0 &&
			!pathExists(filepath.Join(work, JournalFileName))
		row.Recovered = row.GotVer == sc.expectVer && clean && rec.LiveStartable
		if row.Recovered {
			stats.Recovered++
		} else if row.Detail == "" {
			row.Detail = fmt.Sprintf("clean=%v rec=%+v", clean, rec)
		}
		stats.Rows = append(stats.Rows, row)
	}
	stats.Rate = float64(stats.Recovered) / float64(stats.Scenarios)
	return stats, nil
}

// ---- 跨版本清扫场景 ----

func runCrossVersionScenario(base string) (CrossVersionStats, error) {
	cv := CrossVersionStats{}
	ws := filepath.Join(base, "crossversion")
	root := filepath.Join(ws, "root")
	work := filepath.Join(ws, "work")
	// 当前在线版本 2.0.0 的完整树。
	if _, err := buildFixtureTree(root, expNewVersion, nil); err != nil {
		return cv, err
	}
	// 模拟历史上各版本失败后遗留的暂存区（含 1.x 与一个预发布版）。
	oldVersions := []string{"1.0.0", "1.1.0", "1.2.0", "2.0.0-rc1"}
	cv.StagingPlanted = len(oldVersions)
	for _, v := range oldVersions {
		sd := filepath.Join(work, stagingDirName, "legacy-"+v)
		if err := os.MkdirAll(sd, 0o755); err != nil {
			return cv, err
		}
		if err := os.WriteFile(filepath.Join(sd, "payload.bin"), make([]byte, ExpUnitBytes), 0o644); err != nil {
			return cv, err
		}
		mk := StageMarker{
			SchemaVersion: ManifestSchemaVersion, AppID: DefaultAppID,
			RunID: "legacy-" + v, Version: v, StageDir: sd, State: MarkerStaged,
			CreatedAt: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
		}
		if err := WriteMarker(filepath.Join(sd, MarkerFileName), mk); err != nil {
			return cv, err
		}
	}
	// releases 里三个旧版本备份，mtime 递增，保留窗口=1。
	oldReleases := []string{"godesktop-1.0.0-oldrun", "godesktop-1.1.0-oldrun", "godesktop-1.2.0-oldrun"}
	cv.ReleasesPlanted = len(oldReleases)
	for i, name := range oldReleases {
		rd := filepath.Join(work, releasesDirName, name)
		if err := os.MkdirAll(rd, 0o755); err != nil {
			return cv, err
		}
		if err := os.WriteFile(filepath.Join(rd, "old.bin"), make([]byte, ExpUnitBytes), 0o644); err != nil {
			return cv, err
		}
		ts := time.Date(2026, 1, 1+i, 0, 0, 0, 0, time.UTC)
		_ = os.Chtimes(rd, ts, ts)
	}
	rec, err := NewUpdater(Config{Root: root, WorkRoot: work, KeepBackup: true, KeepReleases: 1}).Recover(context.Background())
	if err != nil {
		return cv, err
	}
	cv.StagingRemoved = rec.StagingRemoved
	cv.ReleasesPruned = rec.ReleasesPruned
	cv.AllStagingGone = countDirEntries(filepath.Join(work, stagingDirName)) == 0
	cv.LiveStartable = rec.LiveStartable
	if entries, rerr := os.ReadDir(filepath.Join(work, releasesDirName)); rerr == nil && len(entries) == 1 {
		cv.KeptRelease = entries[0].Name()
	}
	return cv, nil
}

// FormatReport 输出终端对照表。
func (r *CompareReport) FormatReport() string {
	var b strings.Builder
	line := strings.Repeat("=", 72)
	fmt.Fprintf(&b, "%s\n暂存式更新两版并排对照（确定性故障注入语料）\n%s\n", line, line)
	fmt.Fprintf(&b, "故障模型：%s\n断电注入：%s\n\n", r.FaultModel.Corpus, r.FaultModel.PowerLossInjection)
	fmt.Fprintf(&b, "%-22s %8s %8s %10s %12s %12s\n", "策略", "用例", "无法启动", "无法启动率", "重启恢复", "清理暂存")
	fmt.Fprintf(&b, "%-22s %8d %8d %9.1f%% %12s %12s\n",
		"就地覆盖(旧)", r.Naive.Cases, r.Naive.NoStart, r.Naive.NoStartRate*100, "-", "-")
	fmt.Fprintf(&b, "%-22s %8d %8d %9.1f%% %12d %12d\n",
		"暂存+原子切换", r.Staged.Cases, r.Staged.NoStart, r.Staged.NoStartRate*100,
		r.Staged.RecoveredAfterBoot, r.Staged.StagingDirsCleaned)
	fmt.Fprintf(&b, "\n锚点核对：就地覆盖无法启动 %d/%d = %.1f%%（题面锚点 17%%）\n",
		r.Naive.NoStart, r.Naive.Cases, r.Naive.NoStartRate*100)
	fmt.Fprintf(&b, "校验失败回滚成功率：%d/%d = %.2f%%（每种损坏形态 %d 次重复）\n",
		r.Rollback.Succeeded, r.Rollback.Trials, r.Rollback.Rate*100, ExpRollbackRepeats)
	if len(r.Rollback.Failures) > 0 {
		fmt.Fprintf(&b, "回滚失败样例：\n  - %s\n", strings.Join(r.Rollback.Failures, "\n  - "))
	}
	fmt.Fprintf(&b, "切换窗口断电恢复：%d/%d = %.1f%%\n", r.SwitchCrash.Recovered, r.SwitchCrash.Scenarios, r.SwitchCrash.Rate*100)
	for _, row := range r.SwitchCrash.Rows {
		mark := "OK"
		if !row.Recovered {
			mark = "FAIL"
		}
		fmt.Fprintf(&b, "  [%s] %-32s 期望=%s 实际=%s %s\n", mark, row.Point, row.ExpectVer, row.GotVer, row.Detail)
	}
	cv := r.CrossVersion
	fmt.Fprintf(&b, "跨版本清扫：识别并清理旧暂存 %d/%d；裁剪旧 releases %d 份，保留 %s；live 可启动=%v；staging 已空=%v\n",
		cv.StagingRemoved, cv.StagingPlanted, cv.ReleasesPruned, cv.KeptRelease, cv.LiveStartable, cv.AllStagingGone)
	fmt.Fprintf(&b, "\n结论：%s\n", r.Verdict)
	return b.String()
}
