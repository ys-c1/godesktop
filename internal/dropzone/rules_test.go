package dropzone

import (
	"path/filepath"
	"testing"
)

func TestDefaultRulesFingerprintStable(t *testing.T) {
	r1 := DefaultRules()
	r2 := DefaultRules()
	if r1.Fingerprint() != r2.Fingerprint() {
		t.Fatalf("默认规则指纹应稳定：%s vs %s", r1.Fingerprint(), r2.Fingerprint())
	}
	if r1.Fingerprint() == NewRules([]string{".png"}).Fingerprint() {
		t.Fatal("不同白名单的指纹不应相同")
	}
	if !r1.AllowsExt(".PNG") || !r1.AllowsExt(".pdf") {
		t.Fatal("默认白名单应大小写不敏感地包含 png/pdf")
	}
	if r1.AllowsExt(".exe") {
		t.Fatal("默认白名单不应包含 exe")
	}
}

func TestRulesParseUsesSharedFunction(t *testing.T) {
	r := DefaultRules()
	v := r.Parse([]string{"a/IMG.PNG", "b/x.exe", "c/photo.png.exe"})
	if len(v.Accepted) != 1 || v.Accepted[0] != "a/IMG.PNG" {
		t.Fatalf("只应接受大写 PNG：%+v", v.Accepted)
	}
	if len(v.Rejected) != 2 {
		t.Fatalf("exe 与双扩展名伪装都应拒绝：%+v", v.Rejected)
	}
	// 双扩展名陷阱：filepath.Ext 取最后一段，photo.png.exe 的扩展名是 .exe。
	if r.AllowsExt(filepath.Ext("tmp/photo.png.exe")) {
		t.Fatal("photo.png.exe 的真实扩展名是 .exe，不得被 .png 后缀伪装骗过")
	}
}

func TestWildcardAllowsAll(t *testing.T) {
	r := NewRules([]string{"*"})
	v := r.Parse([]string{"setup.exe", "README", "a.bat"})
	if len(v.Accepted) != 3 || len(v.Rejected) != 0 {
		t.Fatalf("通配规则应全接收：%+v", v)
	}
	// 包级 Parse 同样支持 "*"。
	v2 := Parse([]string{"x.xyz"}, []string{"*"})
	if len(v2.Accepted) != 1 {
		t.Fatalf("包级 Parse 通配应全接收：%+v", v2)
	}
}

func TestPipelineDeliversOnlyAcceptedAndRecordsBatch(t *testing.T) {
	sink := NewRecordingSink()
	p := NewPipeline(DefaultRules(), sink)
	rec := p.Handle(SourceTrayIcon, []string{"a.png", "b.exe", "c.PDF"})
	if len(rec.Verdict.Accepted) != 2 || len(rec.Verdict.Rejected) != 1 {
		t.Fatalf("管线判定不对：%+v", rec.Verdict)
	}
	if sink.Count() != 2 {
		t.Fatalf("sink 只应收到 2 个接受文件，实得 %d", sink.Count())
	}
	ds := sink.Deliveries()
	if len(ds) != 1 || ds[0].Source != SourceTrayIcon || len(ds[0].Paths) != 2 {
		t.Fatalf("应一次交付整批 Accepted：%+v", ds)
	}
	if len(p.Records()) != 1 || p.Records()[0].Seq != 1 {
		t.Fatal("管线应落一条带序号记录")
	}
}

func TestPipelineNilRulesAndSink(t *testing.T) {
	p := NewPipeline(nil, nil)
	if p.Rules() == nil {
		t.Fatal("nil 规则应回退默认规则")
	}
	rec := p.Handle(SourceMainWindow, []string{"a.png"})
	if len(rec.Verdict.Accepted) != 1 || len(rec.Delivered) != 0 {
		t.Fatal("nil sink 时只判定不交付")
	}
}

func TestRulesHeadCheck(t *testing.T) {
	r := DefaultRules()
	png := []byte{0x89, 'P', 'N', 'G', 0x0D, 0x0A, 0x1A, 0x0A, 0, 0}
	if !r.HeadOK(".png", png) {
		t.Fatal("PNG 文件头应通过双判定")
	}
	if r.HeadOK(".png", []byte("not-a-png")) {
		t.Fatal("伪造 PNG 头应失败")
	}
	if !r.HeadOK(".unknown", []byte("whatever")) {
		t.Fatal("未配置魔数的扩展名不做头判定，应放行到扩展名规则")
	}
}
