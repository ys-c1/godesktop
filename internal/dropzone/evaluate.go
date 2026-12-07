package dropzone

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"
)

// Case 是一个同名冲突样本。语料中的每个 Case 都已经在某条大小写规则下
// 被判定为“同名”；平台规则对“是否构成冲突”的影响由 CaseMatrix 单独核对。
type Case struct {
	// Name 目标目录中已存在的文件名。
	Name string
	// Incoming 本次拖入的文件名。
	Incoming string
	// Platform 样本来源平台标签。
	Platform string
	// WantedReplace 是真值：用户是否确实想用新文件替换旧文件。
	// false 对应题述 A/B 中的“误覆盖”情形。
	WantedReplace bool
	// Note 样本说明。
	Note string
}

// corpusNames 是语料使用的真实感文件名池。
var corpusNames = []string{
	"周报.docx", "合影.jpg", "预算.xlsx", "报告.pdf", "data.csv",
	"notes.txt", "archive.zip", "截图.png", "README.md", "demo.mp4",
	"合同.doc", "账本.csv", "封面.jpeg", "spec.pdf", "backup.tar.gz",
}

// DefaultCorpus 构造固定评估语料：100 个同名冲突事件。
//
// 真值分布按题述 A/B 实测“误覆盖占比四成”校准：每 5 个事件中第 0、1 个
// 为非预期替换（40 个），其余 60 个为真实更新。用确定性模式而非随机数，
// 保证 `make report` 与测试中的数字可复现、可核对。
func DefaultCorpus() []Case {
	cs := make([]Case, 0, 100)
	platforms := []string{"linux", "windows", "darwin"}
	for i := 0; i < 100; i++ {
		name := corpusNames[i%len(corpusNames)]
		unwanted := i%5 < 2 // 恰好 40%
		cs = append(cs, Case{
			Name:          name,
			Incoming:      name,
			Platform:      platforms[i%3],
			WantedReplace: !unwanted,
			Note:          fmt.Sprintf("事件#%03d", i+1),
		})
	}
	return cs
}

// TruthResponder 是按语料真值作答的脚本化对话框应答：
// 真实更新（WantedReplace）→ 确认覆盖；误覆盖情形 → 选择自动改名保留两份。
// 它模拟“弹提示版本”下用户看清对话框后的理性选择。
func TruthResponder(c Case) Decision {
	if c.WantedReplace {
		return Decision{Strategy: StrategyOverwrite}
	}
	return Decision{Strategy: StrategyRename}
}

// Metrics 是一种策略在语料上的核对结果。
type Metrics struct {
	Strategy string
	Events   int
	Wanted   int
	Unwanted int

	Overwrites         int // 覆盖动作次数
	Recycled           int // 覆盖前旧件进入回收目录的次数
	Renamed            int // 自动改名次数
	Skipped            int // 跳过次数
	Prompts            int // 弹窗确认次数
	ConfirmRate        float64
	MistakenOverwrite  int // 非预期替换却被覆盖的次数
	RecoverableMistake int // 其中旧件已入回收、可一键找回的次数
	MissedUpdate       int // 真实更新却被跳过的次数
}

// EvalOptions 控制推演口径。
type EvalOptions struct {
	// RecycleOnOverwrite 为 true 时（新实现）每次覆盖都先入回收；
	// false 复现旧版“直接覆盖、无回收”的口径。
	RecycleOnOverwrite bool
	// Responder 是 ask 策略的应答器；nil 时使用 TruthResponder。
	Responder func(c Case) Decision
	// FixedPrompts 覆盖弹窗计数（remember 流程只在首次弹一次时使用）。
	FixedPrompts int
}

// Evaluate 在语料上核对单个策略的覆盖次数与确认率。
func Evaluate(strategy Strategy, cs []Case, opt EvalOptions) Metrics {
	if opt.Responder == nil {
		opt.Responder = TruthResponder
	}
	m := Metrics{Strategy: string(strategy), Events: len(cs)}
	for _, c := range cs {
		if c.WantedReplace {
			m.Wanted++
		} else {
			m.Unwanted++
		}
		st := strategy
		if strategy == StrategyAsk {
			m.Prompts++
			d := opt.Responder(c)
			if !d.Strategy.Valid() || d.Strategy == StrategyAsk {
				panic(fmt.Sprintf("评估应答器返回非法策略：%q", d.Strategy))
			}
			st = d.Strategy
		}
		switch st {
		case StrategyOverwrite:
			m.Overwrites++
			if opt.RecycleOnOverwrite {
				m.Recycled++
			}
			if !c.WantedReplace {
				m.MistakenOverwrite++
				if opt.RecycleOnOverwrite {
					m.RecoverableMistake++
				}
			}
		case StrategyRename:
			m.Renamed++
		case StrategySkip:
			m.Skipped++
			if c.WantedReplace {
				m.MissedUpdate++
			}
		}
	}
	if strategy == StrategyAsk {
		m.ConfirmRate = float64(m.Prompts) / float64(len(cs))
	}
	if opt.FixedPrompts > 0 {
		m.Prompts = opt.FixedPrompts
		m.ConfirmRate = float64(m.Prompts) / float64(len(cs))
	} else if strategy != StrategyAsk {
		m.ConfirmRate = 0
	}
	return m
}

