package intake

import (
	"strings"
	"testing"

	"godesktop/internal/clipboard"
	"godesktop/internal/dropzone"
)

func testChain(t *testing.T) *Chain {
	t.Helper()
	c, err := New(dropzone.Criteria{
		AllowExt: []string{".png"},
		MaxDepth: 4,
		Magic:    []byte{0x89, 'P', 'N', 'G'},
	}, 0)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func pngHead() []byte { return []byte{0x89, 'P', 'N', 'G'} }

// 拖放与粘贴（CF_HDROP）给出同样的文件，必须得到同一判定结果——
// 证明两个入口复用同一条处理链。
func TestDropAndPasteFilesShareChain(t *testing.T) {
	c := testChain(t)
	path := "/home/ys/Pictures/IMG_0001.PNG"
	heads := map[string][]byte{path: pngHead()}

	drop := c.Drop([]string{path}, heads)
	if drop.Route != RouteFiles || !drop.OK || len(drop.Accepted) != 1 {
		t.Fatalf("拖放应接收：%+v", drop)
	}

	cl := clipboard.Read(map[clipboard.Format][]byte{
		clipboard.FormatCFHDROP: clipboard.EncodeHDROP([]string{path}),
	})
	// 粘贴入口从剪贴板解析出同一路径；文件头由平台层探测后经 Request.Heads 注入。
	paste := c.Submit(Request{Origin: OriginPaste, Clip: &cl, Heads: heads})
	if paste.Route != RouteFiles || paste.Branch != BranchRouteFilesNative || !paste.OK {
		t.Fatalf("粘贴文件应与拖放同链接收：%+v", paste)
	}
	if paste.Accepted[0] != path {
		t.Fatalf("粘贴接收路径不对：%v", paste.Accepted)
	}
	if paste.Message == "" || !strings.Contains(paste.Message, "粘贴") {
		t.Fatalf("粘贴汇总文案应带来源称谓：%q", paste.Message)
	}
}

// 资源管理器复制的混合选择：一个合法 PNG、一个 exe。
// 统一链必须部分接收，并为 exe 保留“扩展名不在白名单”原文案，而不是笼统失败。
func TestPasteExplorerMixedKeepsDistinctReason(t *testing.T) {
	c := testChain(t)
	good := `C:\Users\ys\Pictures\IMG_0001.PNG`
	bad := `C:\Users\ys\Desktop\notes.exe`
	cl := clipboard.Read(map[clipboard.Format][]byte{
		clipboard.FormatCFHDROP: clipboard.EncodeHDROP([]string{good, bad}),
	})
	o := c.Submit(Request{
		Origin: OriginPaste, Clip: &cl,
		Heads: map[string][]byte{good: pngHead()},
	})
	if len(o.Accepted) != 1 || o.Accepted[0] != good {
		t.Fatalf("应只接收 PNG：accepted=%v faults=%+v", o.Accepted, o.Faults)
	}
	if len(o.Faults) != 1 || o.Faults[0].Target != bad {
		t.Fatalf("应有一条针对 exe 的故障：%+v", o.Faults)
	}
	f := o.Faults[0]
	if f.Code != Code(dropzone.CodeExtRejected) || f.Message != dropzone.ReasonExtRejected {
		t.Fatalf("扩展名分支文案/码不对：%+v", f)
	}
	if !strings.Contains(o.Message, dropzone.ReasonExtRejected) || !strings.Contains(o.Message, bad) {
		t.Fatalf("汇总文案必须保留专属错误文案与目标：%q", o.Message)
	}
	if o.OK {
		t.Fatal("存在拒绝时 OK 应为 false")
	}
}

// 粘贴纯文本必须走文本分支并回显字数，不能被当成文件。
func TestPastePlainTextRoutesToText(t *testing.T) {
	c := testChain(t)
	o := c.PasteContent(clipboard.Content{Text: "这是一段普通文本"})
	if o.Route != RouteText || o.Branch != BranchTextAccept || !o.OK {
		t.Fatalf("纯文本应走文本接收：%+v", o)
	}
	if o.Text != "这是一段普通文本" || !strings.Contains(o.Message, "已接收 8 字") {
		t.Fatalf("文本内容/字数不对：text=%q msg=%q", o.Text, o.Message)
	}
}

// 陷阱：剪贴板只有 text/plain，但内容是一行行文件路径。
// 旧两套入口的文本分支会把它当散文静默吞掉；统一链必须提升到文件分支。
func TestPasteTextThatIsFileListPromoted(t *testing.T) {
	c := testChain(t)
	p1, p2 := "/home/ys/work/list-1.png", "/home/ys/work/list-2.png"
	o := c.PasteContent(clipboard.Content{Text: p1 + "\n" + p2 + "\n"})
	if o.Route != RouteFilesFromText || o.Branch != BranchRouteFilesFromText {
		t.Fatalf("文本文件列表应提升路由：route=%s branch=%s", o.Route, o.Branch)
	}
	// 未注入文件头时，魔数关给出专属文案（证明仍在同一文件判定链上）。
	if len(o.Faults) != 2 || !o.HasCode(Code(dropzone.CodeMagicMissing)) {
		t.Fatalf("提升后应进入文件三关并报缺文件头：%+v", o.Faults)
	}
	if o.Faults[0].Message != dropzone.ReasonMagicMissing {
		t.Fatalf("应保留文件头分支文案：%+v", o.Faults[0])
	}

	// 注入头部后全部接收。
	o2 := c.Submit(Request{
		Origin: OriginPaste, Text: p1 + "\n" + p2 + "\n",
		Heads: map[string][]byte{p1: pngHead(), p2: pngHead()},
	})
	if !o2.OK || len(o2.Accepted) != 2 {
		t.Fatalf("补齐文件头后应全部接收：%+v", o2.Faults)
	}
}

// 空粘贴必须有显式文案，绝不静默。
func TestEmptyPasteIsExplicit(t *testing.T) {
	c := testChain(t)
	o := c.PasteContent(clipboard.Content{Text: "   \n "})
	if o.Route != RouteEmpty || o.Branch != BranchRouteEmpty || o.OK {
		t.Fatalf("空白载荷应走空分支且不成功：%+v", o)
	}
	if !o.HasCode(CodeEmpty) || o.Message == "" || !strings.Contains(o.Message, "剪贴板为空") {
		t.Fatalf("空粘贴必须给出专属文案：%+v", o)
	}
}

// 文本超长有自己的文案与实际字数/上限，不能报成笼统失败。
func TestTextTooLongHasOwnMessage(t *testing.T) {
	c, err := New(dropzone.Criteria{AllowExt: []string{".png"}}, 10)
	if err != nil {
		t.Fatal(err)
	}
	o := c.PasteContent(clipboard.Content{Text: strings.Repeat("字", 11)})
	if o.Branch != BranchTextRejectTooLong || o.HasCode(CodeTextTooLong) == false {
		t.Fatalf("应命中超长分支：%+v", o)
	}
	if !strings.Contains(o.Message, "共 11 字") || !strings.Contains(o.Message, "上限 10 字") {
		t.Fatalf("超长文案应带实际字数与上限：%q", o.Message)
	}
}

// 深度/文件头不匹配各自保留文案。
func TestFileBranchErrorCopiesPreserved(t *testing.T) {
	c := testChain(t)
	cases := []struct {
		name    string
		req     Request
		code    Code
		message string
		branch  string
	}{
		{
			name: "depth",
			req:  Request{Origin: OriginDrop, Paths: []string{"/a/b/c/d/e/deep.png"}},
			code: Code(dropzone.CodeDepthRejected), message: dropzone.ReasonDepthRejected,
			branch: BranchFileRejectDepth,
		},
		{
			name: "magic-mismatch",
			req: Request{Origin: OriginPaste, Paths: []string{"/tmp/bad.png"},
				Heads: map[string][]byte{"/tmp/bad.png": {0, 1, 2, 3}}},
			code: Code(dropzone.CodeMagicMismatch), message: dropzone.ReasonMagicMismatch,
			branch: BranchFileRejectMagicMismatch,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			o := c.Submit(tc.req)
			if !o.HasCode(tc.code) {
				t.Fatalf("应含码 %s：%+v", tc.code, o.Faults)
			}
			if o.Faults[0].Message != tc.message {
				t.Fatalf("文案应保留为 %q，实为 %q", tc.message, o.Faults[0].Message)
			}
			if CodeBranch(string(tc.code)) != tc.branch {
				t.Fatalf("故障码到分支映射不对：%s -> %s", tc.code, CodeBranch(string(tc.code)))
			}
		})
	}
}

