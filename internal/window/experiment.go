package window

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"godesktop/internal/model"
)

// ExperimentScreen 是实验恢复时的当前屏幕：单显示器 1920x1080，
// 模拟外接显示器被拔掉之后的拓扑。
var ExperimentScreen = model.Rect{X: 0, Y: 0, W: 1920, H: 1080}

// 语料规模与类别构成（固定、确定性，不依赖随机数）。
const (
	expLegacyN      = 300 // 无版本号旧快照，旧扁平字段
	expCorruptN     = 350 // 语义损坏条目（7 种损坏模式各 50）
	expTopologyN    = 50  // 合法快照但坐标在已拔掉的外接屏上
	expCleanN       = 300 // 合法 v1 且坐标在当前屏内
	expCorruptKinds = 7
)

// CategoryRow 是一个语料类别的两版对照结果。
type CategoryRow struct {
	Category         string `json:"category"`
	Description      string `json:"description"`
	N                int    `json:"n"`
	NaiveMisplaced   int    `json:"naive_misplaced"`
	GuardedOutcome   string `json:"guarded_outcome"` // migrated / valid / clamped / defaulted
	GuardedMisplaced int    `json:"guarded_misplaced"`
}

// ArmReport 是一条恢复管线的汇总指标。
type ArmReport struct {
	Name         string        `json:"name"`
	Policy       string        `json:"policy"`
	Total        int           `json:"total"`
	Misplaced    int           `json:"misplaced"`
	MisplaceRate float64       `json:"misplace_rate"`
	Accepted     int           `json:"accepted"`
	Rejected     int           `json:"rejected"`
	Defaulted    int           `json:"defaulted"`
	Restored     int           `json:"restored"`
	Rows         []CategoryRow `json:"rows"`
}

// HistoryDemoReport 是历史上限/年龄裁剪的演示结果。
type HistoryDemoReport struct {
	Seeded          int `json:"seeded"`
	AncientSeeded   int `json:"ancient_seeded"`
	MaxRecords      int `json:"max_records"`
	MaxAgeDays      int `json:"max_age_days"`
	AfterPrune      int `json:"after_prune"`
	ActiveNow       int `json:"active_now"`
	AncientRestored int `json:"ancient_restored"`
}

// ExperimentReport 是“有无校验两版摆开”的完整实验结果。
type ExperimentReport struct {
	GeneratedAt time.Time         `json:"generated_at"`
	Screen      model.Rect        `json:"screen"`
	TotalCases  int               `json:"total_cases"`
	Naive       ArmReport         `json:"naive_unchecked"`
	Guarded     ArmReport         `json:"guarded_validated"`
	HistoryDemo HistoryDemoReport `json:"history_demo"`
}

// expCase 是一条固定语料。want 是该用例的真实目标矩形（单窗口用例）。
type expCase struct {
	category string
	desc     string
	raw      []byte
	want     model.Rect
	outcome  string // 校验版对该类的预期去向
}

// ---- 无校验基线：复刻修复前的解析行为 ----

// naiveRect 只认识新格式的嵌套 bounds 字段。
type naiveRect struct {
	X int `json:"x"`
	Y int `json:"y"`
	W int `json:"w"`
	H int `json:"h"`
}

// naiveWindow 是修复前解析器眼中的窗口：只有新嵌套几何，
// 旧快照的顶层 x/y/w/h/width/height 全部被忽略 → 坐标读成零值。
type naiveWindow struct {
	ID      string    `json:"id"`
	Title   string    `json:"title"`
	Visible bool      `json:"visible"`
	Z       int       `json:"z"`
	Bounds  naiveRect `json:"bounds"`
}

type naiveFile struct {
	Version int           `json:"version"`
	Windows []naiveWindow `json:"windows"`
}

