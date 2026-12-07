package dropzone

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"godesktop/internal/model"
)

// DefaultTTL 是撤销窗口的默认长度：恰好一天。超过一天的批次保留物不再保留。
const DefaultTTL = 24 * time.Hour

// 撤销相关哨兵错误。
var (
	// ErrBatchNotFound 表示批次元数据不存在（可能从未投放或已被过期清除）。
	ErrBatchNotFound = errors.New("投放批次不存在")
	// ErrExpired 表示批次已超过撤销窗口，备份与暂存已按 TTL 清除。
	ErrExpired = errors.New("撤销窗口已超过一天，保留记录已清除")
	// ErrNotUndone 表示批次还没撤回，不能走“撤回后重新投放”流程。
	ErrNotUndone = errors.New("批次尚未撤回，不能重新投放")
	// ErrArtifactMissing 表示撤销/重投所需的备份或暂存字节缺失。
	ErrArtifactMissing = errors.New("撤销所需的备份或暂存文件缺失")
	// ErrNotFile 表示投放源不是普通文件（目录等暂不支持执行层投放）。
	ErrNotFile = errors.New("投放源不是普通文件")
)

// Mode 是单文件的投放方式。
type Mode string

const (
	ModeCopy Mode = "copy" // 复制投放：源文件保留在原位置
	ModeMove Mode = "move" // 移动投放：源文件被移到目标目录
)

// CollisionPolicy 决定目标目录已存在同名文件时的行为。
type CollisionPolicy string

const (
	CollisionOverwrite CollisionPolicy = "overwrite" // 覆盖：先备份操作前目标，再落盘（默认）
	CollisionRename    CollisionPolicy = "rename"    // 自动改用 “name (1).ext” 避开冲突
	CollisionSkip      CollisionPolicy = "skip"      // 跳过同名条目，不产生投放
)

// Status 是批次的生命周期状态。
type Status string

const (
	StatusActive    Status = "active"    // 已投放，窗口内可撤销
	StatusUndone    Status = "undone"    // 已级联撤回，载荷仍在，可重新投放
	StatusRedropped Status = "redropped" // 父批次已用于重新投放，进入终态
	StatusExpired   Status = "expired"   // 超过 TTL，保留物已清除
)

// OpKind 是“必须支持撤销的投放操作集合”中的叶子操作类别。
type OpKind string

const (
	// KindPlaceCopyNew 复制投放且目标无同名文件（纯新增）。
	KindPlaceCopyNew OpKind = "place-copy-new"
	// KindPlaceCopyOverwrite 复制投放覆盖同名目标（误覆盖事故的核心类别）。
	KindPlaceCopyOverwrite OpKind = "place-copy-overwrite"
	// KindPlaceMoveNew 移动投放且目标无同名文件（源被带走）。
	KindPlaceMoveNew OpKind = "place-move-new"
	// KindPlaceMoveOverwrite 移动投放叠加同名覆盖（源被带走且旧目标被替换，风险最高）。
	KindPlaceMoveOverwrite OpKind = "place-move-overwrite"
)

// UndoableOp 描述一条必须支持撤销的投放操作规则。
type UndoableOp struct {
	Kind    OpKind `json:"kind"`
	Label   string `json:"label"`
	Need    string `json:"need"` // 撤销时必须还原的前态
	Cascade bool   `json:"cascade"`
}

// mandatoryUndoSet 圈定必须支持撤销的投放操作集合。
// 判定原则：凡是对目标目录（或移动场景下的源位置）产生了字节级状态变更的
// 投放，都必须能在 TTL 内整批撤销回操作前状态；仅判定被拒绝、未落盘的
// 条目不属于投放操作，无需撤销。
var mandatoryUndoSet = []UndoableOp{
	{
		Kind: KindPlaceCopyNew, Label: "复制投放·目标新增",
		Need: "删除本次落入目标的文件；源文件本就未动。", Cascade: true,
	},
	{
		Kind: KindPlaceCopyOverwrite, Label: "复制投放·同名覆盖",
		Need: "用覆盖前备份逐字节还原同名目标（哈希校验），再保留投放暂存供重投。", Cascade: true,
	},
	{
		Kind: KindPlaceMoveNew, Label: "移动投放·目标新增",
		Need: "删除目标处文件，并把源文件按原权限/时间还原回原路径。", Cascade: true,
	},
	{
		Kind: KindPlaceMoveOverwrite, Label: "移动投放·同名覆盖",
		Need: "还原被覆盖的旧目标备份，并把被移走的源文件从暂存副本还原回原路径。", Cascade: true,
	},
}

