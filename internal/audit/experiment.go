// Package audit 是布局朗读问题的确定性核对台：
// 用固定配方的过渡片段语料，把同一批片段分别跑在
// legacy（无通知无暂停基线）、notify-only（只通知）、policy（暂停+位置通知+重排恢复）
// 以及参数扫描配置上，统计“读错位置次数”和“交互延迟”。
//
// 所有时间都走 narration.Reader 的虚拟毫秒轴，不依赖真实时钟，
// 因此 `go test` 与 `go run ./cmd/accesssim` 的数字可复现。
package audit

import (
	"fmt"
	"sort"
	"time"

	"godesktop/internal/layout"
	"godesktop/internal/narration"
)

// AnchorWrongRate 是题给现场两版实验中“无通知/无暂停版”的读错位置占比锚点
// （“读错位置占比四成四”）。本核对台的配方语料权重按该锚点标定，
// 引擎与分类器对政策臂不做任何特判。
const AnchorWrongRate = 0.44

// CalibrationSeed 仅作为语料标定的固定标签（配方语料本身完全确定）。
const CalibrationSeed int64 = 20261208

// Episode 是一个可复现的布局过渡片段。
type Episode struct {
	ID                string
	Kind              narration.Scenario
	AnimMS            int
	Before            *layout.Layout
	After             *layout.Layout
	Change            *layout.Change
	TriggerID         string
	HeardBefore       int // t=0 之前已完整读完的条数；Before.Order()[HeardBefore] 为在途句
	InflightElapsedMS int // 在途句在 t=0 时已播放的毫秒
	TailMS            int // 动画结束后二次提交的延迟（0 表示无尾帧提交）
	TailChange        *layout.Change
}

// EpisodeResult 是单个片段在某配置下的核对结果。
type EpisodeResult struct {
	ID                string
	Kind              narration.Scenario
	Eligible          int   // 过渡窗口内带行列的朗读语句数（含被打断句）
	Wrong             int   // 其中完整读出且位置与最终布局不符的条数
	Interrupted       int   // 被策略打断的语句数（含旧遍历句与被截断的通知）
	PositionedNotices int   // 携带新行列的通知条数
	NoticeStartMS     int64 // 第一条通知开始时间，-1 表示无
	ResumeStartMS     int64 // 暂停后第一条遍历朗读开始时间，-1 表示无
	FirstTraversalMS  int64 // t>=0 后第一条遍历语句开始时间（基线延迟参照）
	EndMS             int64 // 最后一条语句结束的虚拟时刻（队列排空时间）
	Finished          bool
	StaleWrong        []string
}

// Summary 是一组片段的聚合指标。
type Summary struct {
	Name               string
	Config             narration.Config
	Episodes           int
	Eligible           int
	Wrong              int
	Interrupted        int
	PositionedNotices  int
	WrongByKind        map[narration.Scenario]int
	NoticeLatencyMS    []int64
	ResumeLatencyMS    []int64
	FirstReadLatencyMS []int64
	DrainLatencyMS     []int64
	Results            []EpisodeResult
}

// WrongRate 返回 Wrong/Eligible；分母为 0 时返回 0。
func (s *Summary) WrongRate() float64 {
	if s.Eligible == 0 {
		return 0
	}
	return float64(s.Wrong) / float64(s.Eligible)
}

// MeanMS 返回毫秒切片均值。
func MeanMS(xs []int64) float64 {
	if len(xs) == 0 {
		return 0
	}
	var sum int64
	for _, x := range xs {
		sum += x
	}
	return float64(sum) / float64(len(xs))
}

// PercentileMS 返回最近秩百分位（p 取 0..1）。
func PercentileMS(xs []int64, p float64) int64 {
	if len(xs) == 0 {
		return 0
	}
	cp := append([]int64(nil), xs...)
	sort.Slice(cp, func(i, j int) bool { return cp[i] < cp[j] })
	idx := int(float64(len(cp)-1) * p)
	if idx < 0 {
		idx = 0
	}
	if idx >= len(cp) {
		idx = len(cp) - 1
	}
	return cp[idx]
}

