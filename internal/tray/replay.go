package tray

// replay.go 用固定配对语料把"不注册 / 注册且一致 / 注册但规则分叉"三版
// 摊开核对，所有数字都由真实的 DropController 与 dropzone.Pipeline 跑出，
// 不做随机、不读时钟，因此可测试、可复现（go test 与 cmd/traydropcheck
// 共用这一份 Report）。

import (
	"fmt"
	"sort"

	"godesktop/internal/dropzone"
)

// CorpusEvent 是核对回放中的一次投放尝试。
type CorpusEvent struct {
	ID      string          `json:"id"`
	Surface dropzone.Source `json:"surface"`
	Batch   string          `json:"batch"`
	Files   []string        `json:"files"`
	Note    string          `json:"note"`
}

// batchDef 定义一个固定批次；B1..B10 会分别投给主窗口与托盘，形成配对。
type batchDef struct {
	ID    string
	Note  string
	Files []string
}

// corpusBatches 是核对集的十个固定批次，刻意覆盖：
// 单类型、纯拒绝、大小写、混合、十文件多选、双扩展名伪装、无扩展名、
// 压缩包/视频等。路径为逻辑路径，判定只依据路径名（与 dropzone 单测同层）。
func corpusBatches() []batchDef {
	return []batchDef{
		{ID: "B1", Note: "单个受支持图片", Files: []string{
			"/home/ys/Pictures/shot.png",
		}},
		{ID: "B2", Note: "单个可执行文件（白名单外）", Files: []string{
			"/home/ys/Downloads/setup.exe",
		}},
		{ID: "B3", Note: "图片与文本混合，含大写扩展名", Files: []string{
			"photos/a.jpg", "photos/B.PNG", "notes/c.txt",
		}},
		{ID: "B4", Note: "一次拖十个文件：6 个受支持 + 4 个拒绝（含双扩展名伪装）", Files: []string{
			"drop/img01.png", "drop/img02.jpg", "drop/img03.jpeg",
			"drop/img04.gif", "drop/img05.webp", "drop/doc01.pdf",
			"drop/setup.exe", "drop/run.bat", "drop/README", "drop/invoice.pdf.exe",
		}},
		{ID: "B5", Note: "扩展名全大写", Files: []string{
			"brand/LOGO.PNG", "brand/BANNER.JPG",
		}},
		{ID: "B6", Note: "双扩展名伪装：名字里带 .png 但真实扩展名是 .exe", Files: []string{
			"tmp/photo.png.exe",
		}},
		{ID: "B7", Note: "PDF 大小写混合", Files: []string{
			"docs/q1.pdf", "docs/q2.PDF",
		}},
		{ID: "B8", Note: "无扩展名的目录名", Files: []string{
			"Photos/trip",
		}},
		{ID: "B9", Note: "压缩包与视频（类型不支持）", Files: []string{
			"archive.zip", "media/movie.mp4",
		}},
		{ID: "B10", Note: "图片 + 脚本 + Markdown 混合", Files: []string{
			"work/pic.png", "work/pic2.png", "work/script.sh", "work/notes.md",
		}},
	}
}

// PairedCorpus 返回 20 个事件：每个批次先投主窗口（M-xx）再投托盘（T-xx），
// 托盘事件恰好 10 个、占比 50%——对应题述"无响应占比五成"的样本结构。
func PairedCorpus() []CorpusEvent {
	batches := corpusBatches()
	evs := make([]CorpusEvent, 0, 2*len(batches))
	for i, b := range batches {
		mid := fmt.Sprintf("M-%02d", i+1)
		tid := fmt.Sprintf("T-%02d", i+1)
		mf := append([]string(nil), b.Files...)
		tf := append([]string(nil), b.Files...)
		evs = append(evs,
			CorpusEvent{ID: mid, Surface: dropzone.SourceMainWindow, Batch: b.ID, Files: mf, Note: b.Note},
			CorpusEvent{ID: tid, Surface: dropzone.SourceTrayIcon, Batch: b.ID, Files: tf, Note: b.Note},
		)
	}
	return evs
}

// TargetChecklistItem 是"托盘投放该注册哪些目标"的清单条目（机器可读）。
type TargetChecklistItem struct {
	Surface         string   `json:"surface"`
	Register        bool     `json:"register"`
	Payloads        []string `json:"payloads"`
	SameRulesAsMain bool     `json:"sameRulesAsMain"`
	Feedback        string   `json:"feedback"`
	Lifecycle       string   `json:"lifecycle"`
	Note            string   `json:"note"`
}

