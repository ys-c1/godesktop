// 启动恢复：应用每次启动应调用 RecoverOnStartup。
//
// 三件事：
//  1. 调和切换日志：按文件系统现实判定断电落在哪个 rename 之间，能补完就
//     补完（暂存已校验过），暂存损坏/丢失就把备份 rename 回 Root；
//  2. 清扫 staging/ 下所有带 stage.json 标记的暂存目录——标记里带 AppID
//     与 Version，但清扫不按版本过滤，所以 1.x 升级留下的旧暂存在 2.x
//     启动时同样被清掉，不会“失败一次多占一份磁盘”；
//  3. 清理 backup/ 孤儿与 releases/ 中超出保留份数的跨版本旧副本。
package update

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// RecoveryAction 记录一次具体清理/调和动作。
type RecoveryAction struct {
	Kind   string `json:"kind"` // clean-staging | complete-switch | restore-backup | remove-backup | prune-release | remove-journal | remove-temp
	Path   string `json:"path"`
	Detail string `json:"detail,omitempty"`
	Bytes  int64  `json:"bytes,omitempty"`
}

// RecoveryReport 是一次启动恢复的完整结果。
type RecoveryReport struct {
	WorkRoot   string    `json:"workRoot"`
	StartedAt  time.Time `json:"startedAt"`
	FinishedAt time.Time `json:"finishedAt"`

	JournalFound  bool   `json:"journalFound"`
	SwitchOutcome string `json:"switchOutcome"` // none | completed | restored | resolved

	StagingScanned       int   `json:"stagingScanned"`
	StagingRecognized    int   `json:"stagingRecognized"`
	StagingRemoved       int   `json:"stagingRemoved"`
	OrphanStagingRemoved int   `json:"orphanStagingRemoved"`
	StagingBytesFreed    int64 `json:"stagingBytesFreed"`

	BackupsRemoved int   `json:"backupsRemoved"`
	ReleasesPruned int   `json:"releasesPruned"`
	BytesFreed     int64 `json:"bytesFreed"`

	LiveVersion   string           `json:"liveVersion,omitempty"`
	LiveStartable bool             `json:"liveStartable"`
	Actions       []RecoveryAction `json:"actions,omitempty"`
	Unknown       []string         `json:"unknownDirs,omitempty"`
}

// Recover 在下次启动时执行识别与清理。任何单项失败都记录在报告里，
// 不返回致命错误（启动流程不应被清理逻辑阻断）；布局完全不可用时才返回错误。
func (u *Updater) Recover(ctx context.Context) (*RecoveryReport, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if strings.TrimSpace(u.cfg.Root) == "" {
		return nil, fmt.Errorf("%w: Root 为空", ErrLayout)
	}
	lay := u.LayoutFor("recover")
	r := &RecoveryReport{
		WorkRoot:  lay.WorkRoot,
		StartedAt: u.now().UTC(),
	}

	// WorkRoot 尚不存在 = 从未有过暂存/切换，直接做一次 live 探针即可。
	if _, err := os.Stat(lay.WorkRoot); os.IsNotExist(err) {
		u.probeLive(r)
		r.FinishedAt = u.now().UTC()
		return r, nil
	}

	// 1. 切换日志调和（必须先于暂存清扫：日志引用的 Stage/Backup 还要用）。
	if j, err := ReadJournal(lay.JournalPath); err == nil {
		r.JournalFound = true
		u.reconcileJournal(lay, j, r)
	} else if !os.IsNotExist(err) {
		r.Actions = append(r.Actions, RecoveryAction{
			Kind: "remove-journal", Path: lay.JournalPath,
			Detail: "日志损坏无法读取，按无日志处理: " + err.Error(),
		})
		_ = os.Remove(lay.JournalPath)
	}
	// 日志原子写可能留下的临时文件。
	if entries, err := os.ReadDir(lay.WorkRoot); err == nil {
		for _, e := range entries {
			if !e.IsDir() && strings.HasPrefix(e.Name(), JournalFileName+".tmp-") {
				p := filepath.Join(lay.WorkRoot, e.Name())
				b := regularSize(p)
				_ = os.Remove(p)
				r.addBytes(b)
				r.Actions = append(r.Actions, RecoveryAction{Kind: "remove-temp", Path: p, Bytes: b})
			}
		}
	}

	// 2. 清扫所有版本的遗留暂存区。
	u.sweepStaging(lay, r)

	// 3. 清理 backup 孤儿并按保留窗口裁剪 releases（跨版本）。
	u.sweepBackupsAndReleases(lay, r)

	// 4. 对最终 live 目录做启动自检。
	u.probeLive(r)

	r.FinishedAt = u.now().UTC()
	return r, nil
}

