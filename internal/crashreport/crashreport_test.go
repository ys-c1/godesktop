package crashreport

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// repoRootForTest 从测试文件位置（internal/crashreport）上溯到模块根。
func repoRootForTest(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("无法定位测试文件")
	}
	root := FindRepoRoot(filepath.Dir(file))
	if root == "" {
		t.Fatal("未找到 godesktop go.mod")
	}
	return root
}

func TestCensusIs41Of100(t *testing.T) {
	raw := Sample()
	red, audit := Sanitize(raw, DefaultOptions())
	c := BuildCensus(raw, red)

	if c.Total != 100 {
		t.Fatalf("台账字段数 = %d， want 100", c.Total)
	}
	if c.Sensitive != 41 {
		t.Fatalf("敏感字段数 = %d， want 41", c.Sensitive)
	}
	if c.Ratio != 0.41 {
		t.Fatalf("占比 = %.4f， want 0.4100", c.Ratio)
	}
	if !strings.Contains(c.Headline, "41.0%") {
		t.Fatalf("头条应含 41.0%%：%s", c.Headline)
	}
	// 更细的叶子审计：敏感绝对数同样是 41。
	if audit.TotalLeaves != 183 || audit.SensitiveLeaves != 41 {
		t.Fatalf("叶子审计 = %d 总 / %d 敏感， want 183/41", audit.TotalLeaves, audit.SensitiveLeaves)
	}
}

func TestRawSampleActuallyLeaks(t *testing.T) {
	raw := Sample()
	b, _ := marshalJSON(raw)
	s := string(b)
	for _, want := range []string{"/home/ys", "ys-c1@example.com", "ghp_a1b2", "GODESKTOP"} {
		if !strings.Contains(s, want) {
			t.Fatalf("原始样本应包含泄漏线索 %q", want)
		}
	}
	if raw.Device.Username != "ys" {
		t.Fatalf("样本用户名应为 ys，实为 %q", raw.Device.Username)
	}
}

func TestSanitizeZeroResidualAndKeepsOriginal(t *testing.T) {
	raw := Sample()
	opt := DefaultOptions()
	opt.ProjectRoots = []string{repoRootForTest(t)}
	red, audit := Sanitize(raw, opt)

	if raw.Device.Username != "ys" || raw.Paths.WorkingDir != sampleRepo {
		t.Fatal("Sanitize 不得修改原始报告")
	}
	if audit.ResidualSensitive != 0 {
		t.Fatalf("脱敏后仍有 %d 个敏感叶子", audit.ResidualSensitive)
	}
	if len(audit.ResidualLeakHits) != 0 {
		t.Fatalf("脱敏后仍有泄漏命中：%+v", audit.ResidualLeakHits)
	}
	rb, _ := marshalJSON(red)
	rs := string(rb)
	for _, leak := range []string{"/home/ys", "ys-c1", "ghp_a1b2", "172.28.16.42", "example.com"} {
		if strings.Contains(rs, leak) {
			t.Fatalf("脱敏版仍含 %q", leak)
		}
	}
	// 定位线索必须在。
	if !strings.Contains(rs, "internal/window/window.go") || !strings.Contains(rs, sampleSHA) {
		t.Fatal("脱敏版丢失模块相对坐标或构建 SHA")
	}
	if !strings.Contains(rs, `"version": "1.2.0"`) {
		t.Fatal("模块/应用版本必须保留")
	}
}

func TestPreviewPassesOnSanitizedSample(t *testing.T) {
	raw := Sample()
	red, audit := Sanitize(raw, DefaultOptions())
	pr := Preview(raw, red, audit)
	if !pr.OK {
		for _, r := range pr.BlockReasons {
			t.Log("block:", r)
		}
		t.Fatal("规范样本脱敏后预览应通过")
	}
	if pr.FrameCountBefore != 12 || pr.FrameCountAfter != 12 {
		t.Fatalf("帧计数异常：%d -> %d", pr.FrameCountBefore, pr.FrameCountAfter)
	}
}