// MandatoryUndoSet 返回必须支持撤销的投放操作集合（含批级联规则）。
func MandatoryUndoSet() []UndoableOp {
	out := make([]UndoableOp, len(mandatoryUndoSet))
	copy(out, mandatoryUndoSet)
	return out
}

// Classify 按投放方式与是否发生同名覆盖，把单条目归入必须撤销集合。
func Classify(mode Mode, overwrite bool) OpKind {
	switch {
	case mode == ModeMove && overwrite:
		return KindPlaceMoveOverwrite
	case mode == ModeMove:
		return KindPlaceMoveNew
	case overwrite:
		return KindPlaceCopyOverwrite
	default:
		return KindPlaceCopyNew
	}
}

// MustUndo 报告某个操作类别是否属于必须可撤销集合。
func MustUndo(k OpKind) bool {
	for _, op := range mandatoryUndoSet {
		if op.Kind == k {
			return true
		}
	}
	return false
}

// Entry 是一个批次中的单文件投放记录，同时是撤销的最小执行单元。
type Entry struct {
	Seq        int    `json:"seq"`
	Kind       string `json:"kind"`
	Mode       string `json:"mode"`
	Source     string `json:"source"` // 原始源路径（仅作记录；重投不依赖它仍存在）
	Target     string `json:"target"` // 目标绝对路径
	Name       string `json:"name"`
	Size       int64  `json:"size"`       // 投放字节数
	SHA256     string `json:"sha256"`     // 投放载荷摘要（= 源文件摘要）
	SourceMode uint32 `json:"sourceMode"` // 源权限位，移动撤销时还原
	SourceMod  int64  `json:"sourceModUnixNano"`

	Overwrite  bool   `json:"overwrite"`
	PayloadRel string `json:"payloadRel"` // 批次内暂存副本相对路径
	PrevRel    string `json:"prevRel,omitempty"`
	PrevSHA256 string `json:"prevSha256,omitempty"` // 被覆盖前目标摘要
	PrevSize   int64  `json:"prevSize,omitempty"`
	PrevMode   uint32 `json:"prevMode,omitempty"`
	PrevMod    int64  `json:"prevModUnixNano,omitempty"`
	Restored   bool   `json:"restored,omitempty"`
	UndoError  string `json:"undoError,omitempty"`
}

// Batch 是一次投放手势（同一批拖入的多个文件）的事务记录。
// 撤销以批次为单位级联执行：一个 BatchID 的全部 Entry 一起退回。
type Batch struct {
	ID          string     `json:"id"`
	ParentID    string     `json:"parentId,omitempty"` // 重新投放产生的新批次指向父批次
	Status      Status     `json:"status"`
	Mode        string     `json:"mode"`
	DestDir     string     `json:"destDir"`
	Note        string     `json:"note,omitempty"`
	CreatedAt   time.Time  `json:"createdAt"`
	ExpiresAt   time.Time  `json:"expiresAt"`
	UndoneAt    *time.Time `json:"undoneAt,omitempty"`
	RedroppedAt *time.Time `json:"redroppedAt,omitempty"`
	Bytes       int64      `json:"bytes"` // 本批次保留工件字节数（payload+prev）
	Entries     []*Entry   `json:"entries"`
}

// Summary 是批次列表/撤销入口所需的摘要信息。
type Summary struct {
	ID           string        `json:"id"`
	ParentID     string        `json:"parentId,omitempty"`
	Status       Status        `json:"status"`
	DestDir      string        `json:"destDir"`
	CreatedAt    time.Time     `json:"createdAt"`
	ExpiresAt    time.Time     `json:"expiresAt"`
	TTLRemaining time.Duration `json:"ttlRemaining"`
	Files        int           `json:"files"`
	Bytes        int64         `json:"bytes"`
	Kinds        []string      `json:"kinds"`
	Undoable     bool          `json:"undoable"` // 状态 active 且仍在窗口内
}

// EntryResult 是单条目撤销结果。
type EntryResult struct {
	Seq    int    `json:"seq"`
	Name   string `json:"name"`
	Target string `json:"target"`
	OK     bool   `json:"ok"`
	Action string `json:"action"`
	Detail string `json:"detail,omitempty"`
}