// RegistrationChecklist 返回注册目标清单：哪些面必须注册、哪些明确不注册及原因。
func RegistrationChecklist() []TargetChecklistItem {
	payloads := []string{
		"file-paths: Windows CF_HDROP(DragQueryFileW)",
		"file-paths: Linux XDND text/uri-list(file://)",
		"file-paths: macOS NSFilenamesPboardType/public.file-url",
	}
	return []TargetChecklistItem{
		{
			Surface: "tray-icon", Register: true, Payloads: payloads, SameRulesAsMain: true,
			Feedback:  "图标变色：default 灰 / hover 蓝 / partial 琥珀 / accept 绿 / reject 红；同步无障碍文案",
			Lifecycle: "应用启动注册；桌面宿主/explorer 重启后对新托盘实例重新注册；退出注销",
			Note:      "本次缺失项：托盘图标未注册 DropTarget，拖放事件无接收者，用户看到的就是'没反应'",
		},
		{
			Surface: "main-window", Register: true, Payloads: append([]string(nil), payloads...), SameRulesAsMain: true,
			Feedback:  "窗口投放区高亮 + dropzone.Hover 悬停状态机（节流）",
			Lifecycle: "窗口最小化到托盘只是隐藏/最小化，窗口与投放注册仍然存在，不得注销",
			Note:      "一致性基准：托盘注册的规则指纹、白名单、判定函数必须与它完全相同",
		},
		{
			Surface: "tray-menu", Register: false, Payloads: nil, SameRulesAsMain: false,
			Feedback:  "—",
			Lifecycle: "菜单仅在右键时瞬时弹出",
			Note:      "不注册：菜单是瞬时弹出层而非常驻投放面；注册会与托盘图标形成两个接收者，同一批文件可能双投递（误投放）",
		},
		{
			Surface: "tray-balloon", Register: false, Payloads: nil, SameRulesAsMain: false,
			Feedback:  "气泡/通知只用于结果或点击激活，不是投放面",
			Lifecycle: "按需发布",
			Note:      "不注册：反馈通道不能当投放目标；本方案刻意用图标变色替代弹提示，更轻、不打断",
		},
	}
}

// Row 是单个事件在某个版本下的核对行。
type Row struct {
	EventID         string   `json:"eventId"`
	Batch           string   `json:"batch"`
	Surface         string   `json:"surface"`
	Note            string   `json:"note"`
	Files           int      `json:"files"`
	WantAccepted    int      `json:"wantAccepted"`
	WantRejected    int      `json:"wantRejected"`
	Outcome         string   `json:"outcome"`
	Accepted        int      `json:"accepted"`
	Rejected        int      `json:"rejected"`
	IconColor       string   `json:"iconColor"`
	MisDelivered    []string `json:"misDelivered"`
	MatchesExpected bool     `json:"matchesExpected"`
}

// VariantReport 是一个版本在整份语料上的核对结果。
type VariantReport struct {
	Key                  string         `json:"key"`
	Name                 string         `json:"name"`
	Description          string         `json:"description"`
	TrayRegistered       bool           `json:"trayRegistered"`
	RulesAligned         bool           `json:"rulesAligned"`
	RulesFingerprint     string         `json:"rulesFingerprint"`
	TrayRulesFingerprint string         `json:"trayRulesFingerprint,omitempty"`
	Events               int            `json:"events"`
	NoResponseEvents     int            `json:"noResponseEvents"`
	NoResponseRate       float64        `json:"noResponseRate"`
	AcceptedFiles        int            `json:"acceptedFiles"`
	RejectedFiles        int            `json:"rejectedFiles"`
	MisDeliveredFiles    int            `json:"misDeliveredFiles"`
	MisDeliveredEvents   int            `json:"misDeliveredEvents"`
	Rows                 []Row          `json:"rows"`
	Registrations        []Registration `json:"registrations"`
}

// RulesSummary 是权威规则的摘要。
type RulesSummary struct {
	Fingerprint string   `json:"fingerprint"`
	AllowExt    []string `json:"allowExt"`
	MaxDepth    int      `json:"maxDepth"`
}

