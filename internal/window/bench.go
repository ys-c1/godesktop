package window

import (
	"encoding/csv"
	"encoding/json"
	"io"
	"math/rand"
	"sort"
	"strconv"

	"godesktop/internal/model"
)

// 基准变体：对应“有无显示器编号”两版以及状态集合缺失的消融。
const (
	// VariantFullState 完整状态集合：稳定 MonitorID + 全屏前矩形 +
	// 同屏工作区还原 + 独立任务栏判定（本次修复版）。
	VariantFullState = "v2_full_state"
	// VariantRectOnly 旧版：全屏前只存矩形，恢复时按“当前屏”用旧 Clamp 夹取。
	VariantRectOnly = "v1_rect_only_current_screen"
	// VariantIDNoWorkArea 有 MonitorID 但恢复只按整屏做旧 Clamp，
	// 不使用工作区/任务栏几何（任务栏判定仍独立执行以暴露差异）。
	VariantIDNoWorkArea = "id_only_legacy_full_bounds_clamp"
	// VariantNoPreRect 状态缺失：没存全屏前矩形，只能把全屏矩形当还原矩形。
	VariantNoPreRect = "missing_pre_rect_use_fullscreen_bounds"
)

// benchLayout 是一块多屏排布模板。
type benchLayout struct {
	Name     string
	Monitors []model.Monitor
}

// BenchLayouts 返回四类确定性多屏排布，覆盖右置/左置/上置/异分辨率。
func BenchLayouts() []benchLayout {
	return []benchLayout{
		{
			Name: "dual-right-1920x1080",
			Monitors: []model.Monitor{
				NewMonitor("mon-primary", model.Rect{X: 0, Y: 0, W: 1920, H: 1080}, 40, TaskbarBottom, true),
				NewMonitor("mon-right", model.Rect{X: 1920, Y: 0, W: 1920, H: 1080}, 40, TaskbarBottom, false),
			},
		},
		{
			Name: "dual-left-1920x1080",
			Monitors: []model.Monitor{
				NewMonitor("mon-primary", model.Rect{X: 0, Y: 0, W: 1920, H: 1080}, 40, TaskbarBottom, true),
				NewMonitor("mon-left", model.Rect{X: -1920, Y: 0, W: 1920, H: 1080}, 40, TaskbarBottom, false),
			},
		},
		{
			Name: "dual-above-1920x1080",
			Monitors: []model.Monitor{
				NewMonitor("mon-primary", model.Rect{X: 0, Y: 0, W: 1920, H: 1080}, 40, TaskbarBottom, true),
				NewMonitor("mon-above", model.Rect{X: 0, Y: -1080, W: 1920, H: 1080}, 40, TaskbarBottom, false),
			},
		},
		{
			Name: "dual-right-2560x1440",
			Monitors: []model.Monitor{
				NewMonitor("mon-primary", model.Rect{X: 0, Y: 0, W: 1920, H: 1080}, 40, TaskbarBottom, true),
				NewMonitor("mon-right-2k", model.Rect{X: 1920, Y: 0, W: 2560, H: 1440}, 48, TaskbarBottom, false),
			},
		},
	}
}

// Scenario 是一次“窗口在 H 屏 -> 全屏 -> 按切换键离开又回来”的确定性会话。
type Scenario struct {
	ID                 int             `json:"id"`
	Kind               string          `json:"kind"`
	LayoutName         string          `json:"layout"`
	Layout             []model.Monitor `json:"-"`
	HomeMonitorID      string          `json:"homeMonitorId"`        // 全屏前窗口归属屏（必须保存的编号）
	FSMonitorID        string          `json:"fullscreenMonitorId"`  // 全屏实际所在屏
	CurrentAfterSwitch string          `json:"currentAfterSwitchId"` // 旧版恢复时认定的“当前屏”
	CrossSwitch        bool            `json:"crossSwitch"`          // 切换回来后当前屏 != 归属屏
	PreRect            model.Rect      `json:"preRect"`              // 全屏前矩形（干净放置，位于工作区内）
}

// CrossBlocks 是每个排布模板 25 个分层位中，跨屏切换的 7 个块位；
// 4 个模板 × 7 = 28/100，即题述“位置错误占比两成八”的规范事件混合。
var crossBlocks = map[int]bool{2: true, 6: true, 10: true, 14: true, 18: true, 21: true, 24: true}

const canonicalSeed = int64(20261207)