// UndoReport 是一个批次级联撤销的完整报告。
type UndoReport struct {
	BatchID   string        `json:"batchId"`
	Total     int           `json:"total"`
	Succeeded int           `json:"succeeded"`
	Failed    int           `json:"failed"`
	Reapplied bool          `json:"reapplied,omitempty"`
	Results   []EntryResult `json:"results"`
}

// AllOK 报告批次内每个条目都已校验还原。
func (r *UndoReport) AllOK() bool { return r != nil && r.Failed == 0 && r.Total > 0 }

// DropRequest 描述一次投放。Sources 即同一批拖入的全部文件。
type DropRequest struct {
	DestDir    string
	Sources    []string
	Mode       Mode            // 默认 ModeCopy；EntryModes 非空时以逐文件为准
	EntryModes []Mode          // 可选：与 Sources 等长，允许同一批内 copy/move 混合
	Collision  CollisionPolicy // 默认 CollisionOverwrite（覆盖前自动备份）
	AllowExt   []string        // 可选：扩展名白名单，复用 Parse 判定；被拒条目不落盘
}

// DropResult 是投放结果；Batch 为事务记录，Rejected/Skipped 不产生可撤销状态。
type DropResult struct {
	Batch    *Batch
	Accepted []string
	Rejected []string
	Reasons  map[string]string
	Skipped  []string
}

// Config 是撤销管理器的唯一参数入口。
type Config struct {
	StoreDir string        // 撤销仓库根目录（日志 + 批次工件）
	TTL      time.Duration // 撤销窗口；<=0 时取 DefaultTTL（24h）
	Now      func() time.Time
}

// Manager 把投放执行、审计日志、前态备份、级联撤销、重投与 TTL 清理装在一起。
type Manager struct {
	cfg     Config
	journal *Journal
	idSeq   atomic.Uint64
	mu      sync.Mutex
}

// New 创建撤销管理器并打开/初始化仓库与日志。
func New(cfg Config) (*Manager, error) {
	if cfg.StoreDir == "" {
		return nil, fmt.Errorf("%w: StoreDir 为空", model.ErrBadOption)
	}
	if cfg.TTL <= 0 {
		cfg.TTL = DefaultTTL
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if err := ensureDir(filepath.Join(cfg.StoreDir, "batches")); err != nil {
		return nil, err
	}
	j, err := openJournal(filepath.Join(cfg.StoreDir, "journal.jsonl"))
	if err != nil {
		return nil, err
	}
	return &Manager{cfg: cfg, journal: j}, nil
}

func (m *Manager) now() time.Time { return m.cfg.Now() }

// TTL 返回当前撤销窗口长度。
func (m *Manager) TTL() time.Duration { return m.cfg.TTL }

// Journal 返回审计日志句柄（主要用于 Read 校验留痕）。
func (m *Manager) Journal() *Journal { return m.journal }

func (m *Manager) newID(prefix string) string {
	n := m.idSeq.Add(1)
	return fmt.Sprintf("%s-%d-%d", prefix, m.now().UnixNano(), n)
}

// saveBatch 原子写入批次元数据。
func saveBatch(storeRoot string, b *Batch) error {
	data, err := json.MarshalIndent(b, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(metaPath(storeRoot, b.ID), append(data, '\n'), 0o644)
}

// loadBatch 读取批次元数据；不存在返回 ErrBatchNotFound 包装。
func (m *Manager) loadBatch(id string) (*Batch, error) {
	data, err := os.ReadFile(metaPath(m.cfg.StoreDir, id))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("%w: %s", ErrBatchNotFound, id)
		}
		return nil, err
	}
	var b Batch
	if err := json.Unmarshal(data, &b); err != nil {
		return nil, fmt.Errorf("批次元数据损坏 %s: %w", id, err)
	}
	return &b, nil
}

// loadBatchForAction 读取批次供撤销/重投使用；若元数据已被 TTL 清除，
// 则回查审计日志中的诞生时间，超过窗口一律按 ErrExpired 拒绝。
func (m *Manager) loadBatchForAction(id string) (*Batch, error) {
	b, err := m.loadBatch(id)
	if err == nil {
		return b, nil
	}
	if !errors.Is(err, ErrBatchNotFound) {
		return nil, err
	}
	if born, ok := m.journal.BatchBirthTime(id); ok && !m.now().Before(born.Add(m.cfg.TTL)) {
		return nil, fmt.Errorf("%w: %s", ErrExpired, id)
	}
	return nil, err
}