// TenFileSummary 是 B4 十文件批次的专项核对。
type TenFileSummary struct {
	EventID         string `json:"eventId"`
	Batch           string `json:"batch"`
	Files           int    `json:"files"`
	Accepted        int    `json:"accepted"`
	Rejected        int    `json:"rejected"`
	IconColor       string `json:"iconColor"`
	IconHex         string `json:"iconHex"`
	A11yText        string `json:"a11yText"`
	SingleBatchCall bool   `json:"singleBatchCall"`
}

// Conclusion 汇总题面要求核对的两个计数。
type Conclusion struct {
	FixedVariant                 string  `json:"fixedVariant"`
	RegisteredNoResponseEvents   int     `json:"registeredNoResponseEvents"`
	RegisteredMisDeliveredFiles  int     `json:"registeredMisDeliveredFiles"`
	RegisteredMisDeliveredEvents int     `json:"registeredMisDeliveredEvents"`
	UnregisteredNoResponseEvents int     `json:"unregisteredNoResponseEvents"`
	UnregisteredNoResponseRate   float64 `json:"unregisteredNoResponseRate"`
	DivergentNoResponseEvents    int     `json:"divergentNoResponseEvents"`
	DivergentMisDeliveredFiles   int     `json:"divergentMisDeliveredFiles"`
	DivergentMisDeliveredEvents  int     `json:"divergentMisDeliveredEvents"`
}

// Report 是核对命令与测试共用的完整报告。
type Report struct {
	Title                string                `json:"title"`
	Anchor               string                `json:"anchor"`
	CorpusEvents         int                   `json:"corpusEvents"`
	TrayEvents           int                   `json:"trayEvents"`
	MainEvents           int                   `json:"mainEvents"`
	TrayEventShare       float64               `json:"trayEventShare"`
	AnchorNoResponseRate float64               `json:"anchorNoResponseRate"`
	AuthoritativeRules   RulesSummary          `json:"authoritativeRules"`
	Checklist            []TargetChecklistItem `json:"checklist"`
	Variants             []VariantReport       `json:"variants"`
	ParityPairs          int                   `json:"parityPairs"`
	ParityOK             bool                  `json:"parityOk"`
	ParityMismatches     []string              `json:"parityMismatches"`
	TenFileBatch         TenFileSummary        `json:"tenFileBatch"`
	Conclusion           Conclusion            `json:"conclusion"`
}

// RunReport 跑完整三版核对，返回确定性报告。
func RunReport() *Report {
	corpus := PairedCorpus()
	auth := dropzone.DefaultRules()

	vA := runUnregistered(corpus, auth)
	vB, ten := runRegisteredAligned(corpus, auth)
	vC := runDivergent(corpus, auth)

	parityOK, mismatches := checkPairParity(vB)

	trayN := 0
	for _, ev := range corpus {
		if ev.Surface == dropzone.SourceTrayIcon {
			trayN++
		}
	}
	r := &Report{
		Title:                "托盘图标投放目标注册核对",
		Anchor:               "窗口最小化到托盘后拖文件到托盘图标无反应；注册与不注册两版摊开，无响应占比五成",
		CorpusEvents:         len(corpus),
		TrayEvents:           trayN,
		MainEvents:           len(corpus) - trayN,
		TrayEventShare:       float64(trayN) / float64(len(corpus)),
		AnchorNoResponseRate: 0.5,
		AuthoritativeRules: RulesSummary{
			Fingerprint: auth.Fingerprint(), AllowExt: auth.AllowExtCopy(), MaxDepth: auth.MaxDepth,
		},
		Checklist:        RegistrationChecklist(),
		Variants:         []VariantReport{vA, vB, vC},
		ParityPairs:      len(corpusBatches()),
		ParityOK:         parityOK,
		ParityMismatches: mismatches,
		TenFileBatch:     ten,
		Conclusion: Conclusion{
			FixedVariant:                 vB.Key,
			RegisteredNoResponseEvents:   vB.NoResponseEvents,
			RegisteredMisDeliveredFiles:  vB.MisDeliveredFiles,
			RegisteredMisDeliveredEvents: vB.MisDeliveredEvents,
			UnregisteredNoResponseEvents: vA.NoResponseEvents,
			UnregisteredNoResponseRate:   vA.NoResponseRate,
			DivergentNoResponseEvents:    vC.NoResponseEvents,
			DivergentMisDeliveredFiles:   vC.MisDeliveredFiles,
			DivergentMisDeliveredEvents:  vC.MisDeliveredEvents,
		},
	}
	return r
}

