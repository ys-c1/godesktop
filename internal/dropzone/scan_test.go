package dropzone

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// buildProjectTree 造一棵约 2700 文件的合成项目树，复现拖入卡死现场：
// 源码部分浅层有广度、另带一条 12 层深链，资源部分嵌套到 5 层。
// 返回根路径与文件总数。
func buildProjectTree(t *testing.T) (string, int) {
	t.Helper()
	root := t.TempDir()
	total := 0
	put := func(rel string) {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		total++
	}
	put("go.mod")
	// 源码广度：60 个包各 30 个文件，文件在相对深度 3。
	for i := 0; i < 60; i++ {
		for j := 0; j < 30; j++ {
			put(fmt.Sprintf("src/pkg%02d/f%02d.go", i, j))
		}
	}
	// 源码深链：src/n/.../n 共 11 层目录，每层 4 个文件，最深文件在深度 12。
	chain := "src"
	for d := 0; d < 10; d++ {
		chain += "/n"
		for j := 0; j < 4; j++ {
			put(fmt.Sprintf("%s/f%d.go", chain, j))
		}
	}
	// 资源广度：assets/img 下 40 套各 20 个文件，文件在深度 4。
	for i := 0; i < 40; i++ {
		for j := 0; j < 20; j++ {
			put(fmt.Sprintf("assets/img/set%02d/%02d.png", i, j))
		}
	}
	// 资源深链：assets/img/n/n，每层 30 个文件，最深文件在深度 5。
	resChain := "assets/img"
	for d := 0; d < 3; d++ {
		for j := 0; j < 30; j++ {
			put(fmt.Sprintf("%s/%d.png", resChain, j))
		}
		resChain += "/n"
	}
	return root, total
}

// missRate 以不限深扫描结果为基准，计算限深漏掉的文件占比。
func missRate(full, got []string) float64 {
	seen := map[string]bool{}
	for _, f := range got {
		seen[f] = true
	}
	miss := 0
	for _, f := range full {
		if !seen[f] {
			miss++
		}
	}
	return float64(miss) / float64(len(full))
}

// TestScanDepthRange 核对深度取值区间两端的漏文件占比与耗时差值。
// 候选区间：源码 8–12，资源 4–6，默认 5–8。
func TestScanDepthRange(t *testing.T) {
	root, total := buildProjectTree(t)
	ctx := context.Background()

	unlimited := DepthLimits{Source: 1 << 20, Resource: 1 << 20, Default: 1 << 20}
	start := time.Now()
	full, err := Scan(ctx, root, unlimited)
	if err != nil {
		t.Fatal(err)
	}
	fullDur := time.Since(start)
	if len(full.Files) != total {
		t.Fatalf("不限深应扫到全部 %d 个文件，实得 %d", total, len(full.Files))
	}

	ends := []DepthLimits{
		{Source: 8, Resource: 4, Default: 5},  // 区间下端
		{Source: 12, Resource: 6, Default: 8}, // 区间上端
		DefaultDepthLimits(),                  // 选定默认值
	}
	for _, lim := range ends {
		start = time.Now()
		res, err := Scan(ctx, root, lim)
		if err != nil {
			t.Fatal(err)
		}
		dur := time.Since(start)
		t.Logf("上限 %+v → 漏文件占比 %.2f%%，耗时 %v（不限深 %v），截断目录 %d 个",
			lim, missRate(full.Files, res.Files)*100, dur, fullDur, len(res.Truncated))
	}
}

func TestScanDepthByRelativePath(t *testing.T) {
	// 拖放根本身埋得很深，验证深度按相对路径而非绝对路径计。
	base := t.TempDir()
	root := base
	for i := 0; i < 8; i++ {
		root = filepath.Join(root, fmt.Sprintf("deep%d", i))
	}
	if err := os.MkdirAll(filepath.Join(root, "a", "b"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "a", "b", "f.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := Scan(context.Background(), root, DepthLimits{Source: 3, Resource: 3, Default: 3})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Files) != 1 || res.Files[0] != "a/b/f.txt" {
		t.Fatalf("相对深度 3 的文件应命中：%+v", res)
	}
	if res.NeedsManifest() {
		t.Fatalf("相对深度未超限，不应提示导入清单：%+v", res.Truncated)
	}
}

func TestScanTruncatedPromptsManifest(t *testing.T) {
	root := t.TempDir()
	deep := filepath.Join(root, "d1", "d2", "d3", "d4")
	if err := os.MkdirAll(deep, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(deep, "lost.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := Scan(context.Background(), root, DepthLimits{Source: 2, Resource: 2, Default: 2})
	if err != nil {
		t.Fatal(err)
	}
	if !res.NeedsManifest() {
		t.Fatal("超深应要求提示导入清单，不能静默跳过")
	}
	if res.Truncated["d1/d2"] != ReasonDepthExceeded {
		t.Fatalf("截断目录或原因不对：%+v", res.Truncated)
	}
	if len(res.Files) != 0 {
		t.Fatalf("超深文件不应被静默收下：%+v", res.Files)
	}
}

func TestScanCancelable(t *testing.T) {
	root, _ := buildProjectTree(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // 扫描开始前取消，验证存在取消入口且立即生效
	res, err := Scan(ctx, root, DefaultDepthLimits())
	if err != context.Canceled {
		t.Fatalf("应返回 context.Canceled，实得 %v", err)
	}
	if !res.Canceled {
		t.Fatal("结果应标记为已取消")
	}
}

func TestScanDirKindLimits(t *testing.T) {
	root := t.TempDir()
	// 源码目录嵌套 6 层，资源目录嵌套 6 层；源码上限应放行，资源上限应截断。
	var mk func(prefix string, depth int)
	mk = func(prefix string, depth int) {
		dir := filepath.Join(root, filepath.FromSlash(prefix))
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "f"), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		if depth > 0 {
			mk(prefix+"/n", depth-1)
		}
	}
	mk("src", 5)
	mk("assets", 5)
	res, err := Scan(context.Background(), root, DepthLimits{Source: 8, Resource: 3, Default: 3})
	if err != nil {
		t.Fatal(err)
	}
	// src 链 6 个文件全部命中（普通子目录继承源码类型），assets 链只放到第 3 层。
	if len(res.Files) != 8 {
		t.Fatalf("源码目录应放行至 8 层、资源目录限 3 层：%+v", res.Files)
	}
	if _, ok := res.Truncated["assets/n/n"]; !ok {
		t.Fatalf("资源目录应在第 4 层截断：%+v", res.Truncated)
	}
}