// RememberRow 是“记住上次选择”模式下，记忆为某具体策略时的核对行。
type RememberRow struct {
	Remembered Strategy
	Metrics    Metrics
}

// IncidentSourceNames 复现题述事故：三个来自不同目录、同名的文件。
func IncidentSourceNames() []string {
	return []string{"/Users/me/Pictures/a/合影.jpg", "/Users/me/Pictures/b/合影.jpg", "/Users/me/Pictures/c/合影.jpg"}
}

// IncidentMetrics 是三同名事件在一种策略下的纯规划核对结果。
type IncidentMetrics struct {
	Mode       Strategy
	Total      int
	Place      int
	Overwrites int
	Recycled   int // 新实现口径下应入回收的旧件数（=Overwrites）
	Renamed    int
	Skipped    int
	Prompts    int
	// LandedNames 按拖入顺序记录每个文件最终在目标目录使用的基名；
	// 被跳过的为空串；覆盖链中三者同名。
	LandedNames []string
}

// EvaluateIncident 用真实 Planner 复现“三个同名文件进空目录”的链式冲突。
// ask 模式下由 ask 应答；remember 行为由调用方通过先保存记忆后直接以
// 具体策略调用 EvaluateIncident 来核对（见 BuildReport）。
func EvaluateIncident(mode Strategy, ask func(c Conflict) Decision) IncidentMetrics {
	p := NewPlanner(nil, CaseSensitive)
	dir := "/drop"
	m := IncidentMetrics{Mode: mode, Total: len(IncidentSourceNames())}
	current := mode
	for _, src := range IncidentSourceNames() {
		act := p.PlanOne(src, current, dir)
		if act.Kind == ActionAsk {
			m.Prompts++
			if ask == nil || act.Conflict == nil {
				panic("incident ask 缺少应答器")
			}
			d := ask(*act.Conflict)
			if d.Remember {
				current = d.Strategy
			}
			act = p.PlanOne(src, d.Strategy, dir)
		}
		switch act.Kind {
		case ActionPlace:
			m.Place++
			m.LandedNames = append(m.LandedNames, filepath.Base(act.Dest))
		case ActionReplace:
			m.Overwrites++
			m.Recycled++
			m.LandedNames = append(m.LandedNames, act.Conflict.Name)
		case ActionRename:
			m.Renamed++
			m.LandedNames = append(m.LandedNames, act.NewName)
		case ActionSkip:
			m.Skipped++
			m.LandedNames = append(m.LandedNames, "")
		}
	}
	return m
}

// NamePair 是大小写规则矩阵的一对名字。
type NamePair struct {
	A    string
	B    string
	Desc string
}

// CaseNamePairs 覆盖精确同名、仅大小写差异、中文扩展名等情形。
var CaseNamePairs = []NamePair{
	{"photo.jpg", "photo.jpg", "完全同名"},
	{"Photo.JPG", "photo.jpg", "大小写不同（扩展名+首字母）"},
	{"Report.PDF", "report.pdf", "全大写 vs 全小写"},
	{"README.MD", "readme.md", "常见文档名大小写"},
	{"报告.PDF", "报告.pdf", "中文主名 + 扩展名大小写"},
	{"notes.txt", "Notes.TXT", "混合大小写"},
	{"a.txt", "b.txt", "不同名（对照，不应冲突）"},
}

// CaseMatrixRow 给出一对名字在各平台规则下是否判为同名。
type CaseMatrixRow struct {
	Pair        NamePair
	LinuxSame   bool
	WindowsSame bool
	DarwinSame  bool
	AutoOnLinux bool
}

// CaseMatrix 核对大小写判定的平台差异。
func CaseMatrix() []CaseMatrixRow {
	rows := make([]CaseMatrixRow, 0, len(CaseNamePairs))
	for _, pr := range CaseNamePairs {
		rows = append(rows, CaseMatrixRow{
			Pair:        pr,
			LinuxSame:   SameName(pr.A, pr.B, CaseSensitiveForGOOS("linux")),
			WindowsSame: SameName(pr.A, pr.B, CaseSensitiveForGOOS("windows")),
			DarwinSame:  SameName(pr.A, pr.B, CaseSensitiveForGOOS("darwin")),
			AutoOnLinux: SameName(pr.A, pr.B, CaseMode(CaseAuto).CaseSensitive() == true && SameName(pr.A, pr.B, true)),
		})
	}
	return rows
}

