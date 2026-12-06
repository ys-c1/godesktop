package openmenu

import (
	"testing"

	"godesktop/internal/model"
	"godesktop/internal/pathdecode"
)

func TestOpenRaw(t *testing.T) {
	var opened []string
	e, err := New(func(p string) error { opened = append(opened, p); return nil })
	if err != nil {
		t.Fatal(err)
	}
	e.System = pathdecode.FromCodePage(936)
	want := "C:/Users/张三/文档/会议纪要.docx"
	raw, err := e.System.Encode(want)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.OpenRaw(raw); err != nil {
		t.Fatal(err)
	}
	if len(opened) != 1 || opened[0] != want {
		t.Fatalf("打开回调应拿到解码后的中文路径：%v", opened)
	}
}

func TestOpenRawEmptyAndNilOpener(t *testing.T) {
	if _, err := New(nil); err != model.ErrBadOption {
		t.Fatalf("空回调应报参数非法，实为 %v", err)
	}
	e, _ := New(func(string) error { return nil })
	if err := e.OpenRaw(""); err != model.ErrBadOption {
		t.Fatalf("空路径应报参数非法，实为 %v", err)
	}
}

// 与拖放入口同一份解码：同一个原始字节串，两处必须给出同一结果。
func TestOpenRawMatchesProcessDefault(t *testing.T) {
	want := "/home/zw/文档/预算表.xlsx"
	raw, err := pathdecode.FromCodePage(936).Encode(want)
	if err != nil {
		t.Fatal(err)
	}
	pathdecode.WithSystem(pathdecode.FromCodePage(936), func() {
		e, _ := New(func(string) error { return nil })
		if got := e.Decoded(raw); got != want {
			t.Fatalf("菜单入口应走进程默认解码：want %q got %q", want, got)
		}
	})
}