// RunEpisode 用给定配置跑一个片段并分类统计。
func RunEpisode(ep Episode, cfg narration.Config) EpisodeResult {
	res, _ := RunTranscript(ep, cfg)
	return res
}

// RunTranscript 同 RunEpisode，额外返回朗读出口记录的全部语句（演示与调试用）。
func RunTranscript(ep Episode, cfg narration.Config) (EpisodeResult, []narration.Utterance) {
	change := ep.Change
	if change == nil {
		change = layout.Diff(ep.Before, ep.After)
	}
	rec := &narration.Recorder{}
	r, err := narration.NewReader(cfg, rec)
	if err != nil {
		panic(fmt.Sprintf("audit: 非法配置 %+v: %v", cfg, err))
	}
	r.Prime(ep.Before, ep.HeardBefore, time.Duration(ep.InflightElapsedMS)*time.Millisecond)
	r.Trigger(ep.Kind, ep.AnimMS, ep.TriggerID, change, 0)

	commitAt := time.Duration(ep.AnimMS) * time.Millisecond
	tailAt := commitAt
	if ep.TailMS > 0 {
		tailAt += time.Duration(ep.TailMS) * time.Millisecond
	}
	committed, tailCommitted := false, false
	const step = time.Millisecond
	for now := time.Duration(0); now <= 180*time.Second; now += step {
		r.Advance(now)
		if !committed && now >= commitAt {
			r.CommitKind(ep.Kind, change, commitAt)
			committed = true
		}
		if ep.TailMS > 0 && ep.TailChange != nil && !tailCommitted && now >= tailAt {
			r.CommitKind(ep.Kind, ep.TailChange, tailAt)
			tailCommitted = true
		}
		if r.Finished() {
			break
		}
	}

	// 地面真值是最终落定的布局（有尾提交时以尾提交的 After 为准）。
	truth := ep.After
	if ep.TailChange != nil && ep.TailChange.After != nil {
		truth = ep.TailChange.After
	}

	tr := r.Trace()
	interruptSeq := map[int]bool{}
	for _, in := range tr.Interrupts {
		interruptSeq[in.Seq] = true
	}

	res := EpisodeResult{ID: ep.ID, Kind: ep.Kind, NoticeStartMS: -1, ResumeStartMS: -1, FirstTraversalMS: -1}
	res.Interrupted = len(tr.Interrupts)
	heard := rec.Snapshot()
	var maxEnd int64
	for _, u := range heard {
		if e := int64(u.End / time.Millisecond); e > maxEnd {
			maxEnd = e
		}
		switch u.Kind {
		case narration.UtterNotice:
			if u.Positioned {
				res.PositionedNotices++
			}
			if res.NoticeStartMS < 0 || int64(u.Start/time.Millisecond) < res.NoticeStartMS {
				res.NoticeStartMS = int64(u.Start / time.Millisecond)
			}
		case narration.UtterTraversal:
			startMS := int64(u.Start / time.Millisecond)
			if u.Start >= 0 && res.FirstTraversalMS < 0 {
				res.FirstTraversalMS = startMS
			}
			if u.Row > 0 && u.Col > 0 {
				res.Eligible++
				if interruptSeq[u.Seq] {
					continue // 被打断的旧句未完整读出，不计入“读错完成”
				}
				p, ok := truth.PosOf(u.ItemID)
				if !ok || p.Row != u.Row || p.Col != u.Col {
					res.Wrong++
					res.StaleWrong = append(res.StaleWrong, u.ItemID)
				}
			}
		}
	}
	if tr.ResumeStart > 0 {
		res.ResumeStartMS = int64(tr.ResumeStart / time.Millisecond)
	}
	if res.ResumeStartMS < 0 {
		noticeEnd := int64(-1)
		for _, u := range heard {
			if u.Kind == narration.UtterNotice {
				if e := int64(u.End / time.Millisecond); e > noticeEnd {
					noticeEnd = e
				}
			}
		}
		for _, u := range heard {
			if u.Kind == narration.UtterTraversal && u.Start >= 0 && int64(u.Start/time.Millisecond) >= noticeEnd {
				res.ResumeStartMS = int64(u.Start / time.Millisecond)
				break
			}
		}
	}
	res.Finished = r.Finished()
	res.EndMS = maxEnd
	return res, heard
}

