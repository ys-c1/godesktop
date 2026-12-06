package dropzone

import (
	"testing"

	"godesktop/internal/pathdecode"
)

func TestParseCaseInsensitive(t *testing.T) {
	v := Parse([]string{"/a/IMG.PNG", "/a/x.exe"}, []string{".png", ".jpg"})
	if len(v.Accepted) != 1 || len(v.Rejected) != 1 {
		t.Fatalf("判定不对：%+v", v)
	}
}

// 拖放入口走统一解码：GBK 字节进，中文路径出，判定仍然按扩展名工作。
func TestParseRawDecodesGBK(t *testing.T) {
	sys := pathdecode.FromCodePage(936)
	pathdecode.WithSystem(sys, func() {
		rawOK, err := sys.Encode("C:/Users/张三/会议纪要.docx")
		if err != nil {
			t.Fatal(err)
		}
		rawBad, err := sys.Encode("C:/Users/张三/截图.png")
		if err != nil {
			t.Fatal(err)
		}
		v := ParseRaw([]string{rawOK, rawBad}, []string{".docx"})
		if len(v.Accepted) != 1 || len(v.Rejected) != 1 {
			t.Fatalf("判定不对：%+v", v)
		}
		if v.Accepted[0] != "C:/Users/张三/会议纪要.docx" {
			t.Fatalf("接收路径应为解码后的中文：%q", v.Accepted[0])
		}
		if v.Rejected[0] != "C:/Users/张三/截图.png" {
			t.Fatalf("拒绝路径应为解码后的中文：%q", v.Rejected[0])
		}
		for _, p := range append(v.Accepted, v.Rejected...) {
			if p == "" || containsQuestionMark(p) {
				t.Fatalf("路径不应含问号或为空：%q", p)
			}
		}
	})
}

func containsQuestionMark(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] == '?' {
			return true
		}
	}
	return false
}

func TestHeadAllowed(t *testing.T) {
	if !HeadAllowed([]byte{0x89, 'P', 'N', 'G'}, []byte{0x89, 'P', 'N', 'G'}) {
		t.Fatal("文件头应匹配")
	}
	if HeadAllowed([]byte{0x89}, []byte{0x89, 'P'}) {
		t.Fatal("长度不足应拒绝")
	}
}

func TestDepth(t *testing.T) {
	if !DepthOK("a/b", 2) || DepthOK("a/b/c", 2) {
		t.Fatal("深度判定不对")
	}
}

func TestHoverThrottle(t *testing.T) {
	h, err := NewHover(2)
	if err != nil {
		t.Fatal(err)
	}
	if h.Event(true) {
		t.Fatal("第一次被节流，不应变化")
	}
	if !h.Event(true) {
		t.Fatal("第二次应变化")
	}
	if !h.Inside() {
		t.Fatal("应处于悬停")
	}
}