func mainWindowRegistration(auth *dropzone.Rules, targetID string) Registration {
	return Registration{
		Surface:          SurfaceMainWindow,
		TargetID:         targetID,
		Payloads:         []PayloadKind{PayloadFilePaths},
		RulesFingerprint: auth.Fingerprint(),
		AllowExt:         auth.AllowExtCopy(),
		Handler:          "dropzone.Pipeline.Handle",
	}
}

func wantCounts(auth *dropzone.Rules, files []string) (int, int) {
	v := auth.Parse(files)
	return len(v.Accepted), len(v.Rejected)
}

func baseRow(ev CorpusEvent, wA, wR int) Row {
	return Row{
		EventID: ev.ID, Batch: ev.Batch, Surface: string(ev.Surface), Note: ev.Note,
		Files: len(ev.Files), WantAccepted: wA, WantRejected: wR,
		MisDelivered: []string{},
	}
}

func countNoResponse(rows []Row) int {
	n := 0
	for _, r := range rows {
		if r.Outcome == string(OutcomeNoResponse) {
			n++
		}
	}
	return n
}

// outcomeOf 把判定计数映射为行结果字符串，取值与图标反馈色同名
// （accept/partial/reject），便于逐行对照颜色。
func outcomeOf(accepted, rejected int) string {
	switch {
	case accepted > 0 && rejected > 0:
		return string(IconPartial)
	case accepted > 0:
		return string(IconAccept)
	case rejected > 0:
		return string(IconReject)
	default:
		return "empty"
	}
}

// auditSink 用权威规则回查 sink 的全部交付，返回被误交付的路径实例。
func auditSink(sink *dropzone.RecordingSink, auth *dropzone.Rules) []string {
	var mis []string
	for _, d := range sink.Deliveries() {
		mis = append(mis, auth.Parse(d.Paths).Rejected...)
	}
	return mis
}

func misEventCount(rows []Row) int {
	n := 0
	for _, r := range rows {
		if len(r.MisDelivered) > 0 {
			n++
		}
	}
	return n
}

// runUnregistered 复现修复前：主窗口目标在，托盘图标从未注册。
func runUnregistered(corpus []CorpusEvent, auth *dropzone.Rules) VariantReport {
	reg := NewMemoryRegistrar()
	_ = reg.Register(mainWindowRegistration(auth, "main-window-dropzone"))

	sink := dropzone.NewRecordingSink()
	pipe := dropzone.NewPipeline(auth, sink)

	rows := make([]Row, 0, len(corpus))
	acceptedFiles, rejectedFiles := 0, 0
	for _, ev := range corpus {
		wA, wR := wantCounts(auth, ev.Files)
		row := baseRow(ev, wA, wR)
		if ev.Surface == SurfaceTrayIcon {
			if _, ok := reg.Get(SurfaceTrayIcon); !ok {
				row.Outcome = string(OutcomeNoResponse)
				row.IconColor = string(IconDefault)
				row.MatchesExpected = false
				rows = append(rows, row)
				continue
			}
		}
		rec := pipe.Handle(ev.Surface, ev.Files)
		a, r := len(rec.Verdict.Accepted), len(rec.Verdict.Rejected)
		acceptedFiles += a
		rejectedFiles += r
		row.Outcome = outcomeOf(a, r)
		row.Accepted, row.Rejected = a, r
		row.IconColor = "main-dropzone"
		row.MatchesExpected = a == wA && r == wR
		rows = append(rows, row)
	}

	mis := auditSink(sink, auth)
	nr := countNoResponse(rows)
	return VariantReport{
		Key:                "unregistered",
		Name:               "不注册托盘投放目标（修复前现状）",
		Description:        "只注册主窗口投放区；托盘图标没有任何 DropTarget 注册，托盘事件全部无接收者",
		TrayRegistered:     false,
		RulesAligned:       true,
		RulesFingerprint:   auth.Fingerprint(),
		Events:             len(corpus),
		NoResponseEvents:   nr,
		NoResponseRate:     float64(nr) / float64(len(corpus)),
		AcceptedFiles:      acceptedFiles,
		RejectedFiles:      rejectedFiles,
		MisDeliveredFiles:  len(mis),
		MisDeliveredEvents: 0,
		Rows:               rows,
		Registrations:      reg.Registrations(),
	}
}