// 键盘/无障碍入口同样走链。
func TestKeyboardEntryUsesSameChain(t *testing.T) {
	c := testChain(t)
	o := c.KeyboardFiles([]string{"/home/ys/kb.png"}, map[string][]byte{"/home/ys/kb.png": pngHead()})
	if o.Origin != OriginKeyboard || o.Route != RouteFiles || !o.OK {
		t.Fatalf("键盘入口应复用同链：%+v", o)
	}
}

// 分支清单是分支数核对的事实源：数量稳定、ID 唯一、CodeBranch 全覆盖。
func TestBranchInventoryStableAndMapped(t *testing.T) {
	bs := BranchInventory()
	if len(bs) != BranchCount() || BranchCount() != 11 {
		t.Fatalf("分支数应为 11，清单 %d / Count %d", len(bs), BranchCount())
	}
	seen := map[string]bool{}
	for _, b := range bs {
		if b.ID == "" || b.Description == "" {
			t.Fatalf("分支信息不完整：%+v", b)
		}
		if seen[b.ID] {
			t.Fatalf("分支 ID 重复：%s", b.ID)
		}
		seen[b.ID] = true
	}
	for _, code := range []string{
		dropzone.CodeExtRejected, dropzone.CodeDepthRejected,
		dropzone.CodeMagicMissing, dropzone.CodeMagicMismatch,
		string(CodeTextTooLong), string(CodeEmpty),
	} {
		if CodeBranch(code) == "" || !seen[CodeBranch(code)] {
			t.Fatalf("故障码 %s 未映射到登记分支", code)
		}
	}
}

func TestNewRejectsBadCriteria(t *testing.T) {
	if _, err := New(dropzone.Criteria{AllowExt: []string{"no-dot"}}, 0); err == nil {
		t.Fatal("非法 Criteria 应报错")
	}
	if _, err := New(dropzone.Criteria{}, 0); err != nil {
		t.Fatalf("空条件应可用（等于不限制扩展名？——白名单为空会全拒，但构造不报错）：%v", err)
	}
	if _, err := New(dropzone.Criteria{}, -1); err == nil {
		t.Fatal("MaxTextChars=-1 应报错")
	}
}

func TestPasteReaderAdapter(t *testing.T) {
	c := testChain(t)
	r := clipboard.MemReader{Content: clipboard.Content{Text: "reader 来的文本"}}
	o, err := c.Paste(r)
	if err != nil {
		t.Fatal(err)
	}
	if o.Route != RouteText || o.Text != "reader 来的文本" {
		t.Fatalf("Paste(reader) 适配器不对：%+v", o)
	}
}