// isExpired 报告批次在 now 时刻是否已超出撤销窗口（到达 ExpiresAt 即过期）。
func (m *Manager) isExpired(b *Batch, now time.Time) bool {
	return !now.Before(b.ExpiresAt)
}

// Drop 执行一批投放：先暂存载荷、备份被覆盖前态，再落盘，并写审计日志。
// 整批共享一个 BatchID；任一硬失败会补偿回滚已落盘条目并返回错误。
func (m *Manager) Drop(req DropRequest) (*DropResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if req.DestDir == "" {
		return nil, fmt.Errorf("%w: 目标目录为空", model.ErrBadOption)
	}
	if len(req.Sources) == 0 {
		return nil, fmt.Errorf("%w: 投放源为空", model.ErrBadOption)
	}
	mode := req.Mode
	if mode == "" {
		mode = ModeCopy
	}
	if mode != ModeCopy && mode != ModeMove {
		return nil, fmt.Errorf("%w: 未知投放方式 %q", model.ErrBadOption, mode)
	}
	collision := req.Collision
	if collision == "" {
		collision = CollisionOverwrite
	}
	if collision != CollisionOverwrite && collision != CollisionRename && collision != CollisionSkip {
		return nil, fmt.Errorf("%w: 未知冲突策略 %q", model.ErrBadOption, collision)
	}
	if len(req.EntryModes) > 0 && len(req.EntryModes) != len(req.Sources) {
		return nil, fmt.Errorf("%w: EntryModes 与 Sources 长度不一致", model.ErrBadOption)
	}
	if len(req.EntryModes) > 0 && len(req.AllowExt) > 0 {
		// 扩展名过滤会收缩 Sources 顺序，逐文件模式无法与过滤后列表对齐。
		return nil, fmt.Errorf("%w: EntryModes 不能与 AllowExt 同时使用", model.ErrBadOption)
	}

	res := &DropResult{Reasons: map[string]string{}}
	sources := req.Sources
	if len(req.AllowExt) > 0 {
		v := Parse(req.Sources, req.AllowExt)
		sources = v.Accepted
		res.Accepted = append(res.Accepted, v.Accepted...)
		res.Rejected = append(res.Rejected, v.Rejected...)
		for k, reason := range v.Reason {
			res.Reasons[k] = reason
		}
	} else {
		res.Accepted = append(res.Accepted, req.Sources...)
	}
	if len(sources) == 0 {
		return res, nil // 全部被判定拒绝：没有状态变更，也就没有可撤销批次
	}

	now := m.now()
	absDest, err := filepath.Abs(req.DestDir)
	if err != nil {
		return nil, err
	}
	if err := ensureDir(absDest); err != nil {
		return nil, err
	}

	b := &Batch{
		ID:        m.newID("b"),
		Status:    StatusActive,
		Mode:      string(mode),
		DestDir:   absDest,
		CreatedAt: now,
		ExpiresAt: now.Add(m.cfg.TTL),
	}
	bdir := batchDir(m.cfg.StoreDir, b.ID)
	if err := ensureDir(filepath.Join(bdir, "payload")); err != nil {
		return nil, err
	}
	if err := ensureDir(filepath.Join(bdir, "prev")); err != nil {
		return nil, err
	}

	failed := func(cause error) (*DropResult, error) {
		// 补偿回滚已成功的条目，保证失败不留半成品。
		for _, e := range b.Entries {
			m.compensate(b, e)
		}
		_ = os.RemoveAll(bdir)
		_, _ = m.journal.append(m.now(), EventDropFailed, b.ID, map[string]any{"error": cause.Error()})
		return nil, cause
	}

	for i, src := range sources {
		entryMode := mode
		if len(req.EntryModes) > 0 {
			entryMode = req.EntryModes[i]
			if entryMode != ModeCopy && entryMode != ModeMove {
				return failed(fmt.Errorf("%w: 第 %d 个条目的投放方式非法", model.ErrBadOption, i))
			}
		}
		absSrc, err := filepath.Abs(src)
		if err != nil {
			return failed(err)
		}
		st, err := os.Stat(absSrc)
		if err != nil {
			return failed(fmt.Errorf("读取投放源失败 %s: %w", absSrc, err))
		}
		if st.IsDir() {
			return failed(fmt.Errorf("%w: %s", ErrNotFile, absSrc))
		}

		name := filepath.Base(absSrc)
		target := filepath.Join(absDest, name)
		overwrite := false

		switch collision {
		case CollisionRename:
			if _, err := os.Stat(target); err == nil {
				name = uniqueName(absDest, name)
				target = filepath.Join(absDest, name)
			}
		case CollisionSkip:
			if _, err := os.Stat(target); err == nil {
				res.Skipped = append(res.Skipped, target)
				continue
			}
		case CollisionOverwrite:
			if tst, err := os.Stat(target); err == nil {
				if tst.IsDir() {
					return failed(fmt.Errorf("目标同名路径是目录: %s", target))
				}
				overwrite = true
			}
		}

		e := &Entry{
			Seq:        len(b.Entries),
			Mode:       string(entryMode),
			Source:     absSrc,
			Target:     target,
			Name:       name,
			Size:       st.Size(),
			SHA256:     "",
			SourceMode: uint32(st.Mode().Perm()),
			SourceMod:  st.ModTime().UnixNano(),
		}

		// 1) 可信暂存：先把投放字节复制进仓库。后续落盘与重投都以它为准，
		//    即使源文件在投放后被移动/删除，撤销与重投仍有字节可用。
		payloadRel := fmt.Sprintf("payload/%03d.bin", e.Seq)
		payloadAbs := artifactPath(m.cfg.StoreDir, b.ID, payloadRel)
		n, sum, err := copyFile(absSrc, payloadAbs, st.Mode().Perm(), st.ModTime().UnixNano())
		if err != nil {
			return failed(fmt.Errorf("暂存投放载荷失败 %s: %w", name, err))
		}
		e.PayloadRel = payloadRel
		e.Size = n
		e.SHA256 = sum

		// 2) 覆盖前态备份：被替换的同名目标逐字节复制，记录权限与时间。
		if overwrite {
			tst, err := os.Stat(target)
			if err != nil {
				return failed(err)
			}
			prevRel := fmt.Sprintf("prev/%03d.bin", e.Seq)
			prevAbs := artifactPath(m.cfg.StoreDir, b.ID, prevRel)
			pn, psum, err := copyFile(target, prevAbs, tst.Mode().Perm(), tst.ModTime().UnixNano())
			if err != nil {
				return failed(fmt.Errorf("备份覆盖前文件失败 %s: %w", name, err))
			}
			e.Overwrite = true
			e.PrevRel = prevRel
			e.PrevSHA256 = psum
			e.PrevSize = pn
			e.PrevMode = uint32(tst.Mode().Perm())
			e.PrevMod = tst.ModTime().UnixNano()
		}

		// 3) 落盘。移动优先 rename（同文件系统原子替换），跨设备回退复制并删除源。
		if entryMode == ModeMove {
			if err := os.Rename(absSrc, target); err != nil {
				if _, _, cerr := copyFile(payloadAbs, target, os.FileMode(e.SourceMode), e.SourceMod); cerr != nil {
					return failed(fmt.Errorf("移动投放失败 %s: %w", name, cerr))
				}
				if rerr := os.Remove(absSrc); rerr != nil {
					return failed(fmt.Errorf("移动后删除源文件失败 %s: %w", name, rerr))
				}
			}
		} else {
			if _, _, err := copyFile(payloadAbs, target, os.FileMode(e.SourceMode), e.SourceMod); err != nil {
				return failed(fmt.Errorf("复制投放失败 %s: %w", name, err))
			}
		}

		// 4) 落盘后回读校验，证明目标字节与投放载荷一致。
		gotSum, _, err := sha256File(target)
		if err != nil {
			return failed(fmt.Errorf("校验投放结果失败 %s: %w", name, err))
		}
		if gotSum != e.SHA256 {
			return failed(fmt.Errorf("投放后哈希不一致 %s", name))
		}

		e.Kind = string(Classify(entryMode, overwrite))
		b.Entries = append(b.Entries, e)
		b.Bytes += e.Size + e.PrevSize
	}

	if len(b.Entries) == 0 {
		_ = os.RemoveAll(bdir)
		return res, nil
	}
	if err := saveBatch(m.cfg.StoreDir, b); err != nil {
		_ = os.RemoveAll(bdir)
		return nil, err
	}
	if _, err := m.journal.append(now, EventDrop, b.ID, map[string]any{
		"mode":      b.Mode,
		"destDir":   b.DestDir,
		"files":     len(b.Entries),
		"bytes":     b.Bytes,
		"overwrite": countOverwrite(b.Entries),
	}); err != nil {
		return nil, err
	}
	res.Batch = b
	return res, nil
}

