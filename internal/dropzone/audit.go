package dropzone

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"math/rand"
	"os"
	"path/filepath"
	"time"
)

// AuditConfig 是“可撤销 vs 不可撤销”两版对照实验的参数。
type AuditConfig struct {
	Root           string        // 工作根目录（其下生成 legacy/ 与 rev/ 两棵真实文件树）
	Files          int           // 语料文件数（默认 1000）
	Seed           int64         // 场景随机种子，保证报告可复现
	OverwriteRatio float64       // 误覆盖占比（默认 0.43，对齐现场“四成三”统计）
	TTL            time.Duration // 撤销窗口（默认 DefaultTTL=24h）
	Start          time.Time     // 模拟起始时钟
}

// ArmMetrics 是一个版本在对照实验中的核算结果。
type ArmMetrics struct {
	Name                  string  `json:"name"`
	Incidents             int     `json:"incidents"`
	Overwrites            int     `json:"overwrites"`
	Restored              int     `json:"restored"`
	Failed                int     `json:"failed"`
	SuccessRate           float64 `json:"successRate"`
	FailRate              float64 `json:"failRate"`
	StoreBytesAfterDrop   int64   `json:"storeBytesAfterDrop"`
	StoreBytesAfterUndo   int64   `json:"storeBytesAfterUndo"`
	JournalBytes          int64   `json:"journalBytes"`
	StoreBytesAfterExpiry int64   `json:"storeBytesAfterExpiry"`
}

// Check 是一条可执行的正确性证明项。
type Check struct {
	Name   string `json:"name"`
	OK     bool   `json:"ok"`
	Detail string `json:"detail"`
}

// Comparison 是两版摊开后的完整核对结果。
type Comparison struct {
	GeneratedAt      time.Time  `json:"generatedAt"`
	Seed             int64      `json:"seed"`
	Files            int        `json:"files"`
	OverwriteCount   int        `json:"overwriteCount"`
	OverwriteRatio   float64    `json:"overwriteRatio"`
	TTL              string     `json:"ttl"`
	Legacy           ArmMetrics `json:"legacy"`
	Revocable        ArmMetrics `json:"revocable"`
	SuccessRateDelta float64    `json:"successRateDelta"` // 可撤销版 - 不可撤销版（百分点）
	DiskDeltaBytes   int64      `json:"diskDeltaBytes"`   // 撤销保留物相对零保留的额外磁盘占用
	ReclaimedBytes   int64      `json:"reclaimedBytes"`   // 超过 TTL 清除后回收的字节
	Checks           []Check    `json:"checks"`
}

// AllChecksOK 报告所有证明项是否通过。
func (c *Comparison) AllChecksOK() bool {
	if c == nil {
		return false
	}
	for _, ch := range c.Checks {
		if !ch.OK {
			return false
		}
	}
	return c.Revocable.Failed == 0 && c.Revocable.SuccessRate == 1
}

// mutableClock 是测试/审计用的可控时钟。
type mutableClock struct{ t time.Time }

func (c *mutableClock) Now() time.Time          { return c.t }
func (c *mutableClock) Advance(d time.Duration) { c.t = c.t.Add(d) }

type incident struct {
	ID        int
	Name      string
	Overwrite bool
	Move      bool
	Old       []byte
	New       []byte
}

