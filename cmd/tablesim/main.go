// Command tablesim 是表格无障碍的确定性核对台：
// 把“表头关联版”与“不关联版”两版（外加仅首页关联过渡臂）跑在同一份语料上，
// 复现题给 48% 读错列锚点，核对关联后读错列次数，并展示必关联集合、
// 跨页重复表头、按列跳转与键盘/焦点/朗读一致性。
//
//	go run ./cmd/tablesim            # 控制台核对
//	go run ./cmd/tablesim -out dir   # 额外写出 JSON/HTML 证据产物
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"text/tabwriter"

	"godesktop/internal/table"
)

func main() {
	outDir := flag.String("out", "", "把 associations.json / experiment.json / 两版 HTML 写到该目录")
	calibOnly := flag.Bool("calib", false, "只打印配方标定贡献表")
	flag.Parse()

	corpus := table.DefaultCorpus()
	stats, rosterSessions, rosterEvents, rosterLW, rosterAW := table.RosterStats()

	fmt.Println("godesktop 表格无障碍核对台")
	fmt.Printf("语料：%d 个阅读会话 = 8 个手工黄金场景 + %d 个标定配方副本；锚点错列率 %.0f%%（标定标签 %d，全程确定性）\n",
		len(corpus), rosterSessions, table.AnchorWrongRate*100, table.CalibrationSeed)
	fmt.Printf("配方合计：事件 %d，不关联臂错列 %d，关联臂错列 %d\n\n", rosterEvents, rosterLW, rosterAW)

	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "配方\t类别\t副本\t事件\t不关联错列\t关联错列")
	for _, st := range stats {
		fmt.Fprintf(w, "%s\t%s\t%d\t%d\t%d\t%d\n", st.Name, st.Kind, st.Copies, st.Events, st.LegacyW, st.AssocW)
	}
	w.Flush()

	if *calibOnly {
		return
	}

	legacy, partial, associated := table.Compare(corpus)
	fmt.Println("\n== 两版摊开：读错列次数 / 率（同一语料、同一判分口径） ==")
	w2 := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w2, "臂\t会话\t朗读事件\t读错列(次)\t错列率\t错因分布")
	printArmRow(w2, "A 不关联(现状)", legacy)
	printArmRow(w2, "B 仅首页关联(跨页不重复)", partial)
	printArmRow(w2, "C 全量关联+重复表头+行列播报(交付)", associated)
	w2.Flush()
	fmt.Printf("锚点核对：题给现场不关联版错列占比 48%%；本核对台 A 臂复现 %.1f%%（%d/%d，配方权重已标定）\n",
		legacy.WrongRate()*100, legacy.Wrong, legacy.Events)
	fmt.Printf("关联后核对：C 臂读错列 %d 次 / %d 事件（错列率 %.1f%%）\n",
		associated.Wrong, associated.Events, associated.WrongRate()*100)

	// 错因分类。
	fmt.Println("\n== 不关联臂错列原因分布 ==")
	reasonOrder := []string{"stream-drift", "page-label-loss", "serial-slip", "associated-mismatch"}
	for _, r := range reasonOrder {
		if n := legacy.ByReason[r]; n > 0 {
			fmt.Printf("  %-18s %d 次\n", r, n)
		}
	}
	for r, n := range legacy.ByReason {
		if !contains(reasonOrder, r) {
			fmt.Printf("  %-18s %d 次\n", r, n)
		}
	}

	// 标准书：必须关联表头的单元格集合。
	book := table.CanonicalBook()
	pages := book.Pages()
	mandatory := book.MandatoryCellIDs()
	fmt.Printf("\n== 必须关联表头的单元格集合：%s《%s》 ==\n", book.Name, book.Caption)
	fmt.Printf("列数 %d，数据行 %d，每页 %d 行 -> %d 页；每页重复表头 %d 个实例，表头实例总数 %d\n",
		len(book.Columns), len(book.Rows), book.PageSize, len(pages), len(book.Columns), len(pages)*len(book.Columns))
	fmt.Printf("必须关联集合 = 全部数据单元格，共 %d 个（每页 %s）\n", len(mandatory),
		joinInts(func() []int {
			var per []int
			for _, p := range pages {
				per = append(per, len(p.Cells))
			}
			return per
		}(), "/"))

	fmt.Println("\n逐页关联映射（页 / 单元格 / 网格坐标 / 关联到的重复表头实例 -> 表头链）：")
	w3 := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w3, "页\t单元格ID\t(行,列)\t表头实例\t朗读表头链")
	for _, p := range pages {
		a := p.Associate()
		for _, l := range a.Links {
			fmt.Fprintf(w3, "%d\t%s\t(%d,%d)\t%s\t%s\n",
				p.Page, l.CellID, l.Row, l.Col, strings.Join(l.HeaderIDs, " "), strings.Join(l.HeaderTexts, " / "))
		}
	}
	w3.Flush()

	// 核心核对点：第二页成交额格。
	p2 := pages[1]
	targetID := fmt.Sprintf("%s-p2-r07-c4", book.Name) // 全局第 7 行（12-07），第 4 列成交额
	cell, ok := p2.CellByID(targetID)
	if !ok {
		// 兼容 ID 格式变化时按坐标取。
		cell = p2.CellAt(3, 4)
		targetID = cell.ID
	}
	flat := p2.SpeakFlat(cell)
	linked := p2.SpeakAssociated(cell)
	fmt.Printf("\n核心核对点（第二页 %s，值 %s）：\n", targetID, cell.Text)
	fmt.Printf("  不关联版朗读：%q（只念内容，无表头无行列）\n", flat.Text)
	fmt.Printf("  关联版朗读：%q\n", linked.Text)
	canonSess := table.CanonicalSession()
	cLegacy := table.RunSession(canonSess, table.ArmLegacy)
	cAssoc := table.RunSession(canonSess, table.ArmAssociated)
	cLW, cAW := 0, 0
	for _, r := range cLegacy {
		if r.Wrong {
			cLW++
		}
	}
	for _, r := range cAssoc {
		if r.Wrong {
			cAW++
		}
	}
	fmt.Printf("  标准书会话核对：不关联版读错列 %d/%d；关联后读错列 %d/%d\n",
		cLW, len(cLegacy), cAW, len(cAssoc))

	// 黄金场景逐条。
	fmt.Println("\n== 8 个黄金场景逐条核对（关联臂必须 0 错列） ==")
	w4 := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w4, "场景\t类别\t事件\t不关联错列\t关联错列\t关联朗读样例")
	for _, s := range table.GoldenSessions() {
		lr := table.RunSession(s, table.ArmLegacy)
		ar := table.RunSession(s, table.ArmAssociated)
		lw, aw := 0, 0
		sample := ""
		for _, r := range lr {
			if r.Wrong {
				lw++
			}
		}
		for _, r := range ar {
			if r.Wrong {
				aw++
			}
		}
		if len(ar) > 0 {
			sample = ar[0].Utterance.Text
			if len(sample) > 46 {
				sample = sample[:46] + "…"
			}
		}
		fmt.Fprintf(w4, "%s\t%s\t%d\t%d\t%d\t%s\n", s.ID, s.Kind, len(ar), lw, aw, sample)
	}
	w4.Flush()

	// 键盘走位 / 按列跳转 / 焦点-朗读一致性。
	fmt.Println("\n== 键盘走位与朗读一致性脚本（标准书第 1 页） ==")
	p1 := pages[0]
	script := []table.Step{
		{Key: table.KeyRight, WantCell: "metrics-p1-r01-c2"},
		{Key: table.KeyRight, WantCell: "metrics-p1-r01-c3"},
		{Key: table.ColumnJumpKey(5), WantCell: "metrics-p1-r01-c5"}, // 直接跳到转化率列
		{Key: table.KeyDown, WantCell: "metrics-p1-r02-c5"},
		{Key: table.KeyLeft, WantCell: "metrics-p1-r02-c4"},
		{Key: table.KeyHome, WantCell: "metrics-p1-r02-c1"},
		{Key: table.KeyEnd, WantCell: "metrics-p1-r02-c5"},
		{Key: table.KeyCtrlEnd, WantCell: "metrics-p1-r05-c5"},
	}
	rep := table.CheckKeyboardSpeech(p1, script)
	w5 := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w5, "步\t按键\t落点\t行列\t朗读")
	for i, sr := range rep.Reports {
		speech := sr.Speech
		if len(speech) > 60 {
			speech = speech[:60] + "…"
		}
		fmt.Fprintf(w5, "%d\t%s\t%s\t(%d,%d)\t%s\n", i+1, sr.Step.Key, sr.FocusedID, sr.Row, sr.Col, speech)
	}
	w5.Flush()
	fmt.Printf("一致性：Tab 顺序==行优先视觉顺序=%v；逐步焦点/行列/表头核对=%v；总判定 AllOK=%v\n",
		rep.OrderOK, rep.FocusOK && rep.SpeechOK, rep.AllOK)
	for _, p := range rep.Problems {
		fmt.Println("  问题：", p)
	}

	// 跨页导航：第 1 页末行向下 -> 第 2 页同列。
	bn := table.NewBookNavigator(book)
	bn.GoToColumn(4)         // 第 1 页首行第 4 列
	for i := 0; i < 4; i++ { // 移到第 1 页最后一行（r05）第 4 列
		bn.Move(table.KeyDown)
	}
	cross := bn.Move(table.KeyDown) // 再向下应跨到第 2 页
	fmt.Printf("跨页走位：第1页 r05-c4 再按 Down -> 页%d 落点 %s（%s）\n",
		bn.Page(), cross.ToID, cross.Speech.Text)

	// 导出证据产物。
	if *outDir != "" {
		if err := writeArtifacts(*outDir, book, legacy, partial, associated, rep); err != nil {
			fmt.Fprintln(os.Stderr, "写出产物失败：", err)
			os.Exit(2)
		}
		fmt.Printf("\n证据产物已写入 %s（associations.json / experiment.json / associated.html / legacy.html）\n", *outDir)
	}

	// 核对闸门。
	fail := 0
	if got := fmt.Sprintf("%.1f%%", legacy.WrongRate()*100); got != "48.0%" {
		fmt.Fprintf(os.Stderr, "核对失败：不关联臂错列率 %s 未复现锚点 48.0%%（%d/%d）\n",
			got, legacy.Wrong, legacy.Events)
		fail++
	}
	if associated.Wrong != 0 {
		fmt.Fprintf(os.Stderr, "核对失败：关联后仍有 %d 次读错列\n", associated.Wrong)
		fail++
	}
	if !rep.AllOK {
		fmt.Fprintln(os.Stderr, "核对失败：键盘/焦点/朗读一致性脚本未全部通过")
		fail++
	}
	if fail > 0 {
		os.Exit(1)
	}
	fmt.Println("\n核对通过：不关联版复现 48.0% 锚点；全量关联后读错列 0 次；走位与朗读一致。")
}

