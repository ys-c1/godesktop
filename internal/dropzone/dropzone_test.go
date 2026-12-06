package dropzone

import "testing"

func TestParseCaseInsensitive(t *testing.T) {
	v := Parse([]string{"/a/IMG.PNG", "/a/x.exe"}, []string{".png", ".jpg"})
	if len(v.Accepted) != 1 || len(v.Rejected) != 1 {
		t.Fatalf("判定不对：%+v", v)
	}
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