// compensate 在投放硬失败时尽力把单个已完成条目退回操作前状态。
func (m *Manager) compensate(b *Batch, e *Entry) {
	root := m.cfg.StoreDir
	if e.Overwrite && e.PrevRel != "" {
		prevAbs := artifactPath(root, b.ID, e.PrevRel)
		_, _, _ = copyFile(prevAbs, e.Target, os.FileMode(e.PrevMode), e.PrevMod)
	} else {
		_ = os.Remove(e.Target)
	}
	if e.Mode == string(ModeMove) {
		payloadAbs := artifactPath(root, b.ID, e.PayloadRel)
		_, _, _ = copyFile(payloadAbs, e.Source, os.FileMode(e.SourceMode), e.SourceMod)
	}
}

func countOverwrite(es []*Entry) int {
	n := 0
	for _, e := range es {
		if e.Overwrite {
			n++
		}
	}
	return n
}

// Undo 级联撤销整个批次：所有条目一起退回操作前状态，逐条哈希校验，
// 并返回每一条的结果。全部成功才把批次置为 undone；任一失败则保持 active
// 以便重试，报告中明确失败条目，绝不谎报成功。
func (m *Manager) Undo(batchID string) (*UndoReport, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	now := m.now()
	b, err := m.loadBatchForAction(batchID)
	if err != nil {
		return nil, err
	}
	if m.isExpired(b, now) {
		_ = os.RemoveAll(batchDir(m.cfg.StoreDir, b.ID))
		_, _ = m.journal.append(now, EventExpire, b.ID, map[string]any{"reason": "undo-after-ttl"})
		return nil, fmt.Errorf("%w: %s", ErrExpired, b.ID)
	}

	report := &UndoReport{BatchID: b.ID, Total: len(b.Entries), Reapplied: b.Status == StatusUndone}
	for _, e := range b.Entries {
		r := m.restoreEntry(b, e)
		report.Results = append(report.Results, r)
		if r.OK {
			report.Succeeded++
			e.Restored = true
			e.UndoError = ""
		} else {
			report.Failed++
			e.Restored = false
			e.UndoError = r.Detail
		}
	}

	if report.Failed == 0 {
		b.Status = StatusUndone
		t := now
		b.UndoneAt = &t
		if err := saveBatch(m.cfg.StoreDir, b); err != nil {
			return report, err
		}
		_, _ = m.journal.append(now, EventUndo, b.ID, map[string]any{"files": report.Total})
		return report, nil
	}

	b.Status = StatusActive
	_ = saveBatch(m.cfg.StoreDir, b)
	_, _ = m.journal.append(now, EventUndoFailed, b.ID, map[string]any{"failed": report.Failed, "total": report.Total})
	return report, fmt.Errorf("批次 %s 级联撤销有 %d/%d 个条目失败", b.ID, report.Failed, report.Total)
}