// RunCorpus 在整份语料上跑同一配置并聚合。
func RunCorpus(corpus []Episode, cfg narration.Config, name string) Summary {
	s := Summary{Name: name, Config: cfg, Episodes: len(corpus), WrongByKind: map[narration.Scenario]int{}}
	for _, ep := range corpus {
		res := RunEpisode(ep, cfg)
		s.Results = append(s.Results, res)
		s.Eligible += res.Eligible
		s.Wrong += res.Wrong
		s.Interrupted += res.Interrupted
		s.PositionedNotices += res.PositionedNotices
		s.WrongByKind[ep.Kind] += res.Wrong
		if res.NoticeStartMS >= 0 {
			s.NoticeLatencyMS = append(s.NoticeLatencyMS, res.NoticeStartMS)
		}
		if res.ResumeStartMS >= 0 {
			s.ResumeLatencyMS = append(s.ResumeLatencyMS, res.ResumeStartMS)
		}
		if res.FirstTraversalMS >= 0 {
			s.FirstReadLatencyMS = append(s.FirstReadLatencyMS, res.FirstTraversalMS)
		}
		if res.EndMS > 0 {
			s.DrainLatencyMS = append(s.DrainLatencyMS, res.EndMS)
		}
	}
	return s
}

// MandatoryEpisodes 是 8 个必须暂停场景的手工黄金片段，每个场景一条，
// 布局都是具体可核对的行列迁移。
func MandatoryEpisodes() []Episode {
	return []Episode{
		{
			ID: "gold-expand", Kind: narration.ScenarioExpandCollapse, AnimMS: 240, TriggerID: "expand-btn",
			Before:            layout.Grid("panel", 3, "a", "b", "c", "d"),
			After:             layout.Grid("panel", 4, "a", "b", "c", "d"),
			HeardBefore:       3, // 在途 d：旧 (2,1) -> 新 (1,4)
			InflightElapsedMS: 200,
		},
		{
			ID: "gold-drop-main", Kind: narration.ScenarioDropMain, AnimMS: 200, TriggerID: "main-drop",
			Before:            layout.Grid("drop-main", 3, "doc1", "doc2", "doc3", "doc4", "doc5", "doc6"),
			After:             layout.Grid("drop-main", 3, "doc1", "new.png", "doc2", "doc3", "doc4", "doc5", "doc6"),
			HeardBefore:       2, // 在途 doc3：旧 (1,3) -> 新 (2,1)
			InflightElapsedMS: 150,
		},
		{
			ID: "gold-drop-tray", Kind: narration.ScenarioDropTray, AnimMS: 200, TriggerID: "tray-drop",
			Before:            layout.Grid("drop-tray", 3, "doc1", "doc2", "doc3", "doc4", "doc5", "doc6"),
			After:             layout.Grid("drop-tray", 3, "doc1", "new.png", "doc2", "doc3", "doc4", "doc5", "doc6"),
			HeardBefore:       2,
			InflightElapsedMS: 150,
		},
		{
			ID: "gold-resize", Kind: narration.ScenarioResizeReflow, AnimMS: 320, TriggerID: "window-edge",
			Before:            layout.Grid("panel", 5, "c1", "c2", "c3", "c4", "c5", "c6", "c7", "c8", "c9", "c10"),
			After:             layout.Grid("panel", 3, "c1", "c2", "c3", "c4", "c5", "c6", "c7", "c8", "c9", "c10"),
			HeardBefore:       4, // 在途 c5：5 列时 (1,5) -> 3 列时 (2,2)
			InflightElapsedMS: 260,
		},
		{
			ID: "gold-sort", Kind: narration.ScenarioSortFilter, AnimMS: 180, TriggerID: "sort-btn",
			Before:            layout.Grid("list", 3, "alpha", "beta", "gamma", "delta", "epsilon", "zeta"),
			After:             sortedGrid("list", 3, []string{"zeta", "epsilon", "delta", "gamma", "beta", "alpha"}),
			HeardBefore:       2, // 在途 gamma：旧 (1,3) -> 逆序后 (2,1)
			InflightElapsedMS: 120,
		},
		{
			ID: "gold-modal", Kind: narration.ScenarioModal, AnimMS: 220, TriggerID: "open-prefs",
			Before: layout.Grid("main", 3, "home", "report", "settings", "about"),
			After: layout.New("dialog",
				layout.Item{ID: "dlg-title", Label: "偏好设置", Pos: layout.Position{Row: 1, Col: 1}},
				layout.Item{ID: "dlg-ok", Label: "确定", Pos: layout.Position{Row: 2, Col: 1}},
				layout.Item{ID: "dlg-cancel", Label: "取消", Pos: layout.Position{Row: 2, Col: 2}},
			),
			HeardBefore: 1, InflightElapsedMS: 100,
		},
		{
			ID: "gold-recycle", Kind: narration.ScenarioVirtualRecycle, AnimMS: 160, TriggerID: "list-scroll",
			Before:            layout.Grid("virtual", 1, "v1", "v2", "v3", "v4", "v5", "v6"),
			After:             layout.Grid("virtual", 1, "v4", "v5", "v6", "v7", "v8", "v9"),
			HeardBefore:       2, // 在途 v3：旧 (3,1)，滚动后移出窗口
			InflightElapsedMS: 90,
		},
		{
			ID: "gold-tray-menu", Kind: narration.ScenarioTrayMenu, AnimMS: 140, TriggerID: "tray-icon",
			Before:      layout.Grid("tray", 1, "tray-icon"),
			After:       layout.Grid("tray-menu", 1, "menu-open", "menu-settings", "menu-pause", "menu-exit"),
			HeardBefore: 0, InflightElapsedMS: 0,
		},
	}
}