func (r *RecoveryReport) addBytes(n int64) {
	r.BytesFreed += n
}

// reconcileJournal 以文件系统现实为准调和一次未完成的切换。
func (u *Updater) reconcileJournal(lay Layout, j *Journal, r *RecoveryReport) {
	// 日志里的 stage/backup 路径必须在本 WorkRoot 内，拒绝被篡改的越界路径
	// （Root 是 WorkRoot 的兄弟目录，属于布局本身，不做此限制）。
	if !withinDir(lay.WorkRoot, j.StageDir) || !withinDir(lay.WorkRoot, j.BackupDir) {
		r.Actions = append(r.Actions, RecoveryAction{
			Kind: "remove-journal", Path: lay.JournalPath,
			Detail: "日志引用路径越出 WorkRoot，拒绝执行并丢弃日志",
		})
		_ = os.Remove(lay.JournalPath)
		return
	}

	rootExists := pathIsDir(lay.Root)
	backupExists := pathIsDir(j.BackupDir)
	stageExists := pathIsDir(j.StageDir)

	switch {
	case !rootExists && backupExists && stageExists:
		// 断电在“旧目录已 rename 走、新暂存还没 rename 进 Root”之间。
		// 暂存是切换前刚通过全量校验的；重启后再校一次，能过就补完切换。
		m, err := ReadManifest(j.StageDir)
		if err == nil {
			rep := VerifyStaging(j.StageDir, m, VerifyOptions{AppID: u.appID()})
			if rep.OK {
				if err := os.Rename(j.StageDir, lay.Root); err == nil {
					_ = os.Remove(filepath.Join(lay.Root, MarkerFileName))
					r.SwitchOutcome = "completed"
					r.Actions = append(r.Actions, RecoveryAction{
						Kind: "complete-switch", Path: lay.Root,
						Detail: fmt.Sprintf("补完切换到 %s（run=%s）", j.NewVersion, j.RunID),
					})
					u.finalizeBackupForRecovery(j.BackupDir, j.NewVersion, j.RunID, r)
					_ = os.Remove(lay.JournalPath)
					return
				}
			} else {
				r.Actions = append(r.Actions, RecoveryAction{
					Kind: "complete-switch", Path: j.StageDir,
					Detail: "重启后暂存复检失败: " + rep.FailureSummary(),
				})
			}
		}
		// 暂存不可用（损坏/丢失）→ 还原旧目录。
		u.restoreBackup(j.BackupDir, lay.Root, j.OldVersion, r)
		_ = os.Remove(lay.JournalPath)

	case !rootExists && backupExists && !stageExists:
		// 新暂存已不存在，唯一活路是备份的旧目录。
		u.restoreBackup(j.BackupDir, lay.Root, j.OldVersion, r)
		_ = os.Remove(lay.JournalPath)

	case rootExists && backupExists:
		// 第二步 rename 已完成（或此前已还原过）。按 Root 内清单版本判定。
		if m, err := ReadManifest(lay.Root); err == nil && m.Version == j.NewVersion {
			r.SwitchOutcome = "resolved"
			r.Actions = append(r.Actions, RecoveryAction{
				Kind: "complete-switch", Path: lay.Root,
				Detail: fmt.Sprintf("切换实际已完成到 %s，清理中断收尾", j.NewVersion),
			})
			_ = os.Remove(filepath.Join(lay.Root, MarkerFileName))
			u.finalizeBackupForRecovery(j.BackupDir, j.NewVersion, j.RunID, r)
			_ = os.Remove(lay.JournalPath)
			return
		}
		// Root 仍是旧版本：备份与 Root 内容同源，删掉孤儿备份即可。
		r.SwitchOutcome = "resolved"
		u.removeTreeCounted(j.BackupDir, "remove-backup",
			fmt.Sprintf("Root 仍为旧版 %s，备份为同源副本", j.OldVersion), r)
		_ = os.Remove(lay.JournalPath)

	case rootExists && !backupExists:
		// 切换已完整收尾，或断电发生在第一条 rename 之前（stage 由清扫处理）。
		r.SwitchOutcome = "none"
		_ = os.Remove(lay.JournalPath)
	}
}

