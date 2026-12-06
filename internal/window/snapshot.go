package window

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"godesktop/internal/model"
)

// 快照格式版本。
//
//	v0（LegacyVersion）：最初的无版本号快照，落盘内容是一个裸 JSON 数组，
//	几何用旧字段表达——顶层扁平的 x/y/w/h 或 width/height，或 Go 默认的
//	Bounds{X,Y,W,H}。新解析器若只按新字段（bounds{x,y,w,h}）读取，
//	旧坐标会全部读成零值。
//	v1（SnapshotVersion）：带版本信封的当前格式，几何统一为 bounds{x,y,w,h}，
//	每条窗口记录带 updated_at，信封带 saved_at 与保存时的屏幕拓扑。
const (
	SnapshotVersion = 1
	LegacyVersion   = 0

	// 字段范围阈值：超出即视为损坏条目，而不是合法布局。
	MinWindowDim        = 1
	MaxWindowDim        = 32768
	MaxCoord            = 1_000_000
	MaxSnapshotWins     = 512
	MaxHistoryRecords   = 200 // 历史窗口记录条数上限
	DefaultMaxRecordAge = 365 * 24 * time.Hour
)

var (
	// ErrSnapshotCorruptJSON 表示快照字节不是可解析的 JSON。
	ErrSnapshotCorruptJSON = errors.New("快照 JSON 损坏")
	// ErrSnapshotVersion 表示快照版本不受支持（比当前新或为负）。
	ErrSnapshotVersion = errors.New("快照版本不受支持")
	// ErrSnapshotInvalid 表示快照未通过版本/字段范围校验。
	// 策略：坏快照整体丢弃并回默认布局，不逐条抢救。
	ErrSnapshotInvalid = errors.New("快照校验未通过")
)

// Record 是快照中的一条窗口记录。
type Record struct {
	Window    model.Window
	UpdatedAt time.Time // 零值表示旧格式未记录时间；年龄裁剪时保留
}

// Snapshot 是已迁移、已校验的布局快照（领域模型）。
type Snapshot struct {
	Version int
	SavedAt time.Time
	Screen  model.Rect
	Records []Record
}

// RestoreReport 记录一次恢复的去向。
type RestoreReport struct {
	Restored      int `json:"restored"`
	StaleSkipped  int `json:"stale_skipped"`
	HiddenSkipped int `json:"hidden_skipped"`
}

// wireRect 是落盘的矩形字段（snake/lower 显式标签）。
type wireRect struct {
	X int `json:"x"`
	Y int `json:"y"`
	W int `json:"w"`
	H int `json:"h"`
}

func rectToWire(r model.Rect) wireRect {
	return wireRect{X: r.X, Y: r.Y, W: r.W, H: r.H}
}

func rectFromWire(r wireRect) model.Rect {
	return model.Rect{X: r.X, Y: r.Y, W: r.W, H: r.H}
}

// wireRecord 是落盘的窗口记录。
type wireRecord struct {
	ID        string     `json:"id"`
	Title     string     `json:"title"`
	Kind      string     `json:"kind"`
	Visible   bool       `json:"visible"`
	Z         int        `json:"z"`
	Bounds    wireRect   `json:"bounds"`
	UpdatedAt *time.Time `json:"updated_at,omitempty"`
}

func recordToWire(r Record) wireRecord {
	w := wireRecord{
		ID:      r.Window.ID,
		Title:   r.Window.Title,
		Kind:    r.Window.Kind,
		Visible: r.Window.Visible,
		Z:       r.Window.Z,
		Bounds:  rectToWire(r.Window.Bounds),
	}
	if !r.UpdatedAt.IsZero() {
		t := r.UpdatedAt
		w.UpdatedAt = &t
	}
	return w
}

func recordFromWire(w wireRecord) Record {
	r := Record{
		Window: model.Window{
			ID:      w.ID,
			Title:   w.Title,
			Kind:    w.Kind,
			Visible: w.Visible,
			Z:       w.Z,
			Bounds:  rectFromWire(w.Bounds),
		},
	}
	if w.UpdatedAt != nil {
		r.UpdatedAt = *w.UpdatedAt
	}
	return r
}

// wireSnapshot 是 v1 信封。
type wireSnapshot struct {
	Version int          `json:"version"`
	SavedAt time.Time    `json:"saved_at"`
	Screen  wireRect     `json:"screen"`
	Windows []wireRecord `json:"windows"`
}

