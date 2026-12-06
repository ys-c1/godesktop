// 安装编排：把“写暂存 → 校验 → 预写日志 → 两条原子 rename 切换 → 收尾”
// 串成一条可断电恢复的管线。所有故障注入点都保留现场，交给 Recover  reconciliation。
package update

import (
	"context"
	"crypto/ed25519"
	crand "crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const (
	stagingDirName  = "staging"
	backupDirName   = "backup"
	releasesDirName = "releases"

	// Outcome 状态。
	StatusCommitted     = "committed"
	StatusVerifyFailed  = "verify-failed"
	StatusFailed        = "failed"
	StatusCrashInjected = "crash-injected"
)

// ErrLayout 表示安装根/工作根配置非法。
var ErrLayout = errors.New("安装布局非法")

// FaultHooks 是故障注入钩子，仅供对照实验与断电测试使用；生产留空。
type FaultHooks struct {
	// AfterStageFileOpen 在暂存复制中，目标文件已创建并截断、内容尚未写入
	// 时以相对路径回调。返回 ErrCrashInjected 表示“此刻断电”，Apply 立即
	// 中止且不做任何清理，现场（半写文件 + 标记）留给下次启动的 Recover。
	AfterStageFileOpen func(rel string) error
	// SwitchPoint 在原子切换的命名边界回调，点见 Apply 内的
	// journal-prepared / backup-moved / new-moved。
	SwitchPoint func(point string) error
}

// Config 是 Updater 的全部可调项。
type Config struct {
	// Root 是正在使用的安装目录（用户启动的程序所在目录），升级路径不变、
	// 目录内容被原子替换。
	Root string
	// WorkRoot 存放 staging/backup/releases 与切换日志；必须与 Root 同文件
	// 系统（默认是 Root 父目录下的 .<AppID>-update）。
	WorkRoot string
	AppID    string // 默认 godesktop
	// SigningKey 配置后，切换前强制验证清单 ed25519 签名。
	SigningKey ed25519.PublicKey
	// RequireSignature 在没有公钥时也要求清单带签名（默认 false：有公钥才验）。
	RequireSignature bool
	// KeepBackup 为 true 时切换完成后把旧目录移入 releases/<版本>-<runID>
	// 保留一份回滚副本；false（默认）在切换提交后删除备份。
	KeepBackup bool
	// KeepReleases 是 releases/ 的跨版本保留份数，默认 1。
	KeepReleases int
	// Now 可注入时钟（测试）。
	Now func() time.Time
	// RunID 可覆盖运行 ID（对照实验需要确定性路径）；默认时间+随机。
	RunID string
	// Faults 故障注入。
	Faults FaultHooks
}

// Request 描述一次更新安装的输入。
type Request struct {
	// Version 目标版本；非空时必须与清单 Version 一致。
	Version string
	// PreviousVersion 来源版本（记录用；实际旧版本以 Root 内清单为准）。
	PreviousVersion string
	// SourceDir 是已解压的包目录（含 manifest.json 与条目），与 ArchivePath 二选一。
	SourceDir string
	// ArchivePath 是 tar.gz 安装包；提供 PackageSHA256/PackageSize 时先核归档摘要。
	ArchivePath    string
	PackageSHA256  string
	PackageSize    int64
	AllowDowngrade bool
}

// Outcome 是一次 Apply 的结果。
type Outcome struct {
	Status       string           `json:"status"`
	RunID        string           `json:"runId"`
	LiveDir      string           `json:"liveDir"`
	WorkRoot     string           `json:"workRoot"`
	StageDir     string           `json:"stageDir"`
	BackupDir    string           `json:"backupDir,omitempty"`
	OldVersion   string           `json:"oldVersion,omitempty"`
	NewVersion   string           `json:"newVersion,omitempty"`
	Report       *IntegrityReport `json:"report,omitempty"`
	RolledBack   bool             `json:"rolledBack"`
	StageRemoved bool             `json:"stageRemoved"`
	BackupKept   string           `json:"backupKept,omitempty"`
}