// CanonicalScenarios 构造 100 例规范对比语料：4 排布 × 25 会话，
// 每排布 7 例跨屏切换（共 28）、18 例同屏回来（共 72）。
// 矩形由固定种子的 LCG 风格 rand 生成，全部落在归属屏工作区内。
func CanonicalScenarios() []Scenario {
	layouts := BenchLayouts()
	out := make([]Scenario, 0, 100)
	for i := 0; i < 100; i++ {
		li := i % len(layouts)
		block := i / len(layouts) // 每个排布内的块位 0..24
		lay := layouts[li]
		cross := crossBlocks[block]

		homeIdx := (block + li) % len(lay.Monitors)
		home := lay.Monitors[homeIdx]
		current := home
		if cross {
			current = lay.Monitors[(homeIdx+1)%len(lay.Monitors)]
		}

		rng := rand.New(rand.NewSource(canonicalSeed + int64(i)))
		pre := safePlacement(rng, home.WorkArea)

		out = append(out, Scenario{
			ID:                 i,
			Kind:               "canonical",
			LayoutName:         lay.Name,
			Layout:             lay.Monitors,
			HomeMonitorID:      home.ID,
			FSMonitorID:        home.ID,
			CurrentAfterSwitch: current.ID,
			CrossSwitch:        cross,
			PreRect:            pre,
		})
	}
	return out
}

// safePlacement 在工作区内生成一个普通窗口矩形（四周留 20px 边距）。
func safePlacement(rng *rand.Rand, work model.Rect) model.Rect {
	widths := []int{640, 800, 960, 1100}
	heights := []int{480, 600, 720, 860}
	w := widths[rng.Intn(len(widths))]
	h := heights[rng.Intn(len(heights))]
	if w > work.W-40 {
		w = work.W - 40
	}
	if h > work.H-40 {
		h = work.H - 40
	}
	xRange := work.W - w - 40
	yRange := work.H - h - 40
	x := work.X + 20 + rng.Intn(maxInt(1, xRange))
	y := work.Y + 20 + rng.Intn(maxInt(1, yRange))
	return model.Rect{X: x, Y: y, W: w, H: h}
}

// CaseRow 是单个变体在单个会话上的判定行，两套判据分列。
type CaseRow struct {
	ScenarioID         int        `json:"scenarioId"`
	Layout             string     `json:"layout"`
	Variant            string     `json:"variant"`
	HomeMonitor        string     `json:"homeMonitorId"`
	ReferenceMonitor   string     `json:"referenceMonitorId"` // 该变体还原时实际依据的屏
	RestoredMonitor    string     `json:"restoredMonitorId"`
	RestoredRect       model.Rect `json:"restoredRect"`
	OwnershipOK        bool       `json:"ownershipOk"`    // 第一套：屏幕归属
	RectEqualSaved     bool       `json:"rectEqualSaved"` // 第一套：矩形逐值
	WorkAdjusted       bool       `json:"workAdjusted"`
	PositionError      bool       `json:"positionError"`   // 归属错误（“跑到别的屏”主指标）
	TaskbarOccluded    bool       `json:"taskbarOccluded"` // 第二套：独立任务栏判据
	TaskbarOverlapArea int        `json:"taskbarOverlapArea"`
}

// VariantStats 是一个变体在整组语料上的汇总。
type VariantStats struct {
	Variant                 string         `json:"variant"`
	Title                   string         `json:"title"`
	Cases                   int            `json:"cases"`
	OwnershipErrors         int            `json:"ownershipErrors"`
	OwnershipErrorRate      float64        `json:"ownershipErrorRate"`
	RectMismatches          int            `json:"rectMismatches"`
	RectMismatchRate        float64        `json:"rectMismatchRate"`
	WorkAdjustments         int            `json:"workAdjustments"`
	TaskbarOcclusions       int            `json:"taskbarOcclusions"`
	TaskbarOcclusionRate    float64        `json:"taskbarOcclusionRate"`
	TaskbarOverlapAreaTotal int            `json:"taskbarOverlapAreaTotal"`
	TaskbarOverlapAreaMax   int            `json:"taskbarOverlapAreaMax"`
	OwnershipTransitions    map[string]int `json:"ownershipTransitions"`
}

// StressRow 是拓扑/边界压力用例的结果。
type StressRow struct {
	Kind            string `json:"kind"`
	Desc            string `json:"desc"`
	OwnershipOK     bool   `json:"ownershipOk"`
	FellBack        bool   `json:"fellBack"`
	LayoutChanged   bool   `json:"layoutChanged"`
	RectRestored    bool   `json:"rectRestored"`
	WorkAdjusted    bool   `json:"workAdjusted"`
	TaskbarOccluded bool   `json:"taskbarOccluded"`
	TaskbarOverlap  int    `json:"taskbarOverlapArea"`
	Expected        string `json:"expected"`
	Pass            bool   `json:"pass"`
}