// restoreEntry 把单个条目还原到操作前状态并做摘要校验。
func (m *Manager) restoreEntry(b *Batch, e *Entry) EntryResult {
	r := EntryResult{Seq: e.Seq, Name: e.Name, Target: e.Target}
	root := m.cfg.StoreDir

	if e.Overwrite {
		// 覆盖条目：用操作前备份原子替换当前目标，还原旧字节、权限与时间。
		prevAbs := artifactPath(root, b.ID, e.PrevRel)
		if _, err := os.Stat(prevAbs); err != nil {
			r.Detail = "前态备份缺失: " + err.Error()
			return r
		}
		if _, sum, err := copyFile(prevAbs, e.Target, os.FileMode(e.PrevMode), e.PrevMod); err != nil {
			r.Detail = "还原目标前态失败: " + err.Error()
			return r
		} else if sum != e.PrevSHA256 {
			r.Detail = "目标前态哈希校验不一致"
			return r
		}
		r.Action = "restore-target-prev"
	} else {
		// 新增条目：操作前目标不存在，删除本次落入的文件。
		if err := os.Remove(e.Target); err != nil && !os.IsNotExist(err) {
			r.Detail = "移除投放文件失败: " + err.Error()
			return r
		}
		r.Action = "remove-placed-target"
	}

	// 移动投放：源路径在投放后已不存在，从可信暂存副本还原源文件。
	if e.Mode == string(ModeMove) {
		payloadAbs := artifactPath(root, b.ID, e.PayloadRel)
		if _, err := os.Stat(payloadAbs); err != nil {
			r.Detail = "暂存载荷缺失，无法还原源文件: " + err.Error()
			return r
		}
		if _, sum, err := copyFile(payloadAbs, e.Source, os.FileMode(e.SourceMode), e.SourceMod); err != nil {
			r.Detail = "还原源文件失败: " + err.Error()
			return r
		} else if sum != e.SHA256 {
			r.Detail = "源文件还原哈希校验不一致"
			return r
		}
		r.Action += "+restore-source"
	}
	r.OK = true
	return r
}