// Layout 是一次运行涉及的全部路径。
type Layout struct {
	Root        string
	WorkRoot    string
	StagingRoot string
	BackupRoot  string
	ReleaseRoot string
	RunID       string
	StageDir    string
	BackupDir   string
	JournalPath string
	MarkerPath  string
}

// Updater 执行暂存式更新；零值不可用，请用 NewUpdater。
type Updater struct {
	cfg Config
	now func() time.Time
}

// NewUpdater 构造安装器并补齐默认值。
func NewUpdater(cfg Config) *Updater {
	if strings.TrimSpace(cfg.Root) == "" {
		// 仍允许构造，Apply/Recover 会返回 ErrLayout；便于部分测试传空再校验。
	}
	if cfg.AppID == "" {
		cfg.AppID = DefaultAppID
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.KeepReleases <= 0 {
		cfg.KeepReleases = 1
	}
	return &Updater{cfg: cfg, now: cfg.Now}
}

func (u *Updater) appID() string {
	if u.cfg.AppID == "" {
		return DefaultAppID
	}
	return u.cfg.AppID
}

// LayoutFor 导出路径解析（测试与运维工具用）。
func (u *Updater) LayoutFor(runID string) Layout {
	work := u.cfg.WorkRoot
	if work == "" && u.cfg.Root != "" {
		work = filepath.Join(filepath.Dir(filepath.Clean(u.cfg.Root)), "."+u.appID()+"-update")
	}
	return Layout{
		Root:        u.cfg.Root,
		WorkRoot:    work,
		StagingRoot: filepath.Join(work, stagingDirName),
		BackupRoot:  filepath.Join(work, backupDirName),
		ReleaseRoot: filepath.Join(work, releasesDirName),
		RunID:       runID,
		StageDir:    filepath.Join(work, stagingDirName, runID),
		BackupDir:   filepath.Join(work, backupDirName, runID),
		JournalPath: filepath.Join(work, JournalFileName),
		MarkerPath:  filepath.Join(work, stagingDirName, runID, MarkerFileName),
	}
}

func newRunID(now time.Time) string {
	var b [4]byte
	_, _ = crand.Read(b[:])
	return now.UTC().Format("20060102T150405Z") + "-" + hex.EncodeToString(b[:])
}

// CurrentInstalledVersion 读取当前安装目录的版本：优先 manifest.json，
// 其次 VERSION 文件；都没有返回空串（按未知旧版本处理，不做降级拦截）。
func CurrentInstalledVersion(root string) string {
	if m, err := ReadManifest(root); err == nil && m.Version != "" {
		return m.Version
	}
	if b, err := os.ReadFile(filepath.Join(root, "VERSION")); err == nil {
		return strings.TrimSpace(string(b))
	}
	return ""
}

// RecoverOnStartup 是“下次启动”入口：识别并清理所有版本遗留的暂存区，
// 调和切换中途断电留下的日志。root 为当前安装目录（切换中途可能暂时不存在）。
func RecoverOnStartup(root string) (*RecoveryReport, error) {
	if strings.TrimSpace(root) == "" {
		return nil, fmt.Errorf("%w: root 为空", ErrLayout)
	}
	return NewUpdater(Config{Root: root}).Recover(context.Background())
}

// Apply 执行一次暂存式更新。校验失败是预期业务结果：返回非空 Outcome
// （Status=verify-failed）与 ErrIntegrityCheck，且原目录未被改动。
func (u *Updater) Apply(ctx context.Context, req Request) (*Outcome, error) {
	if strings.TrimSpace(u.cfg.Root) == "" {
		return nil, fmt.Errorf("%w: Root 为空", ErrLayout)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	runID := u.cfg.RunID
	if runID == "" {
		runID = newRunID(u.now())
	}
	lay := u.LayoutFor(runID)
	out := &Outcome{
		Status:   StatusFailed,
		RunID:    runID,
		LiveDir:  lay.Root,
		WorkRoot: lay.WorkRoot,
		StageDir: lay.StageDir,
	}
	out.OldVersion = CurrentInstalledVersion(lay.Root)

	// 工作根目录与本次暂存目录先建好；标记第一个落盘，保证断电后可识别。
	for _, d := range []string{lay.StagingRoot, lay.BackupRoot, lay.ReleaseRoot, lay.StageDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return out, fmt.Errorf("创建工作目录 %s: %w", d, err)
		}
	}
	mk := StageMarker{
		SchemaVersion:   ManifestSchemaVersion,
		AppID:           u.appID(),
		RunID:           runID,
		Version:         req.Version,
		PreviousVersion: out.OldVersion,
		StageDir:        lay.StageDir,
		State:           MarkerCreated,
		CreatedAt:       u.now().UTC(),
		PID:             os.Getpid(),
	}
	if err := WriteMarker(lay.MarkerPath, mk); err != nil {
		return out, fmt.Errorf("写入暂存标记失败: %w", err)
	}

	// ---- 1. 把安装包完整写入暂存区 ----
	var m *Manifest
	switch {
	case req.ArchivePath != "":
		if req.PackageSHA256 != "" || req.PackageSize > 0 {
			if _, err := VerifyArchiveDigest(req.ArchivePath, req.PackageSHA256, req.PackageSize); err != nil {
				u.discardStage(lay)
				out.Status = StatusVerifyFailed
				out.RolledBack = true
				return out, err
			}
		}
		if err := ExtractTarGz(req.ArchivePath, lay.StageDir); err != nil {
			u.discardStage(lay)
			return out, err
		}
		mm, err := ReadManifest(lay.StageDir)
		if err != nil {
			u.discardStage(lay)
			out.Status = StatusVerifyFailed
			out.RolledBack = true
			return out, err
		}
		m = mm
	case req.SourceDir != "":
		mm, err := ReadManifest(req.SourceDir)
		if err != nil {
			u.discardStage(lay)
			out.Status = StatusVerifyFailed
			out.RolledBack = true
			return out, err
		}
		if err := copyTree(req.SourceDir, lay.StageDir, u.cfg.Faults.AfterStageFileOpen); err != nil {
			if errors.Is(err, ErrCrashInjected) {
				out.Status = StatusCrashInjected
				return out, fmt.Errorf("%w: 暂存写入阶段", ErrCrashInjected)
			}
			u.discardStage(lay)
			return out, err
		}
		m = mm
	default:
		u.discardStage(lay)
		return out, ErrNoPackage
	}

	out.NewVersion = m.Version
	mk.Version = m.Version
	mk.PreviousVersion = m.PreviousVersion
	mk.State = MarkerStaged
	if err := WriteMarker(lay.MarkerPath, mk); err != nil {
		u.discardStage(lay)
		return out, fmt.Errorf("刷新暂存标记失败: %w", err)
	}

	// ---- 2. 版本一致性与降级策略（切换前字段闸门） ----
	if req.Version != "" && normalizeVersion(req.Version) != normalizeVersion(m.Version) {
		u.discardStage(lay)
		out.Status = StatusVerifyFailed
		out.RolledBack = true
		return out, fmt.Errorf("%w: 请求 %s vs 清单 %s",
			ErrVersionMismatch, req.Version, m.Version)
	}
	if !req.AllowDowngrade && out.OldVersion != "" &&
		CompareSemver(m.Version, out.OldVersion) < 0 {
		u.discardStage(lay)
		out.Status = StatusVerifyFailed
		out.RolledBack = true
		return out, fmt.Errorf("%w: 目标 %s 低于当前 %s",
			ErrDowngrade, m.Version, out.OldVersion)
	}

	// ---- 3. 切换前全量完整性校验（不通过绝不碰原目录） ----
	rep := VerifyStaging(lay.StageDir, m, VerifyOptions{
		AppID:            u.appID(),
		Platform:         runtimePlatform(),
		SigningKey:       u.cfg.SigningKey,
		RequireSignature: u.cfg.RequireSignature,
		RequireMarker:    true,
	})
	out.Report = rep
	if !rep.OK {
		u.discardStage(lay) // 受控回滚：删掉整个暂存区；Root 从未被 rename/覆盖
		out.Status = StatusVerifyFailed
		out.RolledBack = true
		out.StageRemoved = true
		return out, rep.Err()
	}

	// ---- 4. 同文件系统预检（原子 rename 的前提） ----
	peer := lay.Root
	if _, err := os.Stat(lay.Root); err != nil {
		peer = filepath.Dir(lay.Root)
	}
	same, err := sameDevice(lay.StageDir, peer)
	if err != nil {
		u.discardStage(lay)
		return out, fmt.Errorf("文件系统判定失败: %w", err)
	}
	if !same {
		u.discardStage(lay)
		out.Status = StatusVerifyFailed
		out.RolledBack = true
		return out, fmt.Errorf("%w: stage=%s root=%s", ErrCrossDevice, lay.StageDir, lay.Root)
	}

	// ---- 5. 预写切换日志（prepared），随后进入原子切换序列 ----
	j := Journal{
		RunID:      runID,
		AppID:      u.appID(),
		OldVersion: out.OldVersion,
		NewVersion: m.Version,
		Root:       lay.Root,
		StageDir:   lay.StageDir,
		BackupDir:  lay.BackupDir,
		State:      JournalPrepared,
	}
	if sum, err := m.ManifestSHA256(); err == nil {
		j.ManifestSHA256 = sum
	}
	if err := WriteJournal(lay.JournalPath, j); err != nil {
		u.discardStage(lay)
		return out, fmt.Errorf("写切换日志失败: %w", err)
	}
	if err := u.switchPoint("journal-prepared"); err != nil {
		return out, err
	}

	// 5a. 第一步原子 rename：原目录 → 备份目录。
	if info, err := os.Lstat(lay.Root); err == nil {
		if !info.IsDir() {
			u.discardStage(lay)
			_ = os.Remove(lay.JournalPath)
			return out, fmt.Errorf("%w: Root 不是目录", ErrSwitch)
		}
		if err := os.Rename(lay.Root, lay.BackupDir); err != nil {
			u.discardStage(lay)
			_ = os.Remove(lay.JournalPath)
			return out, fmt.Errorf("%w: 旧目录移到备份失败（原目录未改动）: %v", ErrSwitch, err)
		}
		out.BackupDir = lay.BackupDir
		j.State = JournalBackupMoved
		if err := WriteJournal(lay.JournalPath, j); err != nil {
			// 日志刷新失败不阻断：恢复以文件系统现实为准。
			_ = err
		}
		if err := u.switchPoint("backup-moved"); err != nil {
			return out, err
		}
	} else if !os.IsNotExist(err) {
		return out, err
	}

	// 5b. 第二步原子 rename：暂存区 → 原目录路径。
	if err := os.Rename(lay.StageDir, lay.Root); err != nil {
		// 切换失败：立刻把备份还原回 Root，回到更新前状态。
		if _, berr := os.Lstat(lay.BackupDir); berr == nil {
			_ = os.Rename(lay.BackupDir, lay.Root)
		}
		u.discardStage(lay)
		_ = os.Remove(lay.JournalPath)
		return out, fmt.Errorf("%w: 暂存切换失败，已尝试还原旧目录: %v", ErrSwitch, err)
	}

	// 内部标记随暂存目录进入 live root，提交后移除；清单 manifest.json 保留，
	// 作为已安装版本的自检依据。
	_ = os.Remove(filepath.Join(lay.Root, MarkerFileName))
	j.State = JournalNewMoved
	_ = WriteJournal(lay.JournalPath, j)
	if err := u.switchPoint("new-moved"); err != nil {
		return out, err
	}

	// ---- 6. 收尾：备份保留策略 + 日志清理 ----
	if u.cfg.KeepBackup {
		oldTag := out.OldVersion
		if oldTag == "" {
			oldTag = "unknown"
		}
		dest := filepath.Join(lay.ReleaseRoot, fmt.Sprintf("%s-%s-%s", u.appID(), oldTag, runID))
		_ = os.MkdirAll(lay.ReleaseRoot, 0o755)
		if err := os.Rename(lay.BackupDir, dest); err != nil {
			_ = os.RemoveAll(lay.BackupDir)
		} else {
			out.BackupKept = dest
		}
		u.pruneReleases()
	} else {
		_ = os.RemoveAll(lay.BackupDir)
	}
	j.State = JournalCommitted
	_ = WriteJournal(lay.JournalPath, j)
	_ = os.Remove(lay.JournalPath)

	out.Status = StatusCommitted
	out.StageRemoved = true
	return out, nil
}

func (u *Updater) switchPoint(point string) error {
	if u.cfg.Faults.SwitchPoint == nil {
		return nil
	}
	if err := u.cfg.Faults.SwitchPoint(point); err != nil {
		if errors.Is(err, ErrCrashInjected) {
			return fmt.Errorf("%w at switch point %s", ErrCrashInjected, point)
		}
		return err
	}
	return nil
}

// discardStage 是校验/前置失败时的受控回滚：删除本次暂存区。
// 此时 Root 从未被 rename 或写入，原安装完整。
func (u *Updater) discardStage(lay Layout) {
	_ = os.RemoveAll(lay.StageDir)
}

// pruneReleases 按修改时间（同名再按名称）保留最新 KeepReleases 个版本副本，
// 跨版本清理旧备份。
func (u *Updater) pruneReleases() {
	root := u.LayoutFor(u.cfg.RunID).ReleaseRoot
	entries, err := os.ReadDir(root)
	if err != nil {
		return
	}
	type item struct {
		name string
		mod  time.Time
	}
	var items []item
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		items = append(items, item{e.Name(), info.ModTime()})
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].mod.Equal(items[j].mod) {
			return items[i].name > items[j].name
		}
		return items[i].mod.After(items[j].mod)
	})
	keep := u.cfg.KeepReleases
	if keep < 1 {
		keep = 1
	}
	for i, it := range items {
		if i < keep {
			continue
		}
		_ = os.RemoveAll(filepath.Join(root, it.name))
	}
}

// copyTree 把 src 整棵树复制到 dst，保留普通文件权限；拒绝符号链接与
// 非普通文件。afterOpen 在目标文件截断后、内容写入前回调（断电注入点）。
func copyTree(src, dst string, afterOpen func(rel string) error) error {
	return filepath.WalkDir(src, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if rel == "." {
			return nil
		}
		target := filepath.Join(dst, filepath.FromSlash(rel))
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		if d.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("%w: 源树含符号链接 %s", ErrUnsafePackage, rel)
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("%w: 源树含非普通文件 %s", ErrUnsafePackage, rel)
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		in, err := os.Open(p)
		if err != nil {
			return err
		}
		out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, info.Mode().Perm())
		if err != nil {
			_ = in.Close()
			return err
		}
		if afterOpen != nil {
			if herr := afterOpen(rel); herr != nil {
				_ = out.Close()
				_ = in.Close()
				return herr
			}
		}
		if _, err := io.Copy(out, in); err != nil {
			_ = out.Close()
			_ = in.Close()
			return err
		}
		if err := out.Close(); err != nil {
			_ = in.Close()
			return err
		}
		if err := in.Close(); err != nil {
			return err
		}
		return os.Chmod(target, info.Mode().Perm())
	})
}