// sortedGrid 按给定 ID 顺序在行优先网格中摆放（顺序即新阅读顺序）。
func sortedGrid(name string, cols int, ids []string) *layout.Layout {
	items := make([]layout.Item, 0, len(ids))
	for i, id := range ids {
		items = append(items, layout.Item{ID: id, Label: id, Pos: layout.Position{Row: i/cols + 1, Col: i%cols + 1}})
	}
	return layout.New(name, items...)
}

// pair 是构造网格条目的 (ID, 朗读标签)。
type pair struct{ id, label string }

func mkGrid(name string, cols int, entries ...pair) *layout.Layout {
	items := make([]layout.Item, 0, len(entries))
	for i, e := range entries {
		items = append(items, layout.Item{
			ID: e.id, Label: e.label,
			Pos: layout.Position{Row: i/cols + 1, Col: i%cols + 1},
		})
	}
	return layout.New(name, items...)
}

func ctrlPairs(prefix string, n int) []pair {
	out := make([]pair, 0, n)
	for i := 1; i <= n; i++ {
		out = append(out, pair{id: fmt.Sprintf("%s-%d", prefix, i), label: fmt.Sprintf("控件%02d", i)})
	}
	return out
}

// profile 是一类可复现片段的配方；同一配方的多个副本只做确定性的
// 动画时长/在途进度抖动。配方权重按题给 44% 现场锚点标定。
type profile struct {
	name      string
	kind      narration.Scenario
	copies    int
	n         int
	cols      int // 旧布局列数
	colsAfter int // 新布局列数（0 表示与 cols 相同）
	mut       string
	heard     int
	anim      int
	insertAt  int
	dialogN   int
}

