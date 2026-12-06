package handoff

import (
	"reflect"
	"testing"
)

func TestParseArgsClassification(t *testing.T) {
	// --verbose 是未知选项（位于 -- 之前）：不进 Paths，但完整保留在 Argv。
	got := ParseArgs([]string{"--new-window", "--verbose", "/data/a.pdf", "godesktop://open?path=/b.pdf", "--", "-odd-name.png"}, "/home/ys")
	if got.CWD != "/home/ys" {
		t.Fatalf("CWD 未携带: %q", got.CWD)
	}
	if got.Action != ActionNewWindow {
		t.Fatalf("Action 应为 new-window，实为 %q", got.Action)
	}
	// "--" 之后的 -odd-name.png 必须作为路径；--verbose 是未知选项不入路径。
	wantPaths := []string{"/data/a.pdf", "-odd-name.png"}
	if !reflect.DeepEqual(got.Paths, wantPaths) {
		t.Fatalf("Paths 解析错: got=%v want=%v", got.Paths, wantPaths)
	}
	wantURIs := []string{"godesktop://open?path=/b.pdf"}
	if !reflect.DeepEqual(got.URIs, wantURIs) {
		t.Fatalf("URIs 解析错: %v", got.URIs)
	}
	if len(got.Argv) != 6 || got.Argv[0] != "--new-window" || got.Argv[1] != "--verbose" || got.Argv[5] != "-odd-name.png" {
		t.Fatalf("Argv 必须完整保真: %v", got.Argv)
	}
	if got.ID == "" {
		t.Fatal("请求必须带 ID")
	}
}

func TestParseArgsDefaultsAndActions(t *testing.T) {
	if r := ParseArgs([]string{"report.pdf"}, "/d"); r.Action != ActionOpen || len(r.Paths) != 1 {
		t.Fatalf("默认应 open 且保留相对路径: %+v", r)
	}
	if r := ParseArgs([]string{"--activate"}, "/d"); r.Action != ActionActivate {
		t.Fatalf("--activate 解析错: %+v", r)
	}
	if r := ParseArgs([]string{"--new-window=x"}, "/d"); r.Action != ActionNewWindow {
		t.Fatalf("= 形式标志解析错: %+v", r)
	}
	if r := ParseArgs(nil, "/d"); r.Action != ActionOpen || len(r.Paths) != 0 {
		t.Fatalf("无参数应为 open/空路径: %+v", r)
	}
}

func TestResolvePathCWD(t *testing.T) {
	if got := ResolvePath("/cwd", "/abs/a.pdf"); got != "/abs/a.pdf" {
		t.Fatalf("绝对路径不应拼 CWD: %q", got)
	}
	if got := ResolvePath("/data/docs", "report.pdf"); got != "/data/docs/report.pdf" {
		t.Fatalf("相对路径应按 CWD 解析: %q", got)
	}
	if got := ResolvePath("", "report.pdf"); got != "report.pdf" {
		t.Fatalf("CWD 缺失时只能退回裸相对路径: %q", got)
	}
}

func TestStripGlobalFlags(t *testing.T) {
	rest, jsonOut, ms := StripGlobalFlags([]string{"--json", "--handoff-timeout-ms=500", "--new-window", "/a.pdf"})
	if !jsonOut || ms != 500 {
		t.Fatalf("全局标志解析错 json=%v ms=%d", jsonOut, ms)
	}
	want := []string{"--new-window", "/a.pdf"}
	if !reflect.DeepEqual(rest, want) {
		t.Fatalf("剥离后剩余参数错: %v", rest)
	}
	rest2, _, ms2 := StripGlobalFlags([]string{"--handoff-timeout-ms", "300", "/b"})
	if ms2 != 300 || !reflect.DeepEqual(rest2, []string{"/b"}) {
		t.Fatalf("空格形式超时标志解析错: %+v", rest2)
	}
}