// wireHeader 只取版本，用于在解析窗口前先做版本策略判定。
type wireHeader struct {
	Version int `json:"version"`
}

// legacyRect 兼容旧格式里矩形的各种字段命名。编码/json 对键名大小写不敏感，
// 所以 Go 默认的 X/Y/W/H 也能落到对应字段；width/height 是另一套旧名。
type legacyRect struct {
	X      int `json:"x"`
	Y      int `json:"y"`
	W      int `json:"w"`
	H      int `json:"h"`
	Width  int `json:"width"`
	Height int `json:"height"`
}

func (r legacyRect) rect() model.Rect {
	w, h := r.W, r.H
	if w == 0 {
		w = r.Width
	}
	if h == 0 {
		h = r.Height
	}
	return model.Rect{X: r.X, Y: r.Y, W: w, H: h}
}

// legacyRecord 兼容 v0 裸数组/无版本信封里的各种旧字段形态。
type legacyRecord struct {
	ID        string      `json:"id"`
	Title     string      `json:"title"`
	Kind      string      `json:"kind"`
	Visible   *bool       `json:"visible"`
	Z         int         `json:"z"`
	X         int         `json:"x"`
	Y         int         `json:"y"`
	W         int         `json:"w"`
	H         int         `json:"h"`
	Width     int         `json:"width"`
	Height    int         `json:"height"`
	Bounds    *legacyRect `json:"bounds"`
	Geo       *legacyRect `json:"geo"`
	UpdatedAt *time.Time  `json:"updated_at"`
	SavedAt   *time.Time  `json:"saved_at"`
}

func decodeLegacyRecord(raw json.RawMessage) (Record, error) {
	var lr legacyRecord
	if err := json.Unmarshal(raw, &lr); err != nil {
		return Record{}, fmt.Errorf("%w: 旧记录解析失败: %v", ErrSnapshotCorruptJSON, err)
	}
	// 几何优先级：嵌套 bounds（新一点的旧形态）> 嵌套 geo > 顶层扁平字段。
	b := model.Rect{X: lr.X, Y: lr.Y, W: lr.W, H: lr.H}
	if b.W == 0 {
		b.W = lr.Width
	}
	if b.H == 0 {
		b.H = lr.Height
	}
	if lr.Geo != nil {
		b = lr.Geo.rect()
	}
	if lr.Bounds != nil {
		b = lr.Bounds.rect()
	}
	visible := true
	if lr.Visible != nil {
		visible = *lr.Visible
	}
	rec := Record{
		Window: model.Window{
			ID:      lr.ID,
			Title:   lr.Title,
			Kind:    lr.Kind,
			Visible: visible,
			Z:       lr.Z,
			Bounds:  b,
		},
	}
	if lr.UpdatedAt != nil {
		rec.UpdatedAt = *lr.UpdatedAt
	} else if lr.SavedAt != nil {
		rec.UpdatedAt = *lr.SavedAt
	}
	return rec, nil
}

func decodeLegacyArray(data []byte) (Snapshot, error) {
	var raws []json.RawMessage
	if err := json.Unmarshal(data, &raws); err != nil {
		return Snapshot{}, fmt.Errorf("%w: 旧快照数组解析失败: %v", ErrSnapshotCorruptJSON, err)
	}
	snap := Snapshot{Version: SnapshotVersion, Records: make([]Record, 0, len(raws))}
	for i, raw := range raws {
		rec, err := decodeLegacyRecord(raw)
		if err != nil {
			return Snapshot{}, fmt.Errorf("第 %d 条: %w", i, err)
		}
		snap.Records = append(snap.Records, rec)
	}
	return snap, nil
}

func decodeLegacyEnvelope(data []byte) (Snapshot, error) {
	var env struct {
		SavedAt time.Time         `json:"saved_at"`
		Screen  *wireRect         `json:"screen"`
		Windows []json.RawMessage `json:"windows"`
	}
	if err := json.Unmarshal(data, &env); err != nil {
		return Snapshot{}, fmt.Errorf("%w: 无版本信封解析失败: %v", ErrSnapshotCorruptJSON, err)
	}
	snap := Snapshot{Version: SnapshotVersion, SavedAt: env.SavedAt}
	if env.Screen != nil {
		snap.Screen = rectFromWire(*env.Screen)
	}
	snap.Records = make([]Record, 0, len(env.Windows))
	for i, raw := range env.Windows {
		rec, err := decodeLegacyRecord(raw)
		if err != nil {
			return Snapshot{}, fmt.Errorf("第 %d 条: %w", i, err)
		}
		snap.Records = append(snap.Records, rec)
	}
	return snap, nil
}