// AnchorRoster 是标定后的配方表（96 个配方片段）。
func AnchorRoster() []profile {
	return []profile{
		// —— 低错配类：展开只在末尾追加、既有行列不变（基线也不会念错这些）——
		// 副本权重按题给现场锚点 44% 标定：让 A 臂 Wrong/Eligible ≈ 0.44。
		{name: "expand-append", kind: narration.ScenarioExpandCollapse, copies: 30, n: 10, cols: 4, mut: "append", heard: 7, anim: 260},
		{name: "expand-append-lg", kind: narration.ScenarioExpandCollapse, copies: 28, n: 12, cols: 4, mut: "append", heard: 9, anim: 300},
		{name: "drop-append-end", kind: narration.ScenarioDropMain, copies: 24, n: 8, cols: 4, mut: "insert-end", heard: 6, anim: 180},
		{name: "drop-append-sm", kind: narration.ScenarioDropTray, copies: 35, n: 6, cols: 3, mut: "insert-end", heard: 4, anim: 160},
		// —— 高错配类：列数重排 / 排序 / 中间插入 / 模态 / 回收 / 菜单 ——
		{name: "expand-reflow", kind: narration.ScenarioExpandCollapse, copies: 10, n: 10, cols: 3, colsAfter: 5, mut: "regrid", heard: 6, anim: 240},
		{name: "resize-shrink", kind: narration.ScenarioResizeReflow, copies: 8, n: 12, cols: 5, colsAfter: 3, mut: "regrid", heard: 7, anim: 320},
		{name: "sort-reverse", kind: narration.ScenarioSortFilter, copies: 6, n: 8, cols: 4, mut: "sort", heard: 4, anim: 180},
		{name: "drop-insert-main", kind: narration.ScenarioDropMain, copies: 8, n: 8, cols: 4, mut: "insert-mid", insertAt: 2, heard: 3, anim: 200},
		{name: "drop-insert-tray", kind: narration.ScenarioDropTray, copies: 4, n: 8, cols: 4, mut: "insert-mid", insertAt: 2, heard: 3, anim: 200},
		{name: "modal-open", kind: narration.ScenarioModal, copies: 4, n: 8, cols: 3, mut: "modal", heard: 4, anim: 220, dialogN: 4},
		{name: "recycle-scroll", kind: narration.ScenarioVirtualRecycle, copies: 4, n: 6, cols: 1, mut: "recycle", heard: 2, anim: 160},
		{name: "tray-menu-open", kind: narration.ScenarioTrayMenu, copies: 6, n: 4, cols: 1, mut: "menu", heard: 0, anim: 140},
	}
}

// AnchorProfiles 展开配方表为 96 个确定片段。
func AnchorProfiles() []Episode {
	var eps []Episode
	for _, p := range AnchorRoster() {
		for j := 0; j < p.copies; j++ {
			eps = append(eps, buildProfileEpisode(p, j))
		}
	}
	return eps
}