// naiveLoad 模拟“无版本处理、无迁移、无校验”的旧加载路径。
func naiveLoad(raw []byte) ([]model.Window, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) > 0 && trimmed[0] == '[' {
		var ws []naiveWindow
		if err := json.Unmarshal(trimmed, &ws); err != nil {
			return nil, err
		}
		out := make([]model.Window, 0, len(ws))
		for _, w := range ws {
			out = append(out, model.Window{
				ID: w.ID, Title: w.Title, Visible: w.Visible, Z: w.Z,
				Bounds: model.Rect{X: w.Bounds.X, Y: w.Bounds.Y, W: w.Bounds.W, H: w.Bounds.H},
			})
		}
		return out, nil
	}
	var f naiveFile
	if err := json.Unmarshal(trimmed, &f); err != nil {
		return nil, err
	}
	out := make([]model.Window, 0, len(f.Windows))
	for _, w := range f.Windows {
		out = append(out, model.Window{
			ID: w.ID, Title: w.Title, Visible: w.Visible, Z: w.Z,
			Bounds: model.Rect{X: w.Bounds.X, Y: w.Bounds.Y, W: w.Bounds.W, H: w.Bounds.H},
		})
	}
	return out, nil
}

// judgeWindows 判定恢复结果是否错位：id 合法且唯一、尺寸为正、
// 矩形原样落在当前屏幕内（无夹屏基线不做任何修正）。
func judgeWindows(ws []model.Window, screen model.Rect) (bool, string) {
	ids := map[string]struct{}{}
	for _, w := range ws {
		if strings.TrimSpace(w.ID) == "" {
			return true, "窗口 id 为空"
		}
		if _, dup := ids[w.ID]; dup {
			return true, "窗口 id 重复: " + w.ID
		}
		ids[w.ID] = struct{}{}
		r := w.Bounds
		if r.W <= 0 || r.H <= 0 {
			return true, fmt.Sprintf("窗口 %s 尺寸非正: %+v", w.ID, r)
		}
		if r.X < screen.X || r.Y < screen.Y ||
			r.X+r.W > screen.X+screen.W || r.Y+r.H > screen.Y+screen.H {
			return true, fmt.Sprintf("窗口 %s 越界: %+v", w.ID, r)
		}
	}
	return false, ""
}

// ---- 语料生成（确定性） ----

// expLegacyWire 是实验语料里 v0 旧快照的落盘形态（顶层扁平几何字段）。
type expLegacyWire struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	Kind    string `json:"kind,omitempty"`
	Visible bool   `json:"visible"`
	Z       int    `json:"z"`
	X       int    `json:"x"`
	Y       int    `json:"y"`
	W       int    `json:"w"`
	H       int    `json:"h"`
}

func expLegacyFlat(i int) expCase {
	w := 200 + i%400
	x := 20 + (i*31)%(1920-w-40)
	h := 150 + i%300
	y := 20 + (i*29)%(1080-h-40)
	r := model.Rect{X: x, Y: y, W: w, H: h}
	rec := expLegacyWire{
		ID:      fmt.Sprintf("legacy-%03d", i),
		Title:   "旧版窗口",
		Visible: true,
		Z:       i,
		X:       x, Y: y, W: w, H: h,
	}
	raw, _ := json.Marshal([]expLegacyWire{rec})
	return expCase{category: "legacy-v0", desc: "无版本号裸数组+旧扁平字段", raw: raw, want: r, outcome: "migrated"}
}

func expClean(i int) expCase {
	w := 200 + i%400
	x := 20 + (i*37)%(1920-w-40)
	h := 150 + i%300
	y := 20 + (i*23)%(1080-h-40)
	r := model.Rect{X: x, Y: y, W: w, H: h}
	raw, _ := json.Marshal(wireSnapshot{
		Version: SnapshotVersion,
		SavedAt: time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC),
		Screen:  rectToWire(ExperimentScreen),
		Windows: []wireRecord{{
			ID: fmt.Sprintf("clean-%03d", i), Title: "当前版窗口", Visible: true, Z: i,
			Bounds: rectToWire(r),
		}},
	})
	return expCase{category: "clean-v1", desc: "合法 v1 快照且坐标在当前屏", raw: raw, want: r, outcome: "valid"}
}