// DecodeSnapshot 解析快照字节：识别版本、把无版本号的 v0 旧快照迁移到当前格式，
// 再对版本与字段范围做整体校验。任一步失败都返回错误；调用方应整体丢弃这份
// 快照并回退默认布局，而不是逐条抢救损坏条目。
func DecodeSnapshot(data []byte) (Snapshot, error) {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return Snapshot{}, fmt.Errorf("%w: 空快照", ErrSnapshotCorruptJSON)
	}
	var snap Snapshot
	var err error
	switch trimmed[0] {
	case '[':
		snap, err = decodeLegacyArray(trimmed)
	case '{':
		var h wireHeader
		if err := json.Unmarshal(trimmed, &h); err != nil {
			return Snapshot{}, fmt.Errorf("%w: 版本头解析失败: %v", ErrSnapshotCorruptJSON, err)
		}
		switch {
		case h.Version > SnapshotVersion || h.Version < 0:
			return Snapshot{}, fmt.Errorf("%w: 文件版本 %d，当前支持 %d", ErrSnapshotVersion, h.Version, SnapshotVersion)
		case h.Version == SnapshotVersion:
			var wf wireSnapshot
			if err := json.Unmarshal(trimmed, &wf); err != nil {
				return Snapshot{}, fmt.Errorf("%w: v%d 快照解析失败: %v", ErrSnapshotCorruptJSON, SnapshotVersion, err)
			}
			snap = Snapshot{Version: SnapshotVersion, SavedAt: wf.SavedAt, Screen: rectFromWire(wf.Screen)}
			snap.Records = make([]Record, 0, len(wf.Windows))
			for _, wr := range wf.Windows {
				snap.Records = append(snap.Records, recordFromWire(wr))
			}
		default: // Version == 0：没有版本号的旧信封
			snap, err = decodeLegacyEnvelope(trimmed)
		}
	default:
		return Snapshot{}, fmt.Errorf("%w: 无法识别的快照开头 %q", ErrSnapshotCorruptJSON, trimmed[0])
	}
	if err != nil {
		return Snapshot{}, err
	}
	if err := ValidateSnapshot(snap); err != nil {
		return Snapshot{}, err
	}
	snap.Version = SnapshotVersion
	return snap, nil
}

// ValidateSnapshot 校验当前版本快照：版本号、条数、ID 非空且唯一、
// 宽高与坐标的字段范围、Z 非负。任一不满足即返回 ErrSnapshotInvalid。
func ValidateSnapshot(s Snapshot) error {
	if s.Version != SnapshotVersion {
		return fmt.Errorf("%w: 快照版本 %d 不受支持（当前 %d）", ErrSnapshotVersion, s.Version, SnapshotVersion)
	}
	if len(s.Records) > MaxSnapshotWins {
		return fmt.Errorf("%w: 窗口条数 %d 超过上限 %d", ErrSnapshotInvalid, len(s.Records), MaxSnapshotWins)
	}
	ids := make(map[string]struct{}, len(s.Records))
	for i, r := range s.Records {
		w := r.Window
		where := fmt.Sprintf("第 %d 条", i)
		if strings.TrimSpace(w.ID) == "" {
			return fmt.Errorf("%w: %s 缺少窗口 id", ErrSnapshotInvalid, where)
		}
		if _, dup := ids[w.ID]; dup {
			return fmt.Errorf("%w: %s 窗口 id 重复 %q", ErrSnapshotInvalid, where, w.ID)
		}
		ids[w.ID] = struct{}{}
		if w.Bounds.W < MinWindowDim || w.Bounds.W > MaxWindowDim {
			return fmt.Errorf("%w: 窗口 %q 宽度 %d 超出范围 [%d,%d]", ErrSnapshotInvalid, w.ID, w.Bounds.W, MinWindowDim, MaxWindowDim)
		}
		if w.Bounds.H < MinWindowDim || w.Bounds.H > MaxWindowDim {
			return fmt.Errorf("%w: 窗口 %q 高度 %d 超出范围 [%d,%d]", ErrSnapshotInvalid, w.ID, w.Bounds.H, MinWindowDim, MaxWindowDim)
		}
		if w.Bounds.X < -MaxCoord || w.Bounds.X > MaxCoord {
			return fmt.Errorf("%w: 窗口 %q X 坐标 %d 超出范围 [%d,%d]", ErrSnapshotInvalid, w.ID, w.Bounds.X, -MaxCoord, MaxCoord)
		}
		if w.Bounds.Y < -MaxCoord || w.Bounds.Y > MaxCoord {
			return fmt.Errorf("%w: 窗口 %q Y 坐标 %d 超出范围 [%d,%d]", ErrSnapshotInvalid, w.ID, w.Bounds.Y, -MaxCoord, MaxCoord)
		}
		if w.Z < 0 {
			return fmt.Errorf("%w: 窗口 %q Z 序为负 %d", ErrSnapshotInvalid, w.ID, w.Z)
		}
	}
	return nil
}