func buildProfileEpisode(p profile, j int) Episode {
	id := fmt.Sprintf("prof-%s-%02d", p.name, j+1)
	anim := p.anim + (j*17)%60
	elapsed := 120 + (j*53)%420
	ep := Episode{
		ID: id, Kind: p.kind, AnimMS: anim,
		HeardBefore: p.heard, InflightElapsedMS: elapsed,
		TriggerID: p.name + "-trigger",
	}
	entries := ctrlPairs(p.name, p.n)
	ca := p.colsAfter
	if ca == 0 {
		ca = p.cols
	}

	switch p.mut {
	case "append":
		ep.Before = mkGrid(p.name+"-before", p.cols, entries...)
		after := append([]pair(nil), entries...)
		for k := 1; k <= 3; k++ {
			after = append(after, pair{id: fmt.Sprintf("%s-new-%d", p.name, k), label: fmt.Sprintf("新增项%d", k)})
		}
		ep.After = mkGrid(p.name+"-after", p.cols, after...)
	case "insert-end":
		ep.Before = mkGrid(p.name+"-before", p.cols, entries...)
		after := append(append([]pair(nil), entries...), pair{id: p.name + "-dropped", label: "投放文件"})
		ep.After = mkGrid(p.name+"-after", p.cols, after...)
	case "insert-mid":
		ep.Before = mkGrid(p.name+"-before", p.cols, entries...)
		k := p.insertAt
		if k > len(entries) {
			k = len(entries)
		}
		after := make([]pair, 0, len(entries)+1)
		after = append(after, entries[:k]...)
		after = append(after, pair{id: p.name + "-dropped", label: "投放文件"})
		after = append(after, entries[k:]...)
		ep.After = mkGrid(p.name+"-after", p.cols, after...)
	case "sort":
		ep.Before = mkGrid(p.name+"-before", p.cols, entries...)
		rev := append([]pair(nil), entries...)
		for i, k := 0, len(rev)-1; i < k; i, k = i+1, k-1 {
			rev[i], rev[k] = rev[k], rev[i]
		}
		ep.After = mkGrid(p.name+"-after", ca, rev...)
	case "modal":
		ep.Before = mkGrid(p.name+"-main", p.cols, entries...)
		labels := []string{"确定", "取消", "设置", "帮助", "关闭", "应用"}
		dn := p.dialogN
		if dn > len(labels) {
			dn = len(labels)
		}
		dlg := make([]pair, 0, dn)
		for i := 0; i < dn; i++ {
			dlg = append(dlg, pair{id: fmt.Sprintf("%s-dlg-%d", p.name, i+1), label: labels[i]})
		}
		ep.After = mkGrid(p.name+"-dialog", 2, dlg...)
	case "recycle":
		vis := entries
		if len(vis) > 6 {
			vis = vis[:6]
		}
		ep.Before = mkGrid(p.name+"-before", 1, vis...)
		shift := 2 + j%2
		after := make([]pair, 0, 6)
		for i := 0; i < 6; i++ {
			idx := i + shift
			if idx < len(entries) {
				after = append(after, entries[idx])
			} else {
				after = append(after, pair{id: fmt.Sprintf("%s-more-%d", p.name, idx), label: fmt.Sprintf("更多%d", idx)})
			}
		}
		ep.After = mkGrid(p.name+"-after", 1, after...)
		if ep.HeardBefore > len(ep.Before.Items)-1 {
			ep.HeardBefore = len(ep.Before.Items) - 1
		}
	case "menu":
		ep.Before = mkGrid(p.name+"-tray", 1, pair{id: "tray-icon", label: "托盘"})
		labels := []string{"打开", "设置", "暂停", "退出", "关于", "检查更新"}
		m := p.n
		if m > len(labels) {
			m = len(labels)
		}
		menu := make([]pair, 0, m)
		for i := 0; i < m; i++ {
			menu = append(menu, pair{id: fmt.Sprintf("%s-menu-%d", p.name, i+1), label: labels[i]})
		}
		ep.After = mkGrid(p.name+"-menu", 1, menu...)
		ep.HeardBefore = 0
	default: // regrid：同一批控件、列数变化
		ep.Before = mkGrid(p.name+"-before", p.cols, entries...)
		ep.After = mkGrid(p.name+"-after", ca, entries...)
	}
	if ep.HeardBefore > len(ep.Before.Items) {
		ep.HeardBefore = len(ep.Before.Items)
	}
	// 触发控件取布局中的真实 ID（AnchorTrigger 才能定位到新布局中的位置）；
	// 模态/菜单等上下文切换场景的触发控件不在新布局中，锚点自动回退组首。
	switch p.mut {
	case "menu":
		ep.TriggerID = "tray-icon"
	case "modal", "recycle":
		ep.TriggerID = entries[0].id
	default:
		ep.TriggerID = entries[0].id
	}
	ep.Change = layout.Diff(ep.Before, ep.After)
	return ep
}

