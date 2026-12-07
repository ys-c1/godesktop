package clipboard

import (
	"bytes"
	"testing"
)

func TestParseURIList(t *testing.T) {
	data := []byte("# 这是注释\n\nfile:///home/ys/Pictures/a.PNG\nfile://localhost/home/ys/b.jpg\n")
	got := ParseURIList(data)
	want := []string{"/home/ys/Pictures/a.PNG", "/home/ys/b.jpg"}
	if len(got) != len(want) {
		t.Fatalf("URI 解析数量不对：%v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("第 %d 条应为 %q，实为 %q（全部 %v）", i, want[i], got[i], got)
		}
	}
}

func TestFileURIToPathWindowsDrive(t *testing.T) {
	p, ok := FileURIToPath("file:///C:/Users/ys/Pictures/IMG_0001.PNG")
	if !ok || p != "C:/Users/ys/Pictures/IMG_0001.PNG" {
		t.Fatalf("Windows 盘符 URI 转换不对：%q ok=%v", p, ok)
	}
}

func TestParseGnomeCopied(t *testing.T) {
	data := []byte("copy\nfile:///home/ys/a.png\nfile:///home/ys/b.png\n")
	op, files := ParseGnomeCopied(data)
	if op != "copy" || len(files) != 2 || files[0] != "/home/ys/a.png" {
		t.Fatalf("gnome 格式解析不对：op=%s files=%v", op, files)
	}
	cut := []byte("cut\nfile:///tmp/x\n")
	if op2, fs := ParseGnomeCopied(cut); op2 != "cut" || len(fs) != 1 {
		t.Fatalf("cut 操作解析不对：%s %v", op2, fs)
	}
}

func TestHDROUNDRoundTrip(t *testing.T) {
	paths := []string{`C:\Users\ys\Pictures\IMG_0001.PNG`, `/home/ys/报告.docx`}
	data := EncodeHDROP(paths)
	got, err := ParseHDROP(data)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != len(paths) {
		t.Fatalf("HDROP 往返数量不对：%v", got)
	}
	for i := range paths {
		if got[i] != paths[i] {
			t.Fatalf("HDROP 第 %d 条往返不一致：want %q got %q", i, paths[i], got[i])
		}
	}
}

func TestParseHDROPTruncated(t *testing.T) {
	if _, err := ParseHDROP([]byte{1, 2, 3}); err == nil {
		t.Fatal("过短的 CF_HDROP 应报错")
	}
}

func TestParsePathListPromotion(t *testing.T) {
	got := ParsePathList("/home/ys/a.png\n/home/ys/b.jpg\n")
	if len(got) != 2 || got[0] != "/home/ys/a.png" {
		t.Fatalf("绝对路径列表应被识别：%v", got)
	}
	win := ParsePathList(`C:\Users\ys\a.png` + "\n" + `D:\tmp\b.PNG`)
	if len(win) != 2 {
		t.Fatalf("Windows 路径列表应被识别：%v", win)
	}
	// 混入散文行：保守起见不提升。
	if refs := ParsePathList("请把 /home/ys/a.png 发给我"); refs != nil {
		t.Fatalf("散文不应被当成文件列表：%v", refs)
	}
	if refs := ParsePathList(""); refs != nil {
		t.Fatal("空文本不应解析出文件")
	}
}

func TestReadClassification(t *testing.T) {
	// 1) 资源管理器复制：CF_HDROP 优先，分类为文件。
	exp := Read(map[Format][]byte{
		FormatCFHDROP:   EncodeHDROP([]string{`C:\Users\ys\Desktop\f.PNG`}),
		FormatPlainText: []byte(""),
		FormatURIList:   []byte("file:///should/not/win\n"),
	})
	if Classify(exp) != KindFiles || exp.Source != FormatCFHDROP || exp.FileOrigin != FileOriginNative {
		t.Fatalf("CF_HDROP 应优先：%+v kind=%s", exp, Classify(exp))
	}

	// 2) Linux 文件管理器：uri-list 命中文件。
	lin := Read(map[Format][]byte{FormatURIList: []byte("file:///home/ys/shot.png\n")})
	if Classify(lin) != KindFiles || len(lin.Files) != 1 || lin.Files[0] != "/home/ys/shot.png" {
		t.Fatalf("uri-list 应分类为文件：%+v", lin)
	}

	// 3) 纯文本散文：分类为文本。
	txt := Read(map[Format][]byte{FormatPlainText: []byte("一段普通文字")})
	if Classify(txt) != KindText || txt.FileOrigin != FileOriginPlainText {
		t.Fatalf("散文应分类为文本：%+v", txt)
	}

	// 4) 只有 text/plain，但内容是路径列表：提升为文件（走错分支的陷阱）。
	trap := Read(map[Format][]byte{FormatPlainText: []byte("/home/ys/only-text-list.png\n")})
	if Classify(trap) != KindFiles || trap.FileOrigin != FileOriginTextList || len(trap.Files) != 1 {
		t.Fatalf("文本中的文件列表应提升到文件分支：%+v", trap)
	}

	// 5) 空剪贴板。
	empty := Read(nil)
	if Classify(empty) != KindEmpty {
		t.Fatalf("空剪贴板应为 empty：%+v", empty)
	}
}

func TestMemReader(t *testing.T) {
	r := MemReader{Content: Content{Text: "x"}}
	c, err := r.Read()
	if err != nil || c.Text != "x" {
		t.Fatalf("MemReader 不对：%+v %v", c, err)
	}
}

func TestEncodeHDROPHeaderLayout(t *testing.T) {
	data := EncodeHDROP([]string{"a"})
	// pFiles=20 且 fWide=1。
	if !bytes.Equal(data[0:4], []byte{20, 0, 0, 0}) {
		t.Fatalf("pFiles 头不对：%v", data[0:4])
	}
	if data[16] != 1 {
		t.Fatalf("fWide 应为 1，实为 %d", data[16])
	}
}
