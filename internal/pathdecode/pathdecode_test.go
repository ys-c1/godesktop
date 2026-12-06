package pathdecode

import (
	"strings"
	"testing"
	"unicode/utf8"
)

// 用 GBK 编码造原始字节，避免手抄错字节序列。
func gbk(t *testing.T, s string) string {
	t.Helper()
	raw, err := FromCodePage(936).enc.NewEncoder().String(s)
	if err != nil {
		t.Fatalf("GBK 编码 %q 失败: %v", s, err)
	}
	return raw
}

func TestDecodeGBKChinese(t *testing.T) {
	cases := []string{
		"C:/Users/张三/Documents/会议纪要.docx",
		"/home/zw/文档/2026年度/第三季度/预算表.xlsx",
		"文.txt",
		"图片素材.jpg",
	}
	for _, want := range cases {
		got := FromCodePage(936).Decode(gbk(t, want))
		if got != want {
			t.Fatalf("GBK 解码不对：want %q got %q", want, got)
		}
		if !utf8.ValidString(got) {
			t.Fatalf("解码结果必须是合法 UTF-8：%q", got)
		}
	}
}

// 旧实现会把每个 >=0x80 的字节写成 '?'；新实现一个问号都不留。
func TestDecodeNeverSubstitutesQuestionMarks(t *testing.T) {
	raw := gbk(t, "会议纪要.docx")
	got := FromCodePage(936).Decode(raw)
	if strings.Contains(got, "?") {
		t.Fatalf("解码结果不应含 '?'：%q", got)
	}
	if strings.Count(raw, "?") != 0 && strings.Count(got, "?") > strings.Count(raw, "?") {
		t.Fatalf("不应新增问号：%q", got)
	}
}

func TestDecodeUTF8Idempotent(t *testing.T) {
	inputs := []string{
		"C:/Users/张三/Documents/会议纪要.docx",
		"/home/zw/文档/预算表.xlsx",
		"C:/Users/ys/Documents/report.pdf",
		"café/菜单.txt",
	}
	for _, in := range inputs {
		if got := FromCodePage(936).Decode(in); got != in {
			t.Fatalf("UTF-8 输入被二次转码：want %q got %q", in, got)
		}
		if got := UTF8().Decode(in); got != in {
			t.Fatalf("UTF-8 环境应原样返回：want %q got %q", in, got)
		}
	}
}

// GBK 字节恰好也是合法 UTF-8 的歧义情形（“系统”= CF B5 CD B3 解出希腊字母）。
// 靠字符可信度判定归属，而不是“先到先得”。
func TestDecodeAmbiguousGBKStaysChinese(t *testing.T) {
	for _, want := range []string{"系统", "图片"} {
		raw := gbk(t, want)
		if !utf8.ValidString(raw) {
			t.Fatalf("%q 的 GBK 字节应当是合法 UTF-8（构造用例前提）", want)
		}
		got := FromCodePage(936).Decode(raw)
		if got != want {
			t.Fatalf("歧义字节应判为 GBK：want %q got %q", want, got)
		}
	}
	// 真 UTF-8 的中文路径原样保留，不被系统编码二次转码。
	in := "C:/Users/张三/文档/预算表.xlsx"
	if got := FromCodePage(936).Decode(in); got != in {
		t.Fatalf("可信字符组成的 UTF-8 应保留：want %q got %q", in, got)
	}
}

// 解码失败必须保留原始字节，而不是逐个字节拼 '?'。
func TestDecodeFallbackKeepsRawBytes(t *testing.T) {
	raw := gbk(t, "文档") + string([]byte{0x81, 0x20}) // 0x81 0x20 是非法 GBK
	got := FromCodePage(936).Decode(raw)
	if got == "" {
		t.Fatal("失败回落不应清空路径")
	}
	if strings.HasPrefix(got, "??") {
		t.Fatalf("回落不应拼问号：%q", got)
	}
	if !strings.Contains(got, string([]byte{0x81, 0x20})) {
		t.Fatalf("回落应保留非法字节：%q", got)
	}
}

func TestDecodeUTF8EnvKeepsInvalidBytes(t *testing.T) {
	raw := string([]byte{0xFF, 0xFE, 'a'})
	got := UTF8().Decode(raw)
	if got != raw {
		t.Fatalf("UTF-8 环境下非法字节应原样保留：%q", got)
	}
}

func TestFromCodePage(t *testing.T) {
	cases := map[uint32]string{936: "GBK", 54936: "GB18030", 950: "Big5", 1252: "Windows-1252", 65001: "UTF-8", 0: "UTF-8"}
	for cp, want := range cases {
		if got := FromCodePage(cp).Name(); got != want {
			t.Fatalf("代码页 %d 映射为 %s，期望 %s", cp, got, want)
		}
	}
	// 未知代码页不得猜测编码：按 UTF-8 处理。
	if got := FromCodePage(12345); !got.IsUTF8() {
		t.Fatalf("未知代码页应回落 UTF-8，实为 %s", got.Name())
	}
}

func TestDecodeAllKeepsShape(t *testing.T) {
	if DecodeAll(nil) != nil {
		t.Fatal("nil 输入应返回 nil")
	}
	sys := FromCodePage(936)
	rawOK, err := sys.Encode("文档/a.txt")
	if err != nil {
		t.Fatal(err)
	}
	rawImg, err := sys.Encode("图片.png")
	if err != nil {
		t.Fatal(err)
	}
	WithSystem(sys, func() {
		got := DecodeAll([]string{rawOK, "", rawImg})
		if len(got) != 3 || got[1] != "" || got[0] != "文档/a.txt" || got[2] != "图片.png" {
			t.Fatalf("批量解码结果不对：%q", got)
		}
	})
}

func TestDefaultSystemSwitch(t *testing.T) {
	prev := Default()
	defer SetDefault(prev)
	WithSystem(FromCodePage(936), func() {
		if got := Decode(gbk(t, "桌面")); got != "桌面" {
			t.Fatalf("进程默认应生效：%q", got)
		}
	})
	if Default() != prev {
		t.Fatal("WithSystem 返回后应恢复原值")
	}
}