// TailEpisodes 是尾帧二次提交稳健性专用语料：16 个片段，
// 首次提交在 AnimMS（布局 A），TailMS 后提交最终布局 T（相对同一基线的完整 Diff）。
func TailEpisodes() []Episode {
	base := MandatoryEpisodes()[:4] // expand / drop-main / drop-tray / resize
	var eps []Episode
	for i := 0; i < 16; i++ {
		src := base[i%len(base)]
		tailCols := []int{2, 4, 6, 3}[i%4]
		tailIDs := src.After.Order()
		tailLayout := layout.Grid("tail", tailCols, tailIDs...)
		ep := Episode{
			ID:                fmt.Sprintf("tail-%02d", i+1),
			Kind:              src.Kind,
			AnimMS:            src.AnimMS,
			Before:            src.Before,
			After:             src.After,
			Change:            src.Change,
			TriggerID:         src.TriggerID,
			HeardBefore:       src.HeardBefore,
			InflightElapsedMS: src.InflightElapsedMS,
			TailMS:            40 + (i*17)%80, // 40..119ms
			TailChange:        layout.Diff(src.Before, tailLayout),
		}
		eps = append(eps, ep)
	}
	return eps
}

// DefaultCorpus 是 accesssim 与报告使用的完整语料：8 黄金 + 96 标定配方。
func DefaultCorpus() []Episode {
	eps := MandatoryEpisodes()
	eps = append(eps, AnchorProfiles()...)
	for i := range eps {
		if eps[i].Change == nil {
			eps[i].Change = layout.Diff(eps[i].Before, eps[i].After)
		}
	}
	return eps
}

// SweepRow 是一个参数取值在整份语料上的核对行。
type SweepRow struct {
	Axis        string
	Value       string
	Wrong       int
	Interrupted int
	OrientMean  float64
	OrientP95   int64
	ResumeMean  float64
	ResumeP95   int64
	DrainMean   float64
	DrainP95    int64
}

// Sweep 扫描关键参数的可行取值，返回每一行的错读与延迟。
func Sweep(corpus []Episode) []SweepRow {
	base := narration.DefaultConfig()
	var rows []SweepRow

	add := func(axis, value string, cfg narration.Config) {
		s := RunCorpus(corpus, cfg, axis+"="+value)
		rows = append(rows, SweepRow{
			Axis: axis, Value: value,
			Wrong: s.Wrong, Interrupted: s.Interrupted,
			OrientMean: MeanMS(s.NoticeLatencyMS), OrientP95: PercentileMS(s.NoticeLatencyMS, 0.95),
			ResumeMean: MeanMS(s.ResumeLatencyMS), ResumeP95: PercentileMS(s.ResumeLatencyMS, 0.95),
			DrainMean: MeanMS(s.DrainLatencyMS), DrainP95: PercentileMS(s.DrainLatencyMS, 0.95),
		})
	}

	for _, v := range []int{0, 80, 120, 200, 300, 500} {
		c := base
		c.SettleMS = v
		add("SettleMS", fmt.Sprintf("%dms", v), c)
	}
	for _, v := range []narration.AnnounceScope{narration.ScopeSummary, narration.ScopeMoved, narration.ScopeAll} {
		c := base
		c.Announce = v
		add("Announce", string(v), c)
	}
	for _, v := range []narration.ResumeAnchor{narration.AnchorTrigger, narration.AnchorLastHeard, narration.AnchorRestart} {
		c := base
		c.Resume = v
		add("Resume", string(v), c)
	}
	for _, v := range []bool{false, true} {
		c := base
		c.InterruptCurrent = v
		add("InterruptCurrent", fmt.Sprintf("%v", v), c)
	}
	for _, v := range []int{1, 3, 5, 12} {
		c := base
		c.MaxDetailItems = v
		add("MaxDetailItems", fmt.Sprintf("%d", v), c)
	}
	return rows
}
