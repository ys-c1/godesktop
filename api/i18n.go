package api

import (
	"sync"

	"godesktop/internal/i18n"
)

// 必须触发的刷新点 ID 集合。
//
// 语言切换后，凡是在启动时把文案解析成具体字符串缓存下来的界面面，
// 都必须有且仅有一个刷新点负责重新取词；少注册/少触发任何一个，
// 对应的那一类菜单（或整棵子树）就会停在旧语言。
const (
	// PointMenuBar 主菜单树：递归重解析顶层菜单与所有层级子菜单。
	PointMenuBar = "menu.main"
	// PointWindowTitle 窗口标题：每个带 TitleKey 的窗口标题重新取一次。
	PointWindowTitle = "window.title"
	// PointWindowMenu 窗口级菜单/右键菜单：按窗口重建各自的菜单树。
	PointWindowMenu = "window.menu"
	// PointTray 托盘菜单：托盘项按 Key 重新取 Label。
	PointTray = "menu.tray"
)

// RefreshPoint 是一个语言刷新点：切换语言时由协调器按序触发。
//
// Run 返回本次重解析的文案节点/条目数（取证与报告用）。
type RefreshPoint struct {
	ID       string
	Category string
	Run      func(lang i18n.Lang, loc *i18n.Manager) int
}

// PointReport 记录单个刷新点一次触发的结果。
type PointReport struct {
	ID       string `json:"id"`
	Category string `json:"category"`
	Affected int    `json:"affected"`
}

// SwitchReport 记录一次语言切换的完整刷新轨迹。
type SwitchReport struct {
	From        string        `json:"from"`
	To          string        `json:"to"`
	PackFetches []i18n.Lang   `json:"packFetches"` // 本次切换新拉取的语言包
	Points      []PointReport `json:"points"`
}

// LangSwitcher 是语言切换刷新点协调器：
// 先让资源管理器切到目标语言（按需拉目标分包），再依次触发全部刷新点。
type LangSwitcher struct {
	lang   *i18n.Manager
	mu     sync.Mutex
	points []RefreshPoint
	log    []SwitchReport
}

// NewLangSwitcher 建协调器并挂上初始刷新点。
func NewLangSwitcher(lang *i18n.Manager, points ...RefreshPoint) *LangSwitcher {
	return &LangSwitcher{lang: lang, points: append([]RefreshPoint(nil), points...)}
}

// Add 追加一个刷新点（如托盘在 App 建好后挂入）。
func (s *LangSwitcher) Add(p RefreshPoint) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.points = append(s.points, p)
}

// Points 返回当前注册的刷新点副本（顺序即触发顺序）。
func (s *LangSwitcher) Points() []RefreshPoint {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]RefreshPoint(nil), s.points...)
}

// Reports 返回历史切换报告副本。
func (s *LangSwitcher) Reports() []SwitchReport {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]SwitchReport(nil), s.log...)
}

// Switch 执行一次语言切换：拉目标分包 → 切当前语言 → 全量触发刷新点。
func (s *LangSwitcher) Switch(to i18n.Lang) (SwitchReport, error) {
	before := append([]i18n.Lang(nil), s.lang.Store().FetchLog()...)
	from := s.lang.Lang()
	if err := s.lang.Switch(to); err != nil {
		return SwitchReport{From: string(from), To: string(to)}, err
	}
	after := s.lang.Store().FetchLog()
	fetched := after[len(before):]

	s.mu.Lock()
	points := append([]RefreshPoint(nil), s.points...)
	s.mu.Unlock()

	rep := SwitchReport{
		From:        string(from),
		To:          string(to),
		PackFetches: append([]i18n.Lang(nil), fetched...),
	}
	for _, p := range points {
		affected := 0
		if p.Run != nil {
			affected = p.Run(to, s.lang)
		}
		rep.Points = append(rep.Points, PointReport{ID: p.ID, Category: p.Category, Affected: affected})
	}

	s.mu.Lock()
	s.log = append(s.log, rep)
	s.mu.Unlock()
	return rep, nil
}

// SwitchLanguage 是 App 的对外切换入口：进程内完成，不重启进程。
func (a *App) SwitchLanguage(lang Lang) (SwitchReport, error) {
	return a.Switcher.Switch(lang)
}

// AffectedWindows 返回语言相关、需要重建的窗口 ID（按 Z 序）：
// 带 TitleKey 或登记了窗口菜单的窗口才算受影响；纯字面标题窗口跳过。
func (a *App) AffectedWindows() []string {
	var ids []string
	for _, w := range a.Windows.Snapshot() {
		if w.TitleKey != "" || a.winMenus[w.ID] != nil {
			ids = append(ids, w.ID)
		}
	}
	return ids
}

// RebuildWindow 在进程内重建单个窗口的语言面：
// 标题按 TitleKey 重新取词 + 该窗口自有菜单树递归重解析，并累计重建次数。
// 不销毁窗口、不动窗口栈、不重新拉包（包已在进程内）。
func (a *App) RebuildWindow(id string) (int, error) {
	w, err := a.Windows.Get(id)
	if err != nil {
		return 0, err
	}
	affected := 0
	if w.TitleKey != "" {
		if err := a.Windows.SetTitle(id, a.Lang.T(w.TitleKey)); err != nil {
			return affected, err
		}
		affected++
	}
	if t := a.winMenus[id]; t != nil {
		affected += t.Refresh(a.Lang.T)
	}
	a.winRebuild[id]++
	return affected, nil
}

// RebuildAffected 逐个重建所有受影响窗口，返回被重建的窗口 ID。
// 这就是“进程内只需重建受影响窗口”的粒度：一次切语言只触碰这些窗口。
func (a *App) RebuildAffected() []string {
	ids := a.AffectedWindows()
	for _, id := range ids {
		_, _ = a.RebuildWindow(id)
	}
	return ids
}

// CanonicalPointIDs 返回标准刷新点 ID 的有序集合（报告与遗漏矩阵共用）。
func CanonicalPointIDs() []string {
	return []string{PointMenuBar, PointWindowTitle, PointWindowMenu, PointTray}
}
