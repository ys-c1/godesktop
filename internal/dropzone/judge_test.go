package dropzone

import "testing"

func pngMagic() []byte { return []byte{0x89, 'P', 'N', 'G'} }

func TestJudgePipelineOrderAndReasons(t *testing.T) {
	c := Criteria{AllowExt: []string{".png"}, MaxDepth: 4, Magic: pngMagic()}
	heads := map[string][]byte{
		"/ok/a.PNG": pngMagic(),
	}
	paths := []string{
		"/ok/a.PNG",           // 全过（扩展名大小写不敏感）
		"/x/b.exe",            // 扩展名关
		"/a/b/c/d/e/deep.png", // 深度关（6 段 > 4）
		"/nohead/c.png",       // 缺文件头
		"/badhead/d.png",      // 文件头不匹配
	}
	heads["/badhead/d.png"] = []byte{0xFF, 0xD8, 0xFF, 0xE0}

	v := Judge(c, paths, heads)
	if len(v.Accepted) != 1 || v.Accepted[0] != "/ok/a.PNG" {
		t.Fatalf("应只接受 /ok/a.PNG：%+v", v.Accepted)
	}
	wantCode := map[string]string{
		"/x/b.exe":            CodeExtRejected,
		"/a/b/c/d/e/deep.png": CodeDepthRejected,
		"/nohead/c.png":       CodeMagicMissing,
		"/badhead/d.png":      CodeMagicMismatch,
	}
	wantReason := map[string]string{
		"/x/b.exe":            ReasonExtRejected,
		"/a/b/c/d/e/deep.png": ReasonDepthRejected,
		"/nohead/c.png":       ReasonMagicMissing,
		"/badhead/d.png":      ReasonMagicMismatch,
	}
	if len(v.Rejected) != 4 {
		t.Fatalf("应拒绝 4 个：%v", v.Rejected)
	}
	for p, code := range wantCode {
		if v.Code[p] != code {
			t.Fatalf("%s 故障码应为 %s，实为 %s（%+v）", p, code, v.Code[p], v)
		}
		if v.Reason[p] != wantReason[p] {
			t.Fatalf("%s 文案应为 %q，实为 %q", p, wantReason[p], v.Reason[p])
		}
	}
}

func TestJudgeDepthUnlimitedAndNoMagic(t *testing.T) {
	c := Criteria{AllowExt: []string{".png"}, MaxDepth: -1}
	v := Judge(c, []string{"/a/b/c/d/e/f/g.png"}, nil)
	if len(v.Accepted) != 1 {
		t.Fatalf("MaxDepth=-1 应不检查深度：%+v", v)
	}
}

func TestCriteriaValidate(t *testing.T) {
	if err := (Criteria{AllowExt: []string{".png", ".JPG"}}).Validate(); err != nil {
		t.Fatalf("合法条件不应报错：%v", err)
	}
	if err := (Criteria{AllowExt: []string{"png"}}).Validate(); err == nil {
		t.Fatal("不带点的扩展名应报错")
	}
	if err := (Criteria{MaxDepth: -2}).Validate(); err == nil {
		t.Fatal("MaxDepth<-1 应报错")
	}
}

func TestJudgeKeepsLegacyParseBehavior(t *testing.T) {
	// 既有 Parse 入口的行为不变。
	v := Parse([]string{"/a/IMG.PNG", "/a/x.exe"}, []string{".png", ".jpg"})
	if len(v.Accepted) != 1 || len(v.Rejected) != 1 || v.Reason["/a/x.exe"] != ReasonExtRejected {
		t.Fatalf("旧 Parse 行为被改变：%+v", v)
	}
}