func expTopology(i int) expCase {
	w := 300 + i%400
	x := 1920 + (i*23)%(1920-w-20) // 落在右侧已拔掉的外接屏（虚拟桌面 3840 宽）
	h := 200 + i%300
	y := 40 + (i*31)%(1080-h-40)
	r := model.Rect{X: x, Y: y, W: w, H: h}
	savedScreen := model.Rect{X: 0, Y: 0, W: 3840, H: 1080}
	raw, _ := json.Marshal(wireSnapshot{
		Version: SnapshotVersion,
		SavedAt: time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC),
		Screen:  rectToWire(savedScreen),
		Windows: []wireRecord{{
			ID: fmt.Sprintf("ext-%02d", i), Title: "外接屏窗口", Visible: true, Z: i,
			Bounds: rectToWire(r),
		}},
	})
	return expCase{category: "topology-unplug", desc: "合法快照但坐标在已移除的显示器上", raw: raw, want: ClampRestore(r, ExperimentScreen), outcome: "clamped"}
}

// expCorrupt 生成第 i 条损坏语料；7 种模式循环，每种 50 条。
func expCorrupt(i int) expCase {
	kind := i % expCorruptKinds
	id := fmt.Sprintf("corrupt-%d", i)
	mk := func(windows ...map[string]any) []byte {
		f := map[string]any{"version": SnapshotVersion, "saved_at": "2026-12-06T12:00:00Z", "screen": map[string]int{"x": 0, "y": 0, "w": 1920, "h": 1080}, "windows": windows}
		b, _ := json.Marshal(f)
		return b
	}
	win := func(id string, b map[string]int, extra map[string]any) map[string]any {
		m := map[string]any{"id": id, "title": "损坏", "visible": true, "z": 0, "bounds": b}
		for k, v := range extra {
			m[k] = v
		}
		return m
	}
	switch kind {
	case 0: // 零宽
		return expCase{category: "corrupt-zero-size", desc: "宽/高为 0", raw: mk(win(id, map[string]int{"x": 10, "y": 10, "w": 0, "h": 100}, nil)), outcome: "defaulted"}
	case 1: // 负尺寸
		return expCase{category: "corrupt-negative-dim", desc: "宽度为负", raw: mk(win(id, map[string]int{"x": 10, "y": 10, "w": -800, "h": 600}, nil)), outcome: "defaulted"}
	case 2: // 超大尺寸
		return expCase{category: "corrupt-huge-dim", desc: "尺寸超出字段范围", raw: mk(win(id, map[string]int{"x": 10, "y": 10, "w": 9999999, "h": 600}, nil)), outcome: "defaulted"}
	case 3: // 坐标离谱
		return expCase{category: "corrupt-far-coord", desc: "坐标超出字段范围", raw: mk(win(id, map[string]int{"x": 9000000, "y": 10, "w": 800, "h": 600}, nil)), outcome: "defaulted"}
	case 4: // 重复 id
		w1 := win("dup", map[string]int{"x": 10, "y": 10, "w": 100, "h": 100}, nil)
		w2 := win("dup", map[string]int{"x": 20, "y": 20, "w": 100, "h": 100}, nil)
		return expCase{category: "corrupt-duplicate-id", desc: "窗口 id 重复", raw: mk(w1, w2), outcome: "defaulted"}
	case 5: // 空 id
		return expCase{category: "corrupt-empty-id", desc: "窗口 id 为空", raw: mk(win("  ", map[string]int{"x": 10, "y": 10, "w": 100, "h": 100}, nil)), outcome: "defaulted"}
	default: // 未来版本 + 未来字段布局：旧解析器按 v1 字段读成零，校验版按版本拒绝
		f := map[string]any{
			"version":  2,
			"saved_at": "2026-12-06T12:00:00Z",
			"windows": []map[string]any{{
				"id":      id,
				"title":   "未来版",
				"visible": true,
				"z":       0,
				"geo":     map[string]int{"left": 120, "top": 80, "width": 960, "height": 640},
			}},
		}
		b, _ := json.Marshal(f)
		return expCase{category: "corrupt-future-version", desc: "版本号过新且字段布局变化", raw: b, outcome: "defaulted"}
	}
}