// restoreBackup 把备份目录 rename 回 Root（回滚）。
func (u *Updater) restoreBackup(backup, root, oldVersion string, r *RecoveryReport) {
	if err := os.Rename(backup, root); err != nil {
		r.Actions = append(r.Actions, RecoveryAction{
			Kind: "restore-backup", Path: backup,
			Detail: "还原失败: " + err.Error(),
		})
		return
	}
	r.SwitchOutcome = "restored"
	r.Actions = append(r.Actions, RecoveryAction{
		Kind: "restore-backup", Path: root,
		Detail: fmt.Sprintf("校验/切换中断，已把旧版本 %s 还原到安装目录", oldVersion),
	})
}

// finalizeBackupForRecovery 按保留策略处置切换窗口里留下的备份。
func (u *Updater) finalizeBackupForRecovery(backupDir, version, runID string, r *RecoveryReport) {
	if u.cfg.KeepBackup {
		dest := filepath.Join(u.LayoutFor(runID).ReleaseRoot,
			fmt.Sprintf("%s-%s-%s", u.appID(), version, runID))
		_ = os.MkdirAll(filepath.Dir(dest), 0o755)
		if err := os.Rename(backupDir, dest); err != nil {
			u.removeTreeCounted(backupDir, "remove-backup", "保留副本移动失败，改为删除", r)
			return
		}
		r.Actions = append(r.Actions, RecoveryAction{Kind: "prune-release", Path: dest, Detail: "保留为回滚副本"})
		u.pruneReleasesAndReport(r)
		return
	}
	u.removeTreeCounted(backupDir, "remove-backup", "切换已确认，删除旧目录备份", r)
}

// sweepStaging 扫描 staging 根：标记可识别（任意版本）即删；
// 无标记但内含本 AppID 清单的孤儿目录也删；空目录删除；其余上报 Unknown。
func (u *Updater) sweepStaging(lay Layout, r *RecoveryReport) {
	entries, err := os.ReadDir(lay.StagingRoot)
	if err != nil {
		return // 没有 staging 根就没有遗留
	}
	for _, e := range entries {
		p := filepath.Join(lay.StagingRoot, e.Name())
		if !e.IsDir() {
			// 暂存根下的散文件（理论上只有异常临时文件）。
			if strings.Contains(e.Name(), ".tmp-") {
				b := regularSize(p)
				_ = os.Remove(p)
				r.StagingBytesFreed += b
				r.addBytes(b)
				r.Actions = append(r.Actions, RecoveryAction{Kind: "clean-staging", Path: p, Bytes: b, Detail: "删除临时文件"})
			}
			continue
		}
		r.StagingScanned++
		marker, merr := ReadMarker(filepath.Join(p, MarkerFileName))
		switch {
		case merr == nil && marker.SchemaVersion == ManifestSchemaVersion && marker.AppID == u.appID():
			b := DirBytes(p)
			_ = os.RemoveAll(p)
			r.StagingRecognized++
			r.StagingRemoved++
			r.StagingBytesFreed += b
			r.addBytes(b)
			r.Actions = append(r.Actions, RecoveryAction{
				Kind: "clean-staging", Path: p, Bytes: b,
				Detail: fmt.Sprintf("识别到 %s 暂存标记（目标版本 %s，state=%s），已清理",
					u.appID(), marker.Version, marker.State),
			})
		case merr != nil:
			// 没有可用标记：看清单是否属于本应用（崩溃在标记写入前的极端情况）。
			if m, err := ReadManifest(p); err == nil && m.AppID == u.appID() {
				b := DirBytes(p)
				_ = os.RemoveAll(p)
				r.OrphanStagingRemoved++
				r.StagingRemoved++
				r.StagingBytesFreed += b
				r.addBytes(b)
				r.Actions = append(r.Actions, RecoveryAction{
					Kind: "clean-staging", Path: p, Bytes: b,
					Detail: fmt.Sprintf("无标记但清单属于 %s（版本 %s），按孤儿暂存清理", u.appID(), m.Version),
				})
			} else if isEmptyDir(p) {
				_ = os.Remove(p)
				r.StagingRemoved++
				r.Actions = append(r.Actions, RecoveryAction{Kind: "clean-staging", Path: p, Detail: "空暂存目录"})
			} else {
				r.Unknown = append(r.Unknown, p)
			}
		}
	}
}

