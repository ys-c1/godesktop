package dropzone

import (
	"context"
	"os"
	"path/filepath"
	"strings"
)

// ReasonDepthExceeded 是目录被截断的原因：提示用户改用导入清单，不静默跳过。
const ReasonDepthExceeded = "超过递归深度上限，请改用导入清单"

// DirKind 目录类型，深度上限按类型区分。
type DirKind int

const (
	KindDefault DirKind = iota
	KindSource
	KindResource
)

// DepthLimits 按目录类型区分递归深度上限。
// 深度一律按相对拖放根的路径段数计，与绝对路径无关。
type DepthLimits struct {
	Source   int // 源码目录通常嵌套更深
	Resource int // 资源目录通常较浅
	Default  int
}

// DefaultDepthLimits 返回标定后的默认上限，取值区间核对见 scan_test.go。
func DefaultDepthLimits() DepthLimits {
	return DepthLimits{Source: 10, Resource: 5, Default: 6}
}

// ScanResult 是一次递归扫描的结果。
type ScanResult struct {
	Files     []string          // 命中的文件，相对拖放根的路径
	Truncated map[string]string // 因超深被截断的目录 → 原因
	Canceled  bool              // 是否被 ctx 中断
}

// NeedsManifest 报告是否有目录因超深被截断：为真时上层应提示改用导入清单。
func (r *ScanResult) NeedsManifest() bool { return len(r.Truncated) > 0 }

var sourceMarkers = []string{
	"go.mod", "package.json", "cargo.toml", "pyproject.toml",
	"pom.xml", "build.gradle", "cmakelists.txt", ".git",
}

var sourceNames = []string{
	"src", "source", "lib", "app", "pkg", "internal", "cmd", "include",
}

var resourceNames = []string{
	"assets", "asset", "images", "image", "img", "imgs", "static", "media",
	"resources", "res", "fonts", "icons", "textures", "sprites", "audio", "video",
}

// classify 判定目录自身类型：标记文件优先，其次目录名；拿不准返回 KindDefault。
func classify(name string, entries []os.DirEntry) DirKind {
	for _, e := range entries {
		en := strings.ToLower(e.Name())
		for _, m := range sourceMarkers {
			if en == m {
				return KindSource
			}
		}
	}
	n := strings.ToLower(name)
	for _, s := range sourceNames {
		if n == s {
			return KindSource
		}
	}
	for _, r := range resourceNames {
		if n == r {
			return KindResource
		}
	}
	return KindDefault
}

// inherit 把父目录类型传给拿不准的子目录：源码树里的普通模块目录
// 仍按源码计，只有显式命名的资源目录才切换为资源上限。
func inherit(self, parent DirKind) DirKind {
	if self != KindDefault {
		return self
	}
	return parent
}

func limitFor(lim DepthLimits, kind DirKind) int {
	switch kind {
	case KindSource:
		return lim.Source
	case KindResource:
		return lim.Resource
	default:
		return lim.Default
	}
}

// Scan 从 root 递归收集文件。
// 深度按相对 root 的路径段数计；子目录再下一层会超限时，该目录记入
// Truncated 而不再下钻；ctx 取消时立即返回已扫到的部分结果。
// 不跟随符号链接（ReadDir 的 DirEntry.IsDir 对链接为假），天然防环。
func Scan(ctx context.Context, root string, lim DepthLimits) (*ScanResult, error) {
	res := &ScanResult{Truncated: map[string]string{}}
	err := scanDir(ctx, root, root, KindDefault, lim, res)
	if err == context.Canceled || err == context.DeadlineExceeded {
		res.Canceled = true
	}
	return res, err
}

func scanDir(ctx context.Context, root, dir string, parent DirKind, lim DepthLimits, res *ScanResult) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	kind := inherit(classify(filepath.Base(dir), entries), parent)
	max := limitFor(lim, kind)
	for _, e := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		rel, err := filepath.Rel(root, filepath.Join(dir, e.Name()))
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if !e.IsDir() {
			res.Files = append(res.Files, rel)
			continue
		}
		// 子目录的文件在 childDepth+1 层，超上限则整支截断并上报。
		childDepth := strings.Count(rel, "/") + 1
		if childDepth+1 > max {
			res.Truncated[rel] = ReasonDepthExceeded
			continue
		}
		if err := scanDir(ctx, root, filepath.Join(dir, e.Name()), kind, lim, res); err != nil {
			return err
		}
	}
	return nil
}