func buildCorpus() []expCase {
	cases := make([]expCase, 0, expLegacyN+expCorruptN+expTopologyN+expCleanN)
	for i := 0; i < expLegacyN; i++ {
		cases = append(cases, expLegacyFlat(i))
	}
	for i := 0; i < expCorruptN; i++ {
		cases = append(cases, expCorrupt(i))
	}
	for i := 0; i < expTopologyN; i++ {
		cases = append(cases, expTopology(i))
	}
	for i := 0; i < expCleanN; i++ {
		cases = append(cases, expClean(i))
	}
	return cases
}

// rate 计算占比，n 为 0 时返回 0。
func rate(part, total int) float64 {
	if total == 0 {
		return 0
	}
	return float64(part) / float64(total)
}

// RunExperiment 跑完整的有无校验 A/B 对照，并附带历史上限演示。
func RunExperiment() ExperimentReport {
	corpus := buildCorpus()
	now := time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC)

	rep := ExperimentReport{
		GeneratedAt: now,
		Screen:      ExperimentScreen,
		TotalCases:  len(corpus),
		Naive: ArmReport{
			Name:   "naive-unchecked",
			Policy: "无版本识别/无迁移/无字段校验，旧字段读成零，恢复不夹屏",
			Total:  len(corpus),
		},
		Guarded: ArmReport{
			Name:   "guarded-validated",
			Policy: "v0→v1 一次迁移 + 版本与字段范围整体校验；坏快照整体丢弃回默认布局；恢复按当前屏二次夹屏",
			Total:  len(corpus),
		},
	}

	rowIndex := map[string]int{}
	// rowFor 返回某类别在两条 ArmReport 中对应的行；首次出现时登记。
	// 每次迭代都重新取指针，后续 append 导致的扩容不会留下悬空指针。
	rowFor := func(c expCase) (*CategoryRow, *CategoryRow) {
		idx, ok := rowIndex[c.category]
		if !ok {
			idx = len(rep.Naive.Rows)
			rowIndex[c.category] = idx
			rep.Naive.Rows = append(rep.Naive.Rows, CategoryRow{Category: c.category, Description: c.desc})
			rep.Guarded.Rows = append(rep.Guarded.Rows, CategoryRow{Category: c.category, Description: c.desc})
		}
		return &rep.Naive.Rows[idx], &rep.Guarded.Rows[idx]
	}

	for _, c := range corpus {
		nr, gr := rowFor(c)
		nr.N++
		gr.N++
		gr.GuardedOutcome = c.outcome

		// A 版：无校验基线。
		naiveWins, err := naiveLoad(c.raw)
		naiveMis := false
		if err != nil {
			// 连解析都失败：在无校验管线里同样无法得到合法布局，记为错位。
			naiveMis = true
		} else if mis, _ := judgeWindows(naiveWins, ExperimentScreen); mis {
			naiveMis = true
		}
		if naiveMis {
			rep.Naive.Misplaced++
			nr.NaiveMisplaced++
		} else {
			rep.Naive.Accepted++
		}

		// B 版：生产迁移+校验+恢复管线。
		snap, derr := DecodeSnapshot(c.raw)
		if derr != nil {
			rep.Guarded.Rejected++
			rep.Guarded.Defaulted++
			gr.GuardedOutcome = "defaulted"
			def := DefaultLayout(ExperimentScreen)
			if mis, _ := judgeWindows(def, ExperimentScreen); mis {
				rep.Guarded.Misplaced++
				gr.GuardedMisplaced++
			}
			continue
		}
		m := New(ExperimentScreen)
		RestoreSnapshot(m, snap, now, DefaultMaxRecordAge)
		got := m.Snapshot()
		guardedMis, _ := judgeWindows(got, ExperimentScreen)
		if !guardedMis && c.want != (model.Rect{}) {
			if len(got) != 1 || got[0].Bounds != c.want {
				guardedMis = true
			}
		}
		if guardedMis {
			rep.Guarded.Misplaced++
			gr.GuardedMisplaced++
		} else {
			rep.Guarded.Accepted++
			rep.Guarded.Restored++
		}
	}

	rep.Naive.MisplaceRate = rate(rep.Naive.Misplaced, rep.Naive.Total)
	rep.Guarded.MisplaceRate = rate(rep.Guarded.Misplaced, rep.Guarded.Total)

	rep.HistoryDemo = runHistoryDemo(now)
	return rep
}