// sweepBackupsAndReleases 清理 backup/ 下所有残留（日志调和已处理引用项），
// 并把 releases/ 裁剪到保留份数——不区分版本，旧版本副本同样被清。
func (u *Updater) sweepBackupsAndReleases(lay Layout, r *RecoveryReport) {
	if entries, err := os.ReadDir(lay.BackupRoot); err == nil {
		for _, e := range entries {
			p := filepath.Join(lay.BackupRoot, e.Name())
			if e.IsDir() {
				u.removeTreeCounted(p, "remove-backup", "backup 根下的残留备份", r)
				r.BackupsRemoved++
			} else if strings.Contains(e.Name(), ".tmp-") {
				_ = os.Remove(p)
			}
		}
	}
	u.pruneReleasesAndReport(r)
}

func (u *Updater) pruneReleasesAndReport(r *RecoveryReport) {
	root := u.LayoutFor("recover").ReleaseRoot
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
			return items[i].name > items[j].name // 同名时间戳时名字新的（版本高）在前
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
		p := filepath.Join(root, it.name)
		u.removeTreeCounted(p, "prune-release", fmt.Sprintf("超出保留窗口 %d 份", keep), r)
		r.ReleasesPruned++
	}
}

func (u *Updater) removeTreeCounted(p, kind, detail string, r *RecoveryReport) {
	b := DirBytes(p)
	if err := os.RemoveAll(p); err != nil {
		r.Actions = append(r.Actions, RecoveryAction{Kind: kind, Path: p, Detail: "删除失败: " + err.Error()})
		return
	}
	r.addBytes(b)
	r.Actions = append(r.Actions, RecoveryAction{Kind: kind, Path: p, Bytes: b, Detail: detail})
}

func (u *Updater) probeLive(r *RecoveryReport) {
	m, err := LaunchProbe(u.cfg.Root)
	if err == nil && m != nil {
		r.LiveVersion = m.Version
		r.LiveStartable = true
		return
	}
	// 没有清单时退化为“目录存在且含主程序”的弱判定。
	if info, err := os.Stat(u.cfg.Root); err == nil && info.IsDir() {
		r.LiveStartable = true
		if m != nil {
			r.LiveVersion = m.Version
		}
	}
}

func pathIsDir(p string) bool {
	info, err := os.Stat(p)
	return err == nil && info.IsDir()
}

func isEmptyDir(p string) bool {
	entries, err := os.ReadDir(p)
	return err == nil && len(entries) == 0
}

func regularSize(p string) int64 {
	info, err := os.Stat(p)
	if err != nil {
		return 0
	}
	return info.Size()
}
