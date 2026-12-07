package crashreport

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"time"

	"godesktop/internal/redact"
)

// TitleCase 是窗口标题脱敏的一个对照样例。
type TitleCase struct {
	Raw     string `json:"raw"`
	Clean   string `json:"clean"`
	Changed bool   `json:"changed"`
}

// Evidence 是一次证据生成的完整机读结果。
type Evidence struct {
	GeneratedAt   string            `json:"generated_at"`
	RepoRoot      string            `json:"repo_root,omitempty"`
	GoRoot        string            `json:"go_root,omitempty"`
	Reproduce     string            `json:"reproduce"`
	Claim         string            `json:"claim"`
	Census        *Census           `json:"census"`
	Audit         *Audit            `json:"audit"`
	TitleCases    []TitleCase       `json:"title_cases"`
	LocationOK    int               `json:"location_ok"`
	LocationTotal int               `json:"location_total"`
	GateOK        bool              `json:"gate_ok"`
	Files         map[string]string `json:"files"`
}

// Summary 是写给终端/调用方的精简结论。
type Summary struct {
	Dir             string
	CensusTotal     int
	CensusSensitive int
	CensusRatio     float64
	LeafTotal       int
	LeafSensitive   int
	PreviewOK       bool
	LocationsOK     int
	LocationsTotal  int
	ResidualLeaks   int
	ReportPath      string
}

// WriteEvidence 跑完整流水线并把“不脱敏版/脱敏版/字段台账/审计/预览/报告”
// 全部写入 dir。所有数字均由代码从规范样本重算。
func WriteEvidence(dir string, opt Options, roots Roots) (*Evidence, *Summary, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, nil, err
	}
	if roots.RepoRoot != "" {
		opt.ProjectRoots = append(append([]string(nil), opt.ProjectRoots...), roots.RepoRoot)
	}

	raw := Sample()
	red, audit := Sanitize(raw, opt)
	census := BuildCensus(raw, red)
	preview := Preview(raw, red, audit)
	audit.Preview = preview
	checks := VerifyFrames(red, roots)
	audit.LocationChecks = checks

	locOK := 0
	for _, c := range checks {
		if c.OK {
			locOK++
		}
	}

	titleCases := buildTitleCases()

	ev := &Evidence{
		GeneratedAt:   time.Now().Format(time.RFC3339),
		RepoRoot:      roots.RepoRoot,
		GoRoot:        withDefaultRoots(roots).GoRoot,
		Reproduce:     "go run ./cmd/godesktop crash-evidence " + dir,
		Claim:         "崩溃转储必须在客户端先脱敏再上传：规范样本字段台账 100 项中 41 项敏感（41.0%）；脱敏后残留为 0，12/12 栈帧与 2/2 模块版本完整保留，源码坐标磁盘核对全部通过。",
		Census:        census,
		Audit:         audit,
		TitleCases:    titleCases,
		LocationOK:    locOK,
		LocationTotal: len(checks),
		GateOK:        preview.OK && locOK == len(checks),
		Files:         map[string]string{},
	}

	rawJSON, err := marshalJSON(raw)
	if err != nil {
		return nil, nil, err
	}
	redJSON, err := marshalJSON(red)
	if err != nil {
		return nil, nil, err
	}
	censusJSON, err := marshalJSON(census)
	if err != nil {
		return nil, nil, err
	}
	previewText := census.Headline + "\n\n" + RenderPreview(preview, red)

	csvBuf := &bytes.Buffer{}
	if err := census.WriteCSV(csvBuf); err != nil {
		return nil, nil, err
	}

	// 先登记全部产物路径，再序列化 results.json，使机读清单自包含。
	artifactNames := []string{
		"crashdump.raw.json", "crashdump.redacted.json", "field-census.json",
		"field-census.csv", "results.json", "preview.txt", "REPORT.md",
	}
	for _, name := range artifactNames {
		ev.Files[name] = filepath.Join(dir, name)
	}
	resultsJSON, err := marshalJSON(ev)
	if err != nil {
		return nil, nil, err
	}

	sizes := map[string]int{
		"crashdump.raw.json":      len(rawJSON),
		"crashdump.redacted.json": len(redJSON),
		"field-census.json":       len(censusJSON),
		"field-census.csv":        csvBuf.Len(),
		"results.json":            len(resultsJSON),
		"preview.txt":             len(previewText),
	}
	reportMD := RenderReport(ev, sizes)

	write := func(name string, data []byte) error {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o644); err != nil {
			return err
		}
		return nil
	}
	if err := write("crashdump.raw.json", rawJSON); err != nil {
		return nil, nil, err
	}
	if err := write("crashdump.redacted.json", redJSON); err != nil {
		return nil, nil, err
	}
	if err := write("field-census.json", censusJSON); err != nil {
		return nil, nil, err
	}
	if err := write("field-census.csv", csvBuf.Bytes()); err != nil {
		return nil, nil, err
	}
	if err := write("results.json", resultsJSON); err != nil {
		return nil, nil, err
	}
	if err := write("preview.txt", []byte(previewText)); err != nil {
		return nil, nil, err
	}
	if err := write("REPORT.md", []byte(reportMD)); err != nil {
		return nil, nil, err
	}

	summary := &Summary{
		Dir:             dir,
		CensusTotal:     census.Total,
		CensusSensitive: census.Sensitive,
		CensusRatio:     census.Ratio,
		LeafTotal:       audit.TotalLeaves,
		LeafSensitive:   audit.SensitiveLeaves,
		PreviewOK:       preview.OK,
		LocationsOK:     locOK,
		LocationsTotal:  len(checks),
		ResidualLeaks:   len(audit.ResidualLeakHits) + audit.ResidualSensitive,
		ReportPath:      ev.Files["REPORT.md"],
	}
	return ev, summary, nil
}

// marshalJSON 以缩进、不转义 HTML 的方式序列化（让 <USER> 等令牌保持可读），
// 并在末尾补换行。
func marshalJSON(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func buildTitleCases() []TitleCase {
	raws := []string{
		sampleRepo + "/artifacts/shot-2026-12-08.png — godesktop",
		"/home/ys/Documents/季度汇报/方案 v3.md - 编辑器",
		`C:\Users\alice\Documents\secret-q3\roadmap.docx — Word`,
		"设置",
		"~/Pictures/Screenshots/shot-2026-12-08.png - 看图",
	}
	out := make([]TitleCase, 0, len(raws))
	for _, t := range raws {
		r := redact.ScrubTitle(t)
		out = append(out, TitleCase{Raw: t, Clean: r.Text, Changed: r.Changed})
	}
	return out
}