func printArmRow(w *tabwriter.Writer, name string, s *table.ArmSummary) {
	var reasons []string
	for r, n := range s.ByReason {
		reasons = append(reasons, fmt.Sprintf("%s=%d", r, n))
	}
	sort.Strings(reasons)
	fmt.Fprintf(w, "%s\t%d\t%d\t%d\t%.1f%%\t%s\n",
		name, s.Sessions, s.Events, s.Wrong, s.WrongRate()*100, strings.Join(reasons, ","))
}

func contains(xs []string, x string) bool {
	for _, y := range xs {
		if y == x {
			return true
		}
	}
	return false
}

func joinInts(xs []int, sep string) string {
	parts := make([]string, len(xs))
	for i, x := range xs {
		parts[i] = fmt.Sprintf("%d", x)
	}
	return strings.Join(parts, sep)
}

type artifactBundle struct {
	AnchorRate         float64                  `json:"anchorWrongRate"`
	Legacy             *table.ArmSummary        `json:"legacy"`
	Partial            *table.ArmSummary        `json:"partial"`
	Associated         *table.ArmSummary        `json:"associated"`
	Consistency        *table.ConsistencyReport `json:"consistency"`
	CanonicalMandatory []string                 `json:"canonicalMandatoryCellIds"`
}

func writeArtifacts(dir string, book *table.Book,
	legacy, partial, associated *table.ArmSummary, rep *table.ConsistencyReport) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	bundle := artifactBundle{
		AnchorRate: table.AnchorWrongRate,
		Legacy:     legacy, Partial: partial, Associated: associated,
		Consistency: rep, CanonicalMandatory: book.MandatoryCellIDs(),
	}
	jb, err := json.MarshalIndent(bundle, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "experiment.json"), jb, 0o644); err != nil {
		return err
	}

	// associations.json：标准书逐页关联映射。
	type pageAssoc struct {
		Page    int            `json:"page"`
		Grid    string         `json:"grid"`
		Headers []table.Header `json:"headers"`
		Links   []table.Link   `json:"links"`
	}
	var pas []pageAssoc
	for _, p := range book.Pages() {
		a := p.Associate()
		pas = append(pas, pageAssoc{Page: p.Page, Grid: p.Caption, Headers: p.Headers, Links: a.Links})
	}
	ab, err := json.MarshalIndent(pas, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "associations.json"), ab, 0o644); err != nil {
		return err
	}

	// 两版 HTML：用标准书第 2 页（跨页重复表头的第二页）摊开对比。
	p2 := book.Pages()[1]
	if err := os.WriteFile(filepath.Join(dir, "associated.html"),
		[]byte("<!-- 关联版：每页重复 <th id scope=col>，数据 <td headers=... aria-rowindex/colindex> -->\n"+p2.RenderHTML(true)), 0o644); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "legacy.html"),
		[]byte("<!-- 不关联版（现状）：无 th/scope/id/headers/aria 行列索引，只有一串单元格文本 -->\n"+p2.RenderHTML(false)), 0o644); err != nil {
		return err
	}
	return nil
}