func shaBytes(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

func hashFileOrEmpty(path string) string {
	sum, _, err := sha256File(path)
	if err != nil {
		return ""
	}
	return sum
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// fillPattern 生成确定性内容，避免依赖随机源。
func fillPattern(n int, seed byte, round int) []byte {
	b := make([]byte, n)
	for j := range b {
		b[j] = byte(seed + byte(j*7+round*13))
	}
	return b
}

// buildIncidents 生成确定性事故语料：恰好 round(n*ratio) 个同名覆盖，
// 其余为新增投放；copy/move 由种子决定。
func buildIncidents(n int, ratio float64, seed int64) []incident {
	r := rand.New(rand.NewSource(seed))
	ow := int(math.Round(float64(n) * ratio))
	flags := make([]bool, n)
	for i := 0; i < ow; i++ {
		flags[i] = true
	}
	r.Shuffle(n, func(i, j int) { flags[i], flags[j] = flags[j], flags[i] })

	out := make([]incident, n)
	for i := range out {
		oldSize := 64 + (i % 128)
		newSize := oldSize + (i%7)*16
		out[i] = incident{
			ID:        i,
			Name:      fmt.Sprintf("drop-%04d.dat", i),
			Overwrite: flags[i],
			Move:      r.Intn(2) == 0,
			Old:       fillPattern(oldSize, 'O'+byte(i%26), i),
			New:       fillPattern(newSize, 'N'+byte(i%26), i),
		}
	}
	return out
}

func mergedDigest(parts map[string]map[string]string) map[string]string {
	out := map[string]string{}
	for prefix, d := range parts {
		for k, v := range d {
			out[prefix+"/"+k] = v
		}
	}
	return out
}

// RunComparison 在 Root 下用真实文件系统跑两版对照，并执行级联/重投/TTL 证明。
func RunComparison(cfg AuditConfig) (*Comparison, error) {
	if cfg.Root == "" {
		return nil, fmt.Errorf("AuditConfig.Root 为空")
	}
	if cfg.Files <= 0 {
		cfg.Files = 1000
	}
	if cfg.OverwriteRatio <= 0 || cfg.OverwriteRatio > 1 {
		cfg.OverwriteRatio = 0.43
	}
	if cfg.TTL <= 0 {
		cfg.TTL = DefaultTTL
	}
	if cfg.Start.IsZero() {
		cfg.Start = time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	}
	if err := ensureDir(cfg.Root); err != nil {
		return nil, err
	}

	specs := buildIncidents(cfg.Files, cfg.OverwriteRatio, cfg.Seed)
	owCount := 0
	for _, s := range specs {
		if s.Overwrite {
			owCount++
		}
	}
	cmp := &Comparison{
		GeneratedAt:    time.Now(),
		Seed:           cfg.Seed,
		Files:          cfg.Files,
		OverwriteCount: owCount,
		OverwriteRatio: cfg.OverwriteRatio,
		TTL:            cfg.TTL.String(),
	}

	// ---------- A 版：不可撤销（现状：直接覆盖，无日志、无备份、无回收站） ----------
	legRoot := filepath.Join(cfg.Root, "legacy")
	lsrc := filepath.Join(legRoot, "src")
	ldst := filepath.Join(legRoot, "dst")
	if err := ensureDir(lsrc); err != nil {
		return nil, err
	}
	if err := ensureDir(ldst); err != nil {
		return nil, err
	}
	for _, s := range specs {
		sp := filepath.Join(lsrc, s.Name)
		dp := filepath.Join(ldst, s.Name)
		if err := writeFileAtomic(sp, s.New, 0o644); err != nil {
			return nil, err
		}
		if s.Overwrite {
			if err := writeFileAtomic(dp, s.Old, 0o644); err != nil {
				return nil, err
			}
		}
		// 现状投放：没有任何撤销设施，直接替换/移动。
		if s.Move {
			if err := os.Rename(sp, dp); err != nil { // rename 覆盖同名目标
				return nil, err
			}
		} else if _, _, err := copyFile(sp, dp, 0o644, 0); err != nil {
			return nil, err
		}
	}

	leg := ArmMetrics{Name: "legacy-no-undo", Incidents: cfg.Files, Overwrites: owCount}
	for _, s := range specs {
		sp := filepath.Join(lsrc, s.Name)
		dp := filepath.Join(ldst, s.Name)
		switch {
		case s.Overwrite:
			// 无日志/备份/回收站：旧目标字节已不可重建。
			if hashFileOrEmpty(dp) == shaBytes(s.Old) {
				leg.Restored++ // 理论上不会发生
			} else {
				leg.Failed++
			}
		case s.Move:
			// 新增类移动：用户可凭可见文件手工移回源位（无数据丢失）。
			if err := os.Rename(dp, sp); err != nil {
				leg.Failed++
				continue
			}
			if !exists(dp) && hashFileOrEmpty(sp) == shaBytes(s.New) {
				leg.Restored++
			} else {
				leg.Failed++
			}
		default:
			// 新增类复制：删除误入文件即恢复目标树。
			if err := os.Remove(dp); err != nil && !os.IsNotExist(err) {
				leg.Failed++
				continue
			}
			if !exists(dp) && hashFileOrEmpty(sp) == shaBytes(s.New) {
				leg.Restored++
			} else {
				leg.Failed++
			}
		}
	}
	leg.SuccessRate = float64(leg.Restored) / float64(cfg.Files)
	leg.FailRate = float64(leg.Failed) / float64(cfg.Files)
	cmp.Legacy = leg

	// ---------- B 版：可撤销（日志 + 暂存 + 前态备份 + 批次级联 + TTL） ----------
	revRoot := filepath.Join(cfg.Root, "rev")
	rsrc := filepath.Join(revRoot, "src")
	rdst := filepath.Join(revRoot, "dst")
	store := filepath.Join(revRoot, "store")
	if err := ensureDir(rsrc); err != nil {
		return nil, err
	}
	if err := ensureDir(rdst); err != nil {
		return nil, err
	}
	clock := &mutableClock{t: cfg.Start}
	mgr, err := New(Config{StoreDir: store, TTL: cfg.TTL, Now: clock.Now})
	if err != nil {
		return nil, err
	}

	batchIDs := make([]string, len(specs))
	for i, s := range specs {
		sp := filepath.Join(rsrc, s.Name)
		dp := filepath.Join(rdst, s.Name)
		if err := writeFileAtomic(sp, s.New, 0o644); err != nil {
			return nil, err
		}
		if s.Overwrite {
			if err := writeFileAtomic(dp, s.Old, 0o644); err != nil {
				return nil, err
			}
		}
		mode := ModeCopy
		if s.Move {
			mode = ModeMove
		}
		res, derr := mgr.Drop(DropRequest{DestDir: rdst, Sources: []string{sp}, Mode: mode})
		if derr != nil {
			return nil, fmt.Errorf("rev drop #%d %s: %w", i, s.Name, derr)
		}
		batchIDs[i] = res.Batch.ID
	}
	_, batchBytesAfterDrop, err := mgr.DiskUsage()
	if err != nil {
		return nil, err
	}
	jb, err := mgr.JournalBytes()
	if err != nil {
		return nil, err
	}

	rev := ArmMetrics{
		Name:                "revocable-batch-undo",
		Incidents:           cfg.Files,
		Overwrites:          owCount,
		StoreBytesAfterDrop: batchBytesAfterDrop,
		JournalBytes:        jb,
	}
	for i, s := range specs {
		dp := filepath.Join(rdst, s.Name)
		sp := filepath.Join(rsrc, s.Name)
		rep, uerr := mgr.Undo(batchIDs[i])
		if uerr != nil || rep == nil || !rep.AllOK() {
			rev.Failed++
			continue
		}
		ok := true
		if s.Overwrite {
			ok = hashFileOrEmpty(dp) == shaBytes(s.Old)
		} else if exists(dp) {
			ok = false
		}
		if s.Move && hashFileOrEmpty(sp) != shaBytes(s.New) {
			ok = false
		}
		if ok {
			rev.Restored++
		} else {
			rev.Failed++
		}
	}
	rev.SuccessRate = float64(rev.Restored) / float64(cfg.Files)
	rev.FailRate = float64(rev.Failed) / float64(cfg.Files)
	_, rev.StoreBytesAfterUndo, err = mgr.DiskUsage()
	if err != nil {
		return nil, err
	}
	cmp.Revocable = rev
	cmp.SuccessRateDelta = rev.SuccessRate - leg.SuccessRate
	cmp.DiskDeltaBytes = rev.StoreBytesAfterDrop

	// ---------- 证明 1：43% 与语料设定一致，且正是不可撤销版的失败面 ----------
	cmp.Checks = append(cmp.Checks, Check{
		Name: "legacy-failure-rate-matches-field-43pct",
		OK:   leg.Failed == owCount && math.Abs(leg.FailRate-cfg.OverwriteRatio) < 1e-12,
		Detail: fmt.Sprintf("语料 %d 起事故中同名覆盖 %d 起（%.1f%%）；不可撤销版恢复失败 %d 起、失败率 %.1f%%，与现场统计四成三一致",
			cfg.Files, owCount, cfg.OverwriteRatio*100, leg.Failed, leg.FailRate*100),
	})
	cmp.Checks = append(cmp.Checks, Check{
		Name: "revocable-undo-success-100pct",
		OK:   rev.Failed == 0 && rev.Restored == cfg.Files && rev.SuccessRate == 1,
		Detail: fmt.Sprintf("可撤销版 %d/%d 起事故经哈希校验回到操作前状态，成功率 %.1f%%",
			rev.Restored, cfg.Files, rev.SuccessRate*100),
	})
	cmp.Checks = append(cmp.Checks, Check{
		Name: "success-rate-vs-disk-tradeoff",
		OK:   cmp.SuccessRateDelta > 0 && cmp.DiskDeltaBytes > 0,
		Detail: fmt.Sprintf("成功率差值 +%.1f 个百分点（%.1f%% → %.1f%%）；撤销仓库磁盘差值 %s（平均每事故 %.1f 字节），批次目录内含元数据、投放载荷暂存与覆盖前备份（不含独立审计日志）",
			cmp.SuccessRateDelta*100, leg.SuccessRate*100, rev.SuccessRate*100,
			humanBytes(cmp.DiskDeltaBytes), float64(cmp.DiskDeltaBytes)/float64(cfg.Files)),
	})

	// ---------- 证明 2：同一批 6 个混合条目一次级联撤销，整树回到前态 ----------
	cascadeRoot := filepath.Join(cfg.Root, "cascade")
	csrc := filepath.Join(cascadeRoot, "src")
	cdst := filepath.Join(cascadeRoot, "dst")
	if err := ensureDir(csrc); err != nil {
		return nil, err
	}
	if err := ensureDir(cdst); err != nil {
		return nil, err
	}
	type cf struct {
		name string
		mode Mode
		newB []byte
		oldB []byte // 非空表示目标已存在同名文件（覆盖类）
	}
	cfiles := []cf{
		{"alpha.txt", ModeCopy, fillPattern(32, 'A', 1), nil},
		{"beta.txt", ModeCopy, fillPattern(40, 'B', 2), fillPattern(24, 'b', 9)},
		{"gamma.txt", ModeMove, fillPattern(36, 'G', 3), nil},
		{"delta.txt", ModeMove, fillPattern(44, 'D', 4), fillPattern(28, 'd', 8)},
		{"epsilon.log", ModeCopy, fillPattern(48, 'E', 5), nil},
		{"zeta.txt", ModeCopy, fillPattern(52, 'Z', 6), fillPattern(32, 'z', 7)},
	}
	var csources []string
	var cmodes []Mode
	for _, f := range cfiles {
		sp := filepath.Join(csrc, f.name)
		if err := writeFileAtomic(sp, f.newB, 0o644); err != nil {
			return nil, err
		}
		csources = append(csources, sp)
		cmodes = append(cmodes, f.mode)
		if f.oldB != nil {
			if err := writeFileAtomic(filepath.Join(cdst, f.name), f.oldB, 0o644); err != nil {
				return nil, err
			}
		}
	}
	preDst, err := TreeDigest(cdst)
	if err != nil {
		return nil, err
	}
	preSrc, err := TreeDigest(csrc)
	if err != nil {
		return nil, err
	}
	preMerged := mergedDigest(map[string]map[string]string{"dst": preDst, "src": preSrc})

	cres, err := mgr.Drop(DropRequest{DestDir: cdst, Sources: csources, EntryModes: cmodes, Collision: CollisionOverwrite})
	if err != nil {
		return nil, fmt.Errorf("cascade drop: %w", err)
	}
	cb := cres.Batch
	if len(cb.Entries) != 6 {
		return nil, fmt.Errorf("级联批次应有 6 条目，实为 %d", len(cb.Entries))
	}
	crep, err := mgr.Undo(cb.ID)
	if err != nil || crep == nil || !crep.AllOK() || crep.Total != 6 {
		cmp.Checks = append(cmp.Checks, Check{Name: "cascade-batch-rollback", OK: false, Detail: fmt.Sprintf("级联撤销失败: %v report=%+v", err, crep)})
	} else {
		postDst, _ := TreeDigest(cdst)
		postSrc, _ := TreeDigest(csrc)
		postMerged := mergedDigest(map[string]map[string]string{"dst": postDst, "src": postSrc})
		evs, _ := mgr.Journal().Read()
		hasDrop, hasUndo := false, false
		for _, ev := range evs {
			if ev.Batch == cb.ID && ev.Type == EventDrop {
				hasDrop = true
			}
			if ev.Batch == cb.ID && ev.Type == EventUndo {
				hasUndo = true
			}
		}
		ok := DigestEqual(preMerged, postMerged) && hasDrop && hasUndo
		cmp.Checks = append(cmp.Checks, Check{
			Name: "cascade-batch-rollback",
			OK:   ok,
			Detail: fmt.Sprintf("一个 BatchID 含 %d 个混合 copy/move 条目，一次 Undo 全部退回（%d/%d 成功），撤销前后双目录树摘要一致；日志含 drop+undo 留痕",
				crep.Total, crep.Succeeded, crep.Total),
		})
		if !ok {
			cmp.Checks[len(cmp.Checks)-1].Detail += fmt.Sprintf("；摘要一致=%v 日志drop=%v undo=%v", DigestEqual(preMerged, postMerged), hasDrop, hasUndo)
		}
	}

	// ---------- 证明 3：撤回后删掉原始源，仍可凭暂存副本重新投一次 ----------
	redropOK := false
	redropDetail := ""
	if cb != nil {
		for _, f := range cfiles {
			_ = os.Remove(filepath.Join(csrc, f.name)) // 模拟用户找不到原文件
		}
		nb, rerr := mgr.Redrop(cb.ID)
		if rerr != nil {
			redropDetail = "Redrop 失败: " + rerr.Error()
		} else {
			allHash := true
			for _, e := range nb.Entries {
				if hashFileOrEmpty(e.Target) != e.SHA256 {
					allHash = false
					break
				}
			}
			// 重投批次本身再撤销，目标树应回到“撤回后”的前态（preDst）。
			nrep, uerr := mgr.Undo(nb.ID)
			postRedropUndo, _ := TreeDigest(cdst)
			redropOK = allHash && uerr == nil && nrep.AllOK() && DigestEqual(preDst, postRedropUndo) &&
				nb.ParentID == cb.ID
			redropDetail = fmt.Sprintf("删除全部原始源后 Redrop 成功（新批次 %s 关联父批次 %s），%d 个目标哈希与投放载荷一致；重投批次再撤销后目标树回到撤回后状态",
				nb.ID, nb.ParentID, len(nb.Entries))
			if !redropOK {
				redropDetail += fmt.Sprintf("；allHash=%v undoErr=%v digestEqual=%v", allHash, uerr, DigestEqual(preDst, postRedropUndo))
			}
		}
	}
	cmp.Checks = append(cmp.Checks, Check{Name: "redrop-from-staging-without-original", OK: redropOK, Detail: redropDetail})

	// ---------- 证明 4：超过一天 TTL，保留物清除且撤销被拒绝 ----------
	_, batchBeforePurge, _ := mgr.DiskUsage()
	clock.Advance(25 * time.Hour)
	purged, perr := mgr.PurgeExpired()
	if perr != nil {
		return nil, fmt.Errorf("purge: %w", perr)
	}
	_, batchAfterPurge, _ := mgr.DiskUsage()
	jbAfter, _ := mgr.JournalBytes()
	_, undoExpiredErr := mgr.Undo(batchIDs[0])
	ttlOK := purged == cfg.Files+2 && batchAfterPurge == 0 && jbAfter > 0 &&
		undoExpiredErr != nil && IsErr(undoExpiredErr, ErrExpired)
	cmp.ReclaimedBytes = batchBeforePurge
	cmp.Revocable.StoreBytesAfterExpiry = batchAfterPurge
	cmp.Checks = append(cmp.Checks, Check{
		Name: "ttl-24h-purge-and-refuse-undo",
		OK:   ttlOK,
		Detail: fmt.Sprintf("时钟前进 25h 后清除 %d 个过期批次目录，批次工件字节 %d → %d（回收 %d 字节）；journal 审计日志保留 %d 字节；对过期批次 Undo 返回 ErrExpired",
			purged, batchBeforePurge, batchAfterPurge, batchBeforePurge-batchAfterPurge, jbAfter),
	})

	return cmp, nil
}

// IsErr 是 errors.Is 的薄封装，供审计/调用方判定哨兵。
func IsErr(err, target error) bool {
	return errors.Is(err, target)
}