// Redrop 在撤回之后，仅凭批次暂存副本把同一批文件重新投到原目标，
// 不依赖用户找回原始源文件。重投产生一个可再次撤销的新批次并与父批次关联。
func (m *Manager) Redrop(batchID string) (*Batch, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	now := m.now()
	parent, err := m.loadBatchForAction(batchID)
	if err != nil {
		return nil, err
	}
	if m.isExpired(parent, now) {
		_ = os.RemoveAll(batchDir(m.cfg.StoreDir, parent.ID))
		_, _ = m.journal.append(now, EventExpire, parent.ID, map[string]any{"reason": "redrop-after-ttl"})
		return nil, fmt.Errorf("%w: %s", ErrExpired, parent.ID)
	}
	if parent.Status != StatusUndone {
		return nil, fmt.Errorf("%w: 批次 %s 当前状态=%s", ErrNotUndone, parent.ID, parent.Status)
	}

	nb := &Batch{
		ID:        m.newID("r"),
		ParentID:  parent.ID,
		Status:    StatusActive,
		Mode:      string(ModeCopy),
		DestDir:   parent.DestDir,
		Note:      "redrop from " + parent.ID,
		CreatedAt: now,
		ExpiresAt: now.Add(m.cfg.TTL),
	}
	bdir := batchDir(m.cfg.StoreDir, nb.ID)
	if err := ensureDir(filepath.Join(bdir, "payload")); err != nil {
		return nil, err
	}
	if err := ensureDir(filepath.Join(bdir, "prev")); err != nil {
		return nil, err
	}

	for _, pe := range parent.Entries {
		parentPayload := artifactPath(m.cfg.StoreDir, parent.ID, pe.PayloadRel)
		if _, err := os.Stat(parentPayload); err != nil {
			return nil, fmt.Errorf("%w: 父批次暂存缺失 %s: %v", ErrArtifactMissing, pe.Name, err)
		}
		e := &Entry{
			Seq:        len(nb.Entries),
			Mode:       string(ModeCopy), // 重投等价于从仓库暂存副本复制
			Source:     pe.Source,        // 仅保留逻辑来源记录，绝不读取该路径
			Target:     pe.Target,
			Name:       pe.Name,
			Size:       pe.Size,
			SHA256:     pe.SHA256,
			SourceMode: pe.SourceMode,
			SourceMod:  pe.SourceMod,
		}
		payloadRel := fmt.Sprintf("payload/%03d.bin", e.Seq)
		payloadAbs := artifactPath(m.cfg.StoreDir, nb.ID, payloadRel)
		if _, sum, err := copyFile(parentPayload, payloadAbs, os.FileMode(pe.SourceMode), pe.SourceMod); err != nil {
			return nil, err
		} else if sum != pe.SHA256 {
			return nil, fmt.Errorf("重投暂存复制哈希不一致: %s", pe.Name)
		}
		e.PayloadRel = payloadRel

		// 撤回后，覆盖类目标已还原为旧内容：重投会再次覆盖它，
		// 因此把当前目标作为新批次的前态备份，保证重投本身也可撤销。
		if tst, err := os.Stat(e.Target); err == nil && !tst.IsDir() {
			prevRel := fmt.Sprintf("prev/%03d.bin", e.Seq)
			prevAbs := artifactPath(m.cfg.StoreDir, nb.ID, prevRel)
			pn, psum, err := copyFile(e.Target, prevAbs, tst.Mode().Perm(), tst.ModTime().UnixNano())
			if err != nil {
				return nil, err
			}
			e.Overwrite = true
			e.PrevRel = prevRel
			e.PrevSHA256 = psum
			e.PrevSize = pn
			e.PrevMode = uint32(tst.Mode().Perm())
			e.PrevMod = tst.ModTime().UnixNano()
		}

		if _, _, err := copyFile(payloadAbs, e.Target, os.FileMode(e.SourceMode), e.SourceMod); err != nil {
			return nil, fmt.Errorf("重新投放失败 %s: %w", e.Name, err)
		}
		gotSum, _, err := sha256File(e.Target)
		if err != nil {
			return nil, err
		}
		if gotSum != e.SHA256 {
			return nil, fmt.Errorf("重投后哈希不一致 %s", e.Name)
		}
		e.Kind = string(Classify(ModeCopy, e.Overwrite))
		nb.Entries = append(nb.Entries, e)
		nb.Bytes += e.Size + e.PrevSize
	}

	if err := saveBatch(m.cfg.StoreDir, nb); err != nil {
		return nil, err
	}
	parent.Status = StatusRedropped
	t := now
	parent.RedroppedAt = &t
	if err := saveBatch(m.cfg.StoreDir, parent); err != nil {
		return nil, err
	}
	_, _ = m.journal.append(now, EventRedrop, nb.ID, map[string]any{
		"parent": parent.ID, "files": len(nb.Entries),
	})
	return nb, nil
}