// BenchReport 是完整对比结果。
type BenchReport struct {
	Title            string         `json:"title"`
	CanonicalCases   int            `json:"canonicalCases"`
	CrossSwitchCases int            `json:"crossSwitchCases"`
	Schedule         string         `json:"schedule"`
	Variants         []VariantStats `json:"variants"`
	Rows             []CaseRow      `json:"rows"`
	Stress           []StressRow    `json:"stress"`
	StressPassed     int            `json:"stressPassed"`
	StressTotal      int            `json:"stressTotal"`
}

// RunCanonicalBench 跑规范语料的四变体对比 + 拓扑压力集。
func RunCanonicalBench() *BenchReport {
	scenarios := CanonicalScenarios()
	variants := []string{VariantFullState, VariantRectOnly, VariantIDNoWorkArea, VariantNoPreRect}

	report := &BenchReport{
		Title:            "全屏恢复：有无显示器编号 / 状态缺失消融对比",
		CanonicalCases:   len(scenarios),
		CrossSwitchCases: 28,
		Schedule:         "4 layouts x 25 cases; 7 cross-switch blocks per layout = 28/100; fixed seed 20261207",
	}

	allRows := make([]CaseRow, 0, len(scenarios)*len(variants))
	for _, v := range variants {
		stats := VariantStats{Variant: v, Title: variantTitle(v), OwnershipTransitions: map[string]int{}}
		for _, s := range scenarios {
			row := runVariant(v, s)
			allRows = append(allRows, row)
			accumulate(&stats, s, row)
		}
		finalizeStats(&stats)
		report.Variants = append(report.Variants, stats)
	}
	report.Rows = allRows
	report.Stress = RunStressBench()
	for _, r := range report.Stress {
		report.StressTotal++
		if r.Pass {
			report.StressPassed++
		}
	}
	return report
}

func variantTitle(v string) string {
	switch v {
	case VariantFullState:
		return "完整状态（MonitorID+PreRect+工作区还原+独立任务栏判定）"
	case VariantRectOnly:
		return "旧版仅矩形，按恢复时当前屏 Clamp（事故版本）"
	case VariantIDNoWorkArea:
		return "有 MonitorID，但只按整屏旧 Clamp（无工作区策略）"
	case VariantNoPreRect:
		return "缺全屏前矩形，以全屏矩形作为还原矩形"
	}
	return v
}

func accumulate(st *VariantStats, s Scenario, row CaseRow) {
	st.Cases++
	if !row.OwnershipOK {
		st.OwnershipErrors++
		key := s.HomeMonitorID + "->" + row.RestoredMonitor
		st.OwnershipTransitions[key]++
	}
	if !row.RectEqualSaved {
		st.RectMismatches++
	}
	if row.WorkAdjusted {
		st.WorkAdjustments++
	}
	if row.TaskbarOccluded {
		st.TaskbarOcclusions++
	}
	st.TaskbarOverlapAreaTotal += row.TaskbarOverlapArea
	if row.TaskbarOverlapArea > st.TaskbarOverlapAreaMax {
		st.TaskbarOverlapAreaMax = row.TaskbarOverlapArea
	}
}

func finalizeStats(st *VariantStats) {
	if st.Cases > 0 {
		st.OwnershipErrorRate = float64(st.OwnershipErrors) / float64(st.Cases)
		st.RectMismatchRate = float64(st.RectMismatches) / float64(st.Cases)
		st.TaskbarOcclusionRate = float64(st.TaskbarOcclusions) / float64(st.Cases)
	}
}