// NewSnapshot 用当前窗口栈构造快照，所有记录盖同一个保存时间。
func NewSnapshot(wins []model.Window, screen model.Rect, at time.Time) Snapshot {
	s := Snapshot{Version: SnapshotVersion, SavedAt: at, Screen: screen}
	if s.SavedAt.IsZero() {
		s.SavedAt = time.Now()
	}
	s.Records = make([]Record, 0, len(wins))
	for _, w := range wins {
		s.Records = append(s.Records, Record{Window: w, UpdatedAt: s.SavedAt})
	}
	return s
}

// EncodeSnapshot 把快照序列化为当前版本的带缩进 JSON。
func EncodeSnapshot(s Snapshot) ([]byte, error) {
	if s.Version == 0 {
		s.Version = SnapshotVersion
	}
	if err := ValidateSnapshot(s); err != nil {
		return nil, err
	}
	if s.SavedAt.IsZero() {
		s.SavedAt = time.Now()
	}
	wf := wireSnapshot{
		Version: SnapshotVersion,
		SavedAt: s.SavedAt,
		Screen:  rectToWire(s.Screen),
		Windows: make([]wireRecord, 0, len(s.Records)),
	}
	for _, r := range s.Records {
		wf.Windows = append(wf.Windows, recordToWire(r))
	}
	return json.MarshalIndent(wf, "", "  ")
}

// SaveSnapshotFile 把快照写入 path（0644）。
func SaveSnapshotFile(path string, s Snapshot) error {
	data, err := EncodeSnapshot(s)
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}

// LoadSnapshotFile 从 path 读取并解析快照。
func LoadSnapshotFile(path string) (Snapshot, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Snapshot{}, err
	}
	return DecodeSnapshot(data)
}

// DefaultLayout 是快照不可用时的安全默认布局：单个主页窗口完整落在屏幕内。
func DefaultLayout(screen model.Rect) []model.Window {
	w := model.Window{
		ID:      "main",
		Title:   "主页",
		Kind:    "main",
		Visible: true,
		Z:       0,
		Bounds: model.Rect{
			X: screen.X + 120,
			Y: screen.Y + 80,
			W: 960,
			H: 640,
		},
	}
	w.Bounds = ClampRestore(w.Bounds, screen)
	return []model.Window{w}
}

// RestoreSnapshot 把已校验快照恢复进 m：先按记录年龄过滤（零时间的旧记录保留），
// 再交给 Manager.Restore 做当前屏幕二次夹屏。
func RestoreSnapshot(m *Manager, s Snapshot, now time.Time, maxAge time.Duration) RestoreReport {
	rep := RestoreReport{}
	wins := make([]model.Window, 0, len(s.Records))
	for _, r := range s.Records {
		if !r.Window.Visible {
			rep.HiddenSkipped++
			continue
		}
		if maxAge > 0 && !r.UpdatedAt.IsZero() && now.Sub(r.UpdatedAt) > maxAge {
			rep.StaleSkipped++
			continue
		}
		wins = append(wins, r.Window)
	}
	rep.Restored = m.Restore(wins)
	return rep
}

// HistoryStore 是有上限、有年龄裁剪的历史窗口记录库：
// 每个窗口 ID 只保留最近一次见到的布局；总条数受 MaxRecords 约束，
// 超过 MaxAge 的记录在 Prune/Active 时排除。这样三年前的窗口不会被一并开出。
type HistoryStore struct {
	mu         sync.Mutex
	Records    []Record
	MaxRecords int
	MaxAge     time.Duration
}