// List 返回全部批次摘要，按创建时间倒序——这是 UI 撤销入口的数据来源。
func (m *Manager) List() ([]Summary, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.now()
	dir := filepath.Join(m.cfg.StoreDir, "batches")
	ents, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var out []Summary
	for _, d := range ents {
		if !d.IsDir() {
			continue
		}
		b, err := m.loadBatch(d.Name())
		if err != nil {
			continue // 元数据缺失的残留目录跳过；Purge 负责清理
		}
		kinds := make([]string, 0, len(b.Entries))
		seen := map[string]bool{}
		for _, e := range b.Entries {
			if !seen[e.Kind] {
				seen[e.Kind] = true
				kinds = append(kinds, e.Kind)
			}
		}
		rem := b.ExpiresAt.Sub(now)
		if rem < 0 {
			rem = 0
		}
		out = append(out, Summary{
			ID: b.ID, ParentID: b.ParentID, Status: b.Status, DestDir: b.DestDir,
			CreatedAt: b.CreatedAt, ExpiresAt: b.ExpiresAt, TTLRemaining: rem,
			Files: len(b.Entries), Bytes: b.Bytes, Kinds: kinds,
			Undoable: b.Status == StatusActive && !m.isExpired(b, now),
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
	return out, nil
}

// PurgeExpired 清除所有到达 TTL 的批次工件目录并写 expire 日志，返回清除批次数。
func (m *Manager) PurgeExpired() (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.now()
	dir := filepath.Join(m.cfg.StoreDir, "batches")
	ents, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return 0, nil
		}
		return 0, err
	}
	n := 0
	for _, d := range ents {
		if !d.IsDir() {
			continue
		}
		b, err := m.loadBatch(d.Name())
		if err != nil {
			continue
		}
		if !m.isExpired(b, now) {
			continue
		}
		if err := os.RemoveAll(batchDir(m.cfg.StoreDir, b.ID)); err != nil {
			return n, err
		}
		n++
		_, _ = m.journal.append(now, EventExpire, b.ID, map[string]any{"reason": "ttl-purge"})
	}
	return n, nil
}

// DiskUsage 返回仓库总字节（含日志）与批次工件字节（撤销保留物）。
func (m *Manager) DiskUsage() (total, batchBytes int64, err error) {
	total, err = dirSize(m.cfg.StoreDir)
	if err != nil {
		return 0, 0, err
	}
	batchBytes, err = dirSize(filepath.Join(m.cfg.StoreDir, "batches"))
	if err != nil {
		if os.IsNotExist(err) {
			return total, 0, nil
		}
		return total, 0, err
	}
	return total, batchBytes, nil
}

// JournalBytes 返回审计日志占用字节。
func (m *Manager) JournalBytes() (int64, error) {
	st, err := os.Stat(m.journal.path)
	if err != nil {
		if os.IsNotExist(err) {
			return 0, nil
		}
		return 0, err
	}
	return st.Size(), nil
}