func TestPreviewCatchesWipedFrame(t *testing.T) {
	// 模拟错误脱敏把栈帧函数/行号抹掉：闸门必须失败并给出原因。
	raw := Sample()
	red, audit := Sanitize(raw, DefaultOptions())
	red.Threads[0].Frames[1].Function = ""
	red.Threads[0].Frames[1].Line = 0
	pr := Preview(raw, red, audit)
	if pr.OK {
		t.Fatal("栈帧被抹掉时预览必须不通过")
	}
	if len(pr.BlockReasons) == 0 {
		t.Fatal("应给出阻止上传的原因")
	}
}

func TestPreservationZeroPrecisionLoss(t *testing.T) {
	raw := Sample()
	_, audit := Sanitize(raw, DefaultOptions())
	p := audit.Preservation
	if p.FramesRaw != 12 || p.FramesRedacted != 12 {
		t.Fatalf("帧保留数异常：%d/%d", p.FramesRedacted, p.FramesRaw)
	}
	if p.FunctionsKept != 12 || p.LinesKept != 12 || p.CoordinatesKept != 12 || p.OffsetsKept != 12 {
		t.Fatalf("定位轴保留不全：func=%d line=%d coord=%d offset=%d",
			p.FunctionsKept, p.LinesKept, p.CoordinatesKept, p.OffsetsKept)
	}
	if p.ModuleVersionsKept != 2 || p.ModulesRaw != 2 {
		t.Fatalf("模块版本保留异常：%d/%d", p.ModuleVersionsKept, p.ModulesRaw)
	}
	if p.SourcePrecisionBefore != 1 || p.SourcePrecisionAfter != 1 {
		t.Fatalf("源码定位分应保持 1.0：%.3f -> %.3f", p.SourcePrecisionBefore, p.SourcePrecisionAfter)
	}
}

func TestVerifyFramesResolveOnDisk(t *testing.T) {
	root := repoRootForTest(t)
	raw := Sample()
	opt := DefaultOptions()
	opt.ProjectRoots = []string{root}
	red, _ := Sanitize(raw, opt)
	checks := VerifyFrames(red, Roots{RepoRoot: root})
	if len(checks) != 12 {
		t.Fatalf("应核对 12 帧，实为 %d", len(checks))
	}
	for _, c := range checks {
		if !c.OK {
			t.Errorf("坐标核对未通过 %s coord=%s resolved=%s exists=%v lineRange=%v func=%v note=%s",
				c.Ref, c.Coordinate, c.ResolvedPath, c.Exists, c.LineInRange, c.FunctionFound, c.Note)
		}
	}
	// 关键锚点：window.Open 第 51 行（标题赋值）必须命中真实文件。
	var found bool
	for _, c := range checks {
		if strings.Contains(c.Ref, "frames[1].file") && strings.Contains(c.Coordinate, "window.go") {
			found = c.Line == 51 && c.FunctionFound
		}
	}
	if !found {
		t.Fatal("window.go:51 锚点未核对通过")
	}
}

func TestWriteEvidenceArtifacts(t *testing.T) {
	dir := t.TempDir()
	root := repoRootForTest(t)
	ev, sum, err := WriteEvidence(dir, DefaultOptions(), Roots{RepoRoot: root})
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{
		"crashdump.raw.json", "crashdump.redacted.json", "field-census.json",
		"field-census.csv", "results.json", "preview.txt", "REPORT.md",
	} {
		p := filepath.Join(dir, name)
		if st, err := os.Stat(p); err != nil || st.Size() == 0 {
			t.Errorf("产物缺失或为空：%s (%v)", name, err)
		}
	}
	if !ev.GateOK || sum.LocationsOK != sum.LocationsTotal {
		t.Fatalf("证据自检应全过：gate=%v locations=%d/%d", ev.GateOK, sum.LocationsOK, sum.LocationsTotal)
	}
	md, err := os.ReadFile(filepath.Join(dir, "REPORT.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(md), "41.0%") || !strings.Contains(string(md), "字段台账 100 项，其中敏感字段 41 项") {
		t.Fatal("REPORT.md 必须包含 41.0% 与台账 100/41 的结论")
	}
	prev, _ := os.ReadFile(filepath.Join(dir, "preview.txt"))
	if !strings.Contains(string(prev), "[PASS]") {
		t.Fatal("preview.txt 应包含 PASS 检查项")
	}
}