// runRegisteredAligned 是本修复：托盘注册，且与主窗口共用同一个 Rules、
// 同一个 Pipeline、同一个 Sink。
func runRegisteredAligned(corpus []CorpusEvent, auth *dropzone.Rules) (VariantReport, TenFileSummary) {
	reg := NewMemoryRegistrar()
	_ = reg.Register(mainWindowRegistration(auth, "main-window-dropzone"))

	sink := dropzone.NewRecordingSink()
	pipe := dropzone.NewPipeline(auth, sink) // 唯一管线：两个面共用

	ctrl := NewDropController("tray-main", pipe, reg)
	trayReg, err := ctrl.Register()
	if err != nil {
		panic(err) // MemoryRegistrar 不会失败
	}

	rows := make([]Row, 0, len(corpus))
	acceptedFiles, rejectedFiles := 0, 0
	var ten TenFileSummary
	for _, ev := range corpus {
		wA, wR := wantCounts(auth, ev.Files)
		row := baseRow(ev, wA, wR)
		if ev.Surface == SurfaceMainWindow {
			rec := pipe.Handle(ev.Surface, ev.Files)
			a, r := len(rec.Verdict.Accepted), len(rec.Verdict.Rejected)
			acceptedFiles += a
			rejectedFiles += r
			row.Outcome = outcomeOf(a, r)
			row.Accepted, row.Rejected = a, r
			row.IconColor = "main-dropzone"
			row.MatchesExpected = a == wA && r == wR
		} else {
			evDrop := ctrl.Drop(ev.Files)
			a, r := len(evDrop.Accepted), len(evDrop.Rejected)
			acceptedFiles += a
			rejectedFiles += r
			row.Outcome = outcomeOf(a, r)
			row.Accepted, row.Rejected = a, r
			row.IconColor = string(evDrop.Color)
			row.MatchesExpected = evDrop.Kind == OutcomeHandled && a == wA && r == wR
			if ev.Batch == "B4" {
				icon := ctrl.Icon()
				ten = TenFileSummary{
					EventID: ev.ID, Batch: ev.Batch, Files: len(ev.Files),
					Accepted: a, Rejected: r, IconColor: string(evDrop.Color),
					IconHex: evDrop.Hex, A11yText: icon.A11yText(),
				}
			}
		}
		rows = append(rows, row)
	}

	mis := auditSink(sink, auth)
	nr := countNoResponse(rows)
	regs := reg.Registrations()
	aligned := false
	for _, rg := range regs {
		if rg.Surface == SurfaceTrayIcon {
			aligned = rg.RulesFingerprint == auth.Fingerprint()
		}
	}

	// B4 托盘批次在共用管线上应恰好只有一条 10 路径记录（整批一次调用）。
	trayTenCalls := 0
	for _, rec := range pipe.Records() {
		if rec.Source == SurfaceTrayIcon && len(rec.Paths) == 10 {
			trayTenCalls++
		}
	}
	ten.SingleBatchCall = trayTenCalls == 1

	v := VariantReport{
		Key:                  "registered-aligned",
		Name:                 "注册托盘且与主窗口同规则同管线（本修复）",
		Description:          "托盘图标注册 file-paths 目标，规则指纹与主窗口一致；两个面汇入同一个 dropzone.Pipeline/Sink，图标变色反馈",
		TrayRegistered:       true,
		RulesAligned:         aligned,
		RulesFingerprint:     auth.Fingerprint(),
		TrayRulesFingerprint: trayReg.RulesFingerprint,
		Events:               len(corpus),
		NoResponseEvents:     nr,
		NoResponseRate:       float64(nr) / float64(len(corpus)),
		AcceptedFiles:        acceptedFiles,
		RejectedFiles:        rejectedFiles,
		MisDeliveredFiles:    len(mis),
		MisDeliveredEvents:   misEventCount(rows),
		Rows:                 rows,
		Registrations:        regs,
	}
	return v, ten
}

