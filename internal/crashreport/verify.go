package crashreport

import (
	"bufio"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
)

// Roots 是核对脱敏坐标时使用的本机源码根。为空的项会尝试运行时默认值。
type Roots struct {
	RepoRoot string // godesktop 检出根（含 go.mod）
	GoRoot   string // GOROOT（如 /usr/lib/go-1.26）
	ModCache string // Go 模块缓存（如 /home/ys/go/pkg/mod）
}

// FrameCheck 是单帧坐标的磁盘核对结果。
type FrameCheck struct {
	Ref           string `json:"ref"`
	Function      string `json:"function"`
	Coordinate    string `json:"coordinate"`
	ResolvedPath  string `json:"resolved_path,omitempty"`
	Exists        bool   `json:"exists"`
	Line          int    `json:"line"`
	LineInRange   bool   `json:"line_in_range"`
	FunctionFound bool   `json:"function_found"`
	OK            bool   `json:"ok"`
	Note          string `json:"note,omitempty"`
}

// VerifyFrames 把脱敏后的坐标解析回本机文件，核对文件存在、行号不越界、
// 函数名确实出现在该文件中。这是“脱敏后定位精度损失为零”的实证。
func VerifyFrames(r *Report, roots Roots) []FrameCheck {
	roots = withDefaultRoots(roots)
	var checks []FrameCheck
	for ti, t := range r.Threads {
		for fi, f := range t.Frames {
			c := FrameCheck{
				Ref:        formatFrameRef(ti, fi, "file"),
				Function:   f.Function,
				Coordinate: f.File,
				Line:       f.Line,
			}
			abs, ok := ResolveCoordinate(f.File, roots)
			if !ok {
				c.Note = "坐标令牌无对应源码根（可能是外部模块或占位路径）"
				checks = append(checks, c)
				continue
			}
			c.ResolvedPath = abs
			info, err := os.Stat(abs)
			if err != nil || info.IsDir() {
				c.Note = "解析出的文件不存在"
				checks = append(checks, c)
				continue
			}
			c.Exists = true
			nlines, err := countLines(abs)
			if err == nil {
				c.LineInRange = f.Line > 0 && f.Line <= nlines
			}
			c.FunctionFound = functionInFile(abs, f.Function)
			c.OK = c.Exists && c.LineInRange && c.FunctionFound
			if c.OK {
				c.Note = "文件存在、行号在范围内、函数可在源码中检索到"
			} else {
				c.Note = "坐标核对未通过"
			}
			checks = append(checks, c)
		}
	}
	return checks
}

// ResolveCoordinate 把脱敏坐标还原为本机绝对路径（仅用于本地核对，不参与上传）。
func ResolveCoordinate(coord string, roots Roots) (string, bool) {
	c := strings.ReplaceAll(coord, `\`, "/")
	switch {
	case strings.HasPrefix(c, redactTokenModuleRoot):
		// <MODULE_ROOT:godesktop>/rel 或 <MODULE_ROOT:godesktop>
		rest := c[len(redactTokenModuleRoot):]
		rest = strings.TrimPrefix(rest, ":godesktop")
		rest = strings.TrimPrefix(rest, "/")
		if roots.RepoRoot == "" {
			return "", false
		}
		if rest == "" {
			return roots.RepoRoot, true
		}
		return filepath.Join(roots.RepoRoot, rest), true
	case strings.HasPrefix(c, "<GOROOT>/"):
		rel := strings.TrimPrefix(c, "<GOROOT>/")
		if roots.GoRoot == "" {
			return "", false
		}
		// FrameCoordinate 已去掉 src/，磁盘上要加回。
		return filepath.Join(roots.GoRoot, "src", rel), true
	case strings.HasPrefix(c, "<GOMODCACHE>/"):
		rel := strings.TrimPrefix(c, "<GOMODCACHE>/")
		if roots.ModCache == "" {
			return "", false
		}
		return filepath.Join(roots.ModCache, rel), true
	case strings.HasPrefix(c, "<HOME>/"):
		return "", false // 通用折叠坐标不承诺可定位到具体源码
	default:
		// 模块相对路径（internal/window/window.go）-> 仓库根。
		if roots.RepoRoot != "" && !filepath.IsAbs(c) {
			return filepath.Join(roots.RepoRoot, c), true
		}
		if filepath.IsAbs(c) {
			return c, true
		}
	}
	return "", false
}

const redactTokenModuleRoot = "<MODULE_ROOT>"

func withDefaultRoots(r Roots) Roots {
	if r.GoRoot == "" {
		if gr := runtime.GOROOT(); gr != "" {
			if _, err := os.Stat(filepath.Join(gr, "src", "runtime", "panic.go")); err == nil {
				r.GoRoot = gr
			}
		}
	}
	if r.GoRoot == "" {
		for _, cand := range []string{"/usr/lib/go-1.26", "/usr/lib/go", "/usr/local/go", "/opt/go"} {
			if _, err := os.Stat(filepath.Join(cand, "src", "runtime", "panic.go")); err == nil {
				r.GoRoot = cand
				break
			}
		}
	}
	if r.ModCache == "" {
		if home, err := os.UserHomeDir(); err == nil {
			cand := filepath.Join(home, "go", "pkg", "mod")
			if info, err := os.Stat(cand); err == nil && info.IsDir() {
				r.ModCache = cand
			}
		}
	}
	return r
}

func countLines(path string) (int, error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	n := 0
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1024*1024), 1024*1024)
	for sc.Scan() {
		n++
	}
	return n, sc.Err()
}

// functionInFile 检查帧的短函数名是否以 func 声明出现在文件中。
// 对 "pkg.(*Type).Method" / "pkg.Func" 取最后一段作为短名。
func functionInFile(path, fullFunc string) bool {
	short := fullFunc
	if i := strings.LastIndex(short, "."); i >= 0 {
		short = short[i+1:]
	}
	short = strings.TrimPrefix(short, "(")
	if short == "" {
		return false
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	re := regexp.MustCompile(`(?m)func\b[^\n]*\b` + regexp.QuoteMeta(short) + `\s*\(`)
	return re.Match(b)
}

// FindRepoRoot 从 start 向上查找含 `module godesktop` 的 go.mod。
func FindRepoRoot(start string) string {
	dir, err := filepath.Abs(start)
	if err != nil {
		return ""
	}
	for {
		gm := filepath.Join(dir, "go.mod")
		if b, err := os.ReadFile(gm); err == nil && strings.Contains(string(b), "module godesktop") {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
}