func runHistoryDemo(now time.Time) HistoryDemoReport {
	const maxRecords = 100
	maxAge := 365 * 24 * time.Hour
	h := NewHistoryStore(maxRecords, maxAge)
	for i := 0; i < 200; i++ {
		h.Upsert(model.Window{
			ID:      fmt.Sprintf("recent-%03d", i),
			Visible: true,
			Bounds:  model.Rect{X: i % 100, Y: 0, W: 10, H: 10},
		}, now.Add(-time.Duration(i)*24*time.Hour))
	}
	ancient := 3 * 365 * 24 * time.Hour
	for i := 0; i < 50; i++ {
		h.Upsert(model.Window{
			ID:      fmt.Sprintf("ancient-%02d", i),
			Visible: true,
			Bounds:  model.Rect{X: 0, Y: 0, W: 10, H: 10},
		}, now.Add(-ancient-time.Duration(i)*24*time.Hour))
	}
	after := h.Prune(now)
	active := h.Active(now)
	ancientRestored := 0
	for _, w := range active {
		if strings.HasPrefix(w.ID, "ancient-") {
			ancientRestored++
		}
	}
	return HistoryDemoReport{
		Seeded:          250,
		AncientSeeded:   50,
		MaxRecords:      maxRecords,
		MaxAgeDays:      365,
		AfterPrune:      after,
		ActiveNow:       len(active),
		AncientRestored: ancientRestored,
	}
}

// FormatReport 输出给终端阅读的对照表。
func (r ExperimentReport) FormatReport() string {
	var b strings.Builder
	b.WriteString("== 窗口快照：有无校验两版对照（固定确定性语料 1000 例）==\n")
	fmt.Fprintf(&b, "当前屏幕: %+v（模拟拔线后单屏）\n", r.Screen)
	fmt.Fprintf(&b, "\n[A 无校验] %s\n", r.Naive.Policy)
	fmt.Fprintf(&b, "  错位 %d/%d = %.1f%%  判定无错位 %d\n", r.Naive.Misplaced, r.Naive.Total, r.Naive.MisplaceRate*100, r.Naive.Accepted)
	fmt.Fprintf(&b, "\n[B 迁移+校验] %s\n", r.Guarded.Policy)
	fmt.Fprintf(&b, "  错位 %d/%d = %.1f%%  合法恢复 %d  拒绝坏快照 %d（其中回默认布局 %d）\n",
		r.Guarded.Misplaced, r.Guarded.Total, r.Guarded.MisplaceRate*100, r.Guarded.Restored, r.Guarded.Rejected, r.Guarded.Defaulted)
	b.WriteString("\n类别对照:\n")
	b.WriteString(fmt.Sprintf("  %-22s %4s %10s %16s %10s\n", "类别", "N", "无校验错位", "校验版去向", "校验版错位"))
	for i := range r.Naive.Rows {
		nr := r.Naive.Rows[i]
		gr := r.Guarded.Rows[i]
		b.WriteString(fmt.Sprintf("  %-22s %4d %8d(%4.0f%%) %16s %10d\n",
			nr.Category, nr.N, nr.NaiveMisplaced, rate(nr.NaiveMisplaced, nr.N)*100,
			gr.GuardedOutcome, gr.GuardedMisplaced))
	}
	h := r.HistoryDemo
	fmt.Fprintf(&b, "\n[历史上限] 播种 %d 条（含三年前 %d 条），上限 %d 条/年龄 %d 天：裁剪后 %d，可恢复 %d，其中三年前记录 %d\n",
		h.Seeded, h.AncientSeeded, h.MaxRecords, h.MaxAgeDays, h.AfterPrune, h.ActiveNow, h.AncientRestored)
	return b.String()
}
