package pathaudit

import (
	"strings"
	"testing"

	"godesktop/internal/pathdecode"
)

// 钉住语料口径：40% 路径含非 ASCII。报告中的 40% 乱码占比依赖此构成。
func TestCorpusComposition(t *testing.T) {
	samples := Corpus()
	if len(samples) != 1000 {
		t.Fatalf("语料应为 1000 条，实为 %d", len(samples))
	}
	nonASCII := 0
	for _, s := range samples {
		if s.NonASCII {
			nonASCII++
		}
	}
	if nonASCII != 400 {
		t.Fatalf("非 ASCII 路径应为 400 条（40%%），实为 %d", nonASCII)
	}
}

// 可证明：旧实现只在字节 >=0x80 时写 '?'，故纯 ASCII 路径乱码率为 0。
func TestLegacyOnlyGarblesNonASCII(t *testing.T) {
	samples := Corpus()
	gbk := Deliver("GBK(cp936)")

	m, err := Measure(samples, gbk, LegacyDecode)
	if err != nil {
		t.Fatal(err)
	}
	if m.Total.Garbled != 400 {
		t.Fatalf("改动前应有 400 条乱码，实为 %d", m.Total.Garbled)
	}
	if m.ASCII.Garbled != 0 {
		t.Fatalf("纯 ASCII 路径改动前不应乱码，实为 %d", m.ASCII.Garbled)
	}
	if m.NonASCII.Garbled != m.NonASCII.Paths {
		t.Fatalf("含非 ASCII 路径改动前应全部乱码：%d/%d", m.NonASCII.Garbled, m.NonASCII.Paths)
	}

	// 新实现：整份语料零乱码。
	pathdecode.WithSystem(pathdecode.FromCodePage(936), func() {
		after, err := Measure(samples, gbk, func(raw string) string {
			return pathdecode.Decode(raw)
		})
		if err != nil {
			t.Fatal(err)
		}
		if after.Total.Garbled != 0 {
			t.Fatalf("改动后不应再有乱码，实为 %d", after.Total.Garbled)
		}
	})
}

func TestLegacyDecodeQuestionMarkPerByte(t *testing.T) {
	raw, err := Sample{Truth: "文档"}.GBK()
	if err != nil {
		t.Fatal(err)
	}
	got := LegacyDecode(raw)
	if got != "????" {
		t.Fatalf("旧实现应每个 GBK 字节一个问号（两个汉字四个字节），实为 %q", got)
	}
	if strings.Contains(got, "文") {
		t.Fatal("旧实现不应保留中文")
	}
}

// 分层口径：乱码率随长度上升来自非 ASCII 占比，而非长度本身；
// 每个长度档内的纯 ASCII 条件乱码率必须为 0。
func TestStrataGarblingTracksNonASCII(t *testing.T) {
	samples := Corpus()
	gbk := Deliver("GBK(cp936)")
	rows, err := Strata(samples, gbk, LegacyDecode)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, r := range rows {
		seen[r.Label] = true
		if r.GarbleASCII != 0 {
			t.Fatalf("档 %s 纯 ASCII 路径不应乱码：%.4f", r.Label, r.GarbleASCII)
		}
		if r.GarbleNonASCII != 0 && r.GarbleNonASCII != 1 {
			t.Fatalf("档 %s 非 ASCII 路径应全部乱码，实为 %.4f", r.Label, r.GarbleNonASCII)
		}
		if r.GarbledRatio != r.NonASCIIShare {
			t.Fatalf("档 %s 乱码率应等于非 ASCII 占比：%.4f vs %.4f", r.Label, r.GarbledRatio, r.NonASCIIShare)
		}
	}
	for _, b := range bands {
		if !seen[b.label] {
			t.Fatalf("长度档 %s 缺失", b.label)
		}
	}
}

func TestFidelity(t *testing.T) {
	if Fidelity("abc", "abc") != 1 {
		t.Fatal("完全一致应为 1")
	}
	if Fidelity("文档", "??") != 0 {
		t.Fatalf("全替换应为 0，实为 %v", Fidelity("文档", "??"))
	}
	if Fidelity("", "") != 1 || Fidelity("a", "") != 0 {
		t.Fatal("边界情形不对")
	}
}