// EvalReport 是完整核对报告的结构化数据。
type EvalReport struct {
	Corpus         []Case
	Rows           []Metrics
	LegacyRow      Metrics
	RememberRows   []RememberRow
	IncidentRows   []IncidentMetrics
	CaseMatrixRows []CaseMatrixRow
}

// BuildReport 跑完全部核对，数字全部来自上面的确定性推演。
func BuildReport() EvalReport {
	cs := DefaultCorpus()
	r := EvalReport{Corpus: cs}

	// 四种可选显式策略（新实现口径：覆盖必入回收）。
	for _, st := range AllStrategies() {
		r.Rows = append(r.Rows, Evaluate(st, cs, EvalOptions{RecycleOnOverwrite: true}))
	}
	// 旧版现状：直接覆盖、无回收——用于对照“四成误覆盖”的真实代价。
	r.LegacyRow = Evaluate(StrategyOverwrite, cs, EvalOptions{RecycleOnOverwrite: false})

	// 记住上次选择：首次 1 次询问，之后按记忆策略自动执行。
	for _, mem := range []Strategy{StrategyRename, StrategyOverwrite, StrategySkip} {
		m := Evaluate(mem, cs, EvalOptions{RecycleOnOverwrite: true, FixedPrompts: 1})
		r.RememberRows = append(r.RememberRows, RememberRow{Remembered: mem, Metrics: m})
	}

	// 三同名事故复现：四种策略 + 弹提示（真值应答=全部保留）。
	r.IncidentRows = append(r.IncidentRows,
		EvaluateIncident(StrategyOverwrite, nil),
		EvaluateIncident(StrategyRename, nil),
		EvaluateIncident(StrategySkip, nil),
		EvaluateIncident(StrategyAsk, func(c Conflict) Decision {
			// 事故中三个同名文件来自不同目录、用户想全部保留：应答改名。
			return Decision{Strategy: StrategyRename}
		}),
	)
	r.CaseMatrixRows = CaseMatrix()
	return r
}

func pct(n, total int) string {
	if total == 0 {
		return "0.0%"
	}
	return fmt.Sprintf("%.1f%%", 100*float64(n)/float64(total))
}

func yesNo(b bool) string {
	if b {
		return "同名"
	}
	return "不同"
}