func runVariant(v string, s Scenario) CaseRow {
	layout := NewLayout(s.Layout...)
	row := CaseRow{
		ScenarioID:   s.ID,
		Layout:       s.LayoutName,
		Variant:      v,
		HomeMonitor:  s.HomeMonitorID,
		RestoredRect: s.PreRect,
	}

	switch v {
	case VariantFullState:
		m := newBenchManager(s.Layout)
		m.wins["w"] = &model.Window{
			ID: "w", Title: "case", Visible: true, Z: 0,
			Bounds: s.PreRect, MonitorID: s.HomeMonitorID, WinState: model.WindowStateNormal,
		}
		m.order = []string{"w"}
		if _, err := m.EnterFullscreen("w", s.FSMonitorID, FullscreenExclusive); err != nil {
			panic(err)
		}
		out, err := m.ExitFullscreen("w")
		if err != nil {
			panic(err)
		}
		row.ReferenceMonitor = out.TargetMonitorID
		row.RestoredMonitor = out.TargetMonitorID
		row.RestoredRect = out.Bounds
		row.OwnershipOK = out.OwnershipOK
		row.RectEqualSaved = out.RectRestored
		row.WorkAdjusted = out.AdjustedToWork
		row.PositionError = !out.OwnershipOK
		row.TaskbarOccluded = out.TaskbarOccluded
		row.TaskbarOverlapArea = out.TaskbarOverlapArea
		return row

	case VariantRectOnly:
		current, ok := layout.Get(s.CurrentAfterSwitch)
		if !ok {
			panic("canonical scenario current monitor missing")
		}
		// 与事故版本完全相同的旧算法：Manager 只有“当前屏”一块 screen。
		r := New(current.Bounds).Clamp(s.PreRect)
		ov, occ, area := TaskbarOcclusion(r, current)
		row.ReferenceMonitor = current.ID
		row.RestoredMonitor = current.ID // 旧版认为窗口被夹回了“当前屏”
		row.RestoredRect = r
		row.OwnershipOK = current.ID == s.HomeMonitorID
		row.RectEqualSaved = r == s.PreRect
		row.PositionError = !row.OwnershipOK
		row.TaskbarOccluded = occ
		row.TaskbarOverlapArea = area
		_ = ov
		return row

	case VariantIDNoWorkArea:
		home, ok := layout.Get(s.HomeMonitorID)
		if !ok {
			panic("canonical scenario home monitor missing")
		}
		// 编号对了，但还原仍用旧的整屏 Clamp（无 WorkArea/任务栏概念）。
		r := New(home.Bounds).Clamp(s.PreRect)
		ov, occ, area := TaskbarOcclusion(r, home)
		row.ReferenceMonitor = home.ID
		row.RestoredMonitor = home.ID
		row.RestoredRect = r
		row.OwnershipOK = true
		row.RectEqualSaved = r == s.PreRect
		row.PositionError = false
		row.TaskbarOccluded = occ
		row.TaskbarOverlapArea = area
		_ = ov
		return row

	case VariantNoPreRect:
		// 状态集合里没有 Before.Bounds，只剩 FullscreenBounds（独占全屏=整屏）。
		fsMon, ok := layout.Get(s.FSMonitorID)
		if !ok {
			panic("canonical scenario fs monitor missing")
		}
		r := fsMon.Bounds
		ov, occ, area := TaskbarOcclusion(r, fsMon)
		row.ReferenceMonitor = fsMon.ID
		row.RestoredMonitor = fsMon.ID
		row.RestoredRect = r
		row.OwnershipOK = fsMon.ID == s.HomeMonitorID
		row.RectEqualSaved = false
		row.PositionError = !row.OwnershipOK
		row.TaskbarOccluded = occ
		row.TaskbarOverlapArea = area
		_ = ov
		return row
	}
	panic("unknown variant " + v)
}

// newBenchManager 构造一个带多屏拓扑、空窗口表的管理器（基准引擎在包内，
// 可直接置入未经 Open 夹取的原始保存矩形）。
func newBenchManager(ms []model.Monitor) *Manager {
	m := NewWithLayout(ms...)
	m.wins = map[string]*model.Window{}
	m.order = nil
	return m
}

// WriteJSON 把报告写成 JSON。
func (r *BenchReport) WriteJSON(w io.Writer) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(r)
}

// WriteCSV 把逐变体逐会话的判定行写成 CSV。
func (r *BenchReport) WriteCSV(w io.Writer) error {
	cw := csv.NewWriter(w)
	header := []string{"scenarioId", "layout", "variant", "homeMonitor", "referenceMonitor",
		"restoredMonitor", "rectX", "rectY", "rectW", "rectH",
		"ownershipOk", "rectEqualSaved", "workAdjusted", "positionError",
		"taskbarOccluded", "taskbarOverlapArea"}
	if err := cw.Write(header); err != nil {
		return err
	}
	for _, row := range r.Rows {
		rec := []string{
			strconv.Itoa(row.ScenarioID), row.Layout, row.Variant, row.HomeMonitor,
			row.ReferenceMonitor, row.RestoredMonitor,
			strconv.Itoa(row.RestoredRect.X), strconv.Itoa(row.RestoredRect.Y),
			strconv.Itoa(row.RestoredRect.W), strconv.Itoa(row.RestoredRect.H),
			strconv.FormatBool(row.OwnershipOK), strconv.FormatBool(row.RectEqualSaved),
			strconv.FormatBool(row.WorkAdjusted), strconv.FormatBool(row.PositionError),
			strconv.FormatBool(row.TaskbarOccluded), strconv.Itoa(row.TaskbarOverlapArea),
		}
		if err := cw.Write(rec); err != nil {
			return err
		}
	}
	cw.Flush()
	return cw.Error()
}

// SortedVariantStats 按变体名排序，方便稳定输出。
func (r *BenchReport) SortedVariantStats() []VariantStats {
	out := append([]VariantStats(nil), r.Variants...)
	sort.SliceStable(out, func(i, j int) bool { return out[i].Variant < out[j].Variant })
	return out
}