// runDivergent 是反面对照：托盘确实注册了（无响应消失），但托盘侧另写了
// 一套"全接收"规则、另建交付端，与主窗口权威规则不一致——用来量化
// "只注册不对齐"会产生多少误投放，证明一致性是硬要求。
func runDivergent(corpus []CorpusEvent, auth *dropzone.Rules) VariantReport {
	loose := dropzone.NewRules([]string{"*"}) // 托盘侧自写的宽松规则：什么扩展名都收

	reg := NewMemoryRegistrar()
	_ = reg.Register(mainWindowRegistration(auth, "main-window-dropzone"))

	mainSink := dropzone.NewRecordingSink()
	mainPipe := dropzone.NewPipeline(auth, mainSink)
	traySink := dropzone.NewRecordingSink()
	trayPipe := dropzone.NewPipeline(loose, traySink)

	ctrl := NewDropController("tray-loose", trayPipe, reg)
	trayReg, _ := ctrl.Register()

	rows := make([]Row, 0, len(corpus))
	for _, ev := range corpus {
		wA, wR := wantCounts(auth, ev.Files)
		row := baseRow(ev, wA, wR)
		if ev.Surface == SurfaceMainWindow {
			rec := mainPipe.Handle(ev.Surface, ev.Files)
			a, r := len(rec.Verdict.Accepted), len(rec.Verdict.Rejected)
			row.Outcome = outcomeOf(a, r)
			row.Accepted, row.Rejected = a, r
			row.IconColor = "main-dropzone"
			row.MatchesExpected = a == wA && r == wR
		} else {
			d := ctrl.Drop(ev.Files)
			a, r := len(d.Accepted), len(d.Rejected)
			row.Outcome = outcomeOf(a, r) // 宽松规则下永远是 accept（除非空批）
			row.Accepted, row.Rejected = a, r
			row.IconColor = string(d.Color)
			// 用主窗口权威规则回查这批"已交付"路径，找出误投放。
			row.MisDelivered = auth.Parse(d.Accepted).Rejected
			row.MatchesExpected = a == wA && r == wR && len(row.MisDelivered) == 0
		}
		rows = append(rows, row)
	}

	misMain := auditSink(mainSink, auth)
	misTray := auditSink(traySink, auth)
	misAll := append(append([]string{}, misMain...), misTray...)
	nr := countNoResponse(rows)

	return VariantReport{
		Key:                  "registered-divergent",
		Name:                 "注册托盘但规则与主窗口分叉（反面对照）",
		Description:          "托盘已注册所以有响应，但托盘侧用全接收规则与独立 Sink；按主窗口权威规则审计交付",
		TrayRegistered:       true,
		RulesAligned:         false,
		RulesFingerprint:     auth.Fingerprint(),
		TrayRulesFingerprint: trayReg.RulesFingerprint,
		Events:               len(corpus),
		NoResponseEvents:     nr,
		NoResponseRate:       float64(nr) / float64(len(corpus)),
		AcceptedFiles:        sumAccepted(rows),
		RejectedFiles:        sumRejected(rows),
		MisDeliveredFiles:    len(misAll),
		MisDeliveredEvents:   misEventCount(rows),
		Rows:                 rows,
		Registrations:        reg.Registrations(),
	}
}

func sumAccepted(rows []Row) int {
	n := 0
	for _, r := range rows {
		n += r.Accepted
	}
	return n
}

func sumRejected(rows []Row) int {
	n := 0
	for _, r := range rows {
		n += r.Rejected
	}
	return n
}

// checkPairParity 核对修复版中每个批次的主窗口行与托盘行判定计数完全一致。
func checkPairParity(v VariantReport) (bool, []string) {
	mainByBatch := map[string]Row{}
	trayByBatch := map[string]Row{}
	for _, r := range v.Rows {
		switch r.Surface {
		case string(SurfaceMainWindow):
			mainByBatch[r.Batch] = r
		case string(SurfaceTrayIcon):
			trayByBatch[r.Batch] = r
		}
	}
	var mismatches []string
	batches := corpusBatches()
	ids := make([]string, 0, len(batches))
	for _, b := range batches {
		ids = append(ids, b.ID)
	}
	sort.Strings(ids)
	for _, id := range ids {
		m, ok1 := mainByBatch[id]
		t, ok2 := trayByBatch[id]
		if !ok1 || !ok2 {
			mismatches = append(mismatches, id+": 配对行缺失")
			continue
		}
		if m.Accepted != t.Accepted || m.Rejected != t.Rejected {
			mismatches = append(mismatches, id+": 主窗口/托盘判定不一致")
		}
	}
	return len(mismatches) == 0, mismatches
}

// Variant 返回报告中指定 key 的版本（测试用）。
func (r *Report) Variant(key string) *VariantReport {
	for i := range r.Variants {
		if r.Variants[i].Key == key {
			return &r.Variants[i]
		}
	}
	return nil
}