// NewHistoryStore 建历史库；maxRecords/maxAge 传 <=0 时用默认值。
func NewHistoryStore(maxRecords int, maxAge time.Duration) *HistoryStore {
	if maxRecords <= 0 {
		maxRecords = MaxHistoryRecords
	}
	if maxAge <= 0 {
		maxAge = DefaultMaxRecordAge
	}
	return &HistoryStore{MaxRecords: maxRecords, MaxAge: maxAge}
}

// Upsert 按 ID 记录或更新一个窗口；at 为零时间时取当前时间。
func (h *HistoryStore) Upsert(w model.Window, at time.Time) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if at.IsZero() {
		at = time.Now()
	}
	for i := range h.Records {
		if h.Records[i].Window.ID == w.ID {
			h.Records[i].Window = w
			h.Records[i].UpdatedAt = at
			return
		}
	}
	h.Records = append(h.Records, Record{Window: w, UpdatedAt: at})
}

// Prune 先删除超过 MaxAge 的记录，再把条数裁到 MaxRecords（淘汰 UpdatedAt 最旧的，
// 保留其余记录的原有顺序）。返回裁剪后条数。
func (h *HistoryStore) Prune(now time.Time) int {
	h.mu.Lock()
	defer h.mu.Unlock()
	kept := make([]Record, 0, len(h.Records))
	for _, r := range h.Records {
		if h.MaxAge > 0 && !r.UpdatedAt.IsZero() && now.Sub(r.UpdatedAt) > h.MaxAge {
			continue
		}
		kept = append(kept, r)
	}
	if len(kept) > h.MaxRecords {
		// 找出最旧的 len-MaxRecords 条的下标（零时间视为最旧）。
		idx := make([]int, len(kept))
		for i := range idx {
			idx[i] = i
		}
		sort.SliceStable(idx, func(a, b int) bool {
			return kept[idx[a]].UpdatedAt.Before(kept[idx[b]].UpdatedAt)
		})
		evict := make(map[int]bool, h.MaxRecords)
		for _, i := range idx[:len(kept)-h.MaxRecords] {
			evict[i] = true
		}
		trimmed := kept[:0]
		for i, r := range kept {
			if !evict[i] {
				trimmed = append(trimmed, r)
			}
		}
		kept = trimmed
	}
	h.Records = kept
	return len(h.Records)
}

// Active 返回当前未过期的窗口记录（不修改库）。
func (h *HistoryStore) Active(now time.Time) []model.Window {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]model.Window, 0, len(h.Records))
	for _, r := range h.Records {
		if h.MaxAge > 0 && !r.UpdatedAt.IsZero() && now.Sub(r.UpdatedAt) > h.MaxAge {
			continue
		}
		out = append(out, r.Window)
	}
	return out
}

// Restore 把未过期的历史记录恢复进 m（恢复路径同样做当前屏夹屏），返回恢复条数。
func (h *HistoryStore) Restore(m *Manager, now time.Time) int {
	return m.Restore(h.Active(now))
}

type historyFile struct {
	Version int          `json:"version"`
	Records []wireRecord `json:"records"`
}

// EncodeHistory 序列化历史库。
func (h *HistoryStore) EncodeHistory() ([]byte, error) {
	h.mu.Lock()
	recs := make([]Record, len(h.Records))
	copy(recs, h.Records)
	h.mu.Unlock()
	wf := historyFile{Version: SnapshotVersion, Records: make([]wireRecord, 0, len(recs))}
	for _, r := range recs {
		wf.Records = append(wf.Records, recordToWire(r))
	}
	return json.MarshalIndent(wf, "", "  ")
}

// DecodeHistory 反序列化历史库并校验字段范围。
func DecodeHistory(data []byte) (*HistoryStore, error) {
	var hf historyFile
	if err := json.Unmarshal(data, &hf); err != nil {
		return nil, fmt.Errorf("%w: 历史记录解析失败: %v", ErrSnapshotCorruptJSON, err)
	}
	s := Snapshot{Version: SnapshotVersion, Records: make([]Record, 0, len(hf.Records))}
	for _, wr := range hf.Records {
		s.Records = append(s.Records, recordFromWire(wr))
	}
	if err := ValidateSnapshot(s); err != nil {
		return nil, err
	}
	h := NewHistoryStore(0, 0)
	h.Records = s.Records
	return h, nil
}

// SaveHistoryFile / LoadHistoryFile 是历史库的文件读写。
func (h *HistoryStore) SaveHistoryFile(path string) error {
	data, err := h.EncodeHistory()
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}

func LoadHistoryFile(path string) (*HistoryStore, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return DecodeHistory(data)
}