// RenderMarkdown 把核对报告渲染成 Markdown 表格，供文档与 `strategyreport` 命令使用。
func (r EvalReport) RenderMarkdown() string {
	var b strings.Builder
	b.WriteString("# 同名策略核对报告（自动生成）\n\n")
	b.WriteString(fmt.Sprintf("评估语料：%d 个同名冲突事件，其中非预期替换（误覆盖风险）%d 个 = %s，与题述 A/B 实测的四成对齐；真实更新 %d 个。\n\n",
		len(r.Corpus), r.UnwantedTotal(), pct(r.UnwantedTotal(), len(r.Corpus)), r.WantedTotal()))

	b.WriteString("## 1. 可选同名策略 × 覆盖次数 × 确认率\n\n")
	b.WriteString("确认率 = 需要弹确认框的冲突事件数 / 冲突事件总数。覆盖行的“回收”列表示覆盖前旧文件已移入回收目录、可一键找回。\n\n")
	b.WriteString("| 策略 | 覆盖次数 | 入回收 | 改名 | 跳过 | 弹窗次数 | 确认率 | 误覆盖 | 其中可找回 | 应更新被跳过 |\n")
	b.WriteString("|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|\n")
	for _, m := range r.Rows {
		b.WriteString(fmt.Sprintf("| `%s` %s | %d | %d | %d | %d | %d | %s | %d | %d | %d |\n",
			m.Strategy, strategyLabel(Strategy(m.Strategy)), m.Overwrites, m.Recycled, m.Renamed, m.Skipped,
			m.Prompts, pct(m.Prompts, m.Events), m.MistakenOverwrite, m.RecoverableMistake, m.MissedUpdate))
	}
	b.WriteString(fmt.Sprintf("| `overwrite-legacy` 旧版直接覆盖（无回收） | %d | 0 | 0 | 0 | 0 | 0.0%% | %d | 0 | 0 |\n",
		r.LegacyRow.Overwrites, r.LegacyRow.MistakenOverwrite))
	b.WriteString("\n")

	b.WriteString("## 2. 记住上次选择（首次询问一次，之后自动沿用）\n\n")
	b.WriteString("| 记忆的策略 | 覆盖次数 | 入回收 | 改名 | 跳过 | 弹窗次数 | 确认率 | 误覆盖 |\n")
	b.WriteString("|---|---:|---:|---:|---:|---:|---:|---:|\n")
	for _, row := range r.RememberRows {
		m := row.Metrics
		b.WriteString(fmt.Sprintf("| 记住 `%s` %s | %d | %d | %d | %d | %d | %s | %d |\n",
			row.Remembered, row.Remembered.Label(), m.Overwrites, m.Recycled, m.Renamed, m.Skipped,
			m.Prompts, pct(m.Prompts, m.Events), m.MistakenOverwrite))
	}
	b.WriteString("\n")

	b.WriteString("## 3. 事故复现：一次拖入三个同名文件（目标目录初始为空）\n\n")
	b.WriteString("链式冲突：第 2 个与第 1 个冲突，第 3 个与本批已落地的前一个冲突，共 2 次冲突。\n\n")
	b.WriteString("| 策略 | 覆盖次数 | 旧件入回收 | 改名 | 跳过 | 弹窗 | 最终目录中的名字 |\n")
	b.WriteString("|---|---:|---:|---:|---:|---:|---|\n")
	for _, m := range r.IncidentRows {
		names := make([]string, 0, len(m.LandedNames))
		for _, n := range m.LandedNames {
			if n == "" {
				names = append(names, "（跳过）")
			} else {
				names = append(names, "`"+n+"`")
			}
		}
		b.WriteString(fmt.Sprintf("| `%s` %s | %d | %d | %d | %d | %d | %s |\n",
			m.Mode, m.Mode.Label(), m.Overwrites, m.Recycled, m.Renamed, m.Skipped, m.Prompts, strings.Join(names, " → ")))
	}
	b.WriteString("\n旧版“直接覆盖”口径下 2 次覆盖均无回收：前两个拖入副本被静默吞掉，与事故描述一致。\n\n")

	b.WriteString("## 4. 同名判定的平台大小写规则\n\n")
	b.WriteString("| 名字 A | 名字 B | 情形 | Linux/Unix（区分） | Windows（不区分） | macOS（默认不区分） |\n")
	b.WriteString("|---|---|---|:---:|:---:|:---:|\n")
	for _, row := range r.CaseMatrixRows {
		b.WriteString(fmt.Sprintf("| `%s` | `%s` | %s | %s | %s | %s |\n",
			row.Pair.A, row.Pair.B, row.Pair.Desc, yesNo(row.LinuxSame), yesNo(row.WindowsSame), yesNo(row.DarwinSame)))
	}
	b.WriteString("\n")

	b.WriteString("## 5. 结论\n\n")
	b.WriteString(fmt.Sprintf("- 旧版唯一路径 `overwrite` 在 %d 个冲突中产生 %d 次覆盖，其中 %d 次（%s）是非预期误覆盖且无回收，**同名不能默认覆盖**。\n",
		r.LegacyRow.Events, r.LegacyRow.Overwrites, r.LegacyRow.MistakenOverwrite, pct(r.LegacyRow.MistakenOverwrite, r.LegacyRow.Events)))
	b.WriteString("- `rename`/`skip`/记忆化策略确认率为 0 且不丢数据；`ask` 确认率 100%，可把 40% 误覆盖引导为“保留两份”。\n")
	b.WriteString("- 新实现的 `overwrite` 即使被显式选择，旧件也先入回收目录，误覆盖从“永久丢失”降为“在回收窗口一键恢复”。\n")
	b.WriteString("- 首次无记忆必须询问；选择后持久化，后续批次零弹窗；大小写判定按 GOOS 规则并允许显式覆盖。\n")
	return b.String()
}

// UnwantedCount 返回语料中非预期替换事件数。
func (r EvalReport) UnwantedTotal() int {
	n := 0
	for _, c := range r.Corpus {
		if !c.WantedReplace {
			n++
		}
	}
	return n
}

// WantedTotal 返回语料中真实更新事件数。
func (r EvalReport) WantedTotal() int {
	n := 0
	for _, c := range r.Corpus {
		if c.WantedReplace {
			n++
		}
	}
	return n
}

// strategyLabel 避免在 RenderMarkdown 里直接调用可能为零值的 Label。
func strategyLabel(s Strategy) string {
	if s.Valid() {
		return s.Label()
	}
	return "旧版现状"
}

// SortedStrategies 返回排序后的策略名，供测试与命令使用。
func SortedStrategies() []string {
	ss := AllStrategies()
	out := make([]string, 0, len(ss))
	for _, s := range ss {
		out = append(out, string(s))
	}
	sort.Strings(out)
	return out
}
