// Package clipboard 抽象剪贴板内容与来源识别。
//
// 资源管理器复制文件时，剪贴板里通常是 Windows CF_HDROP（DROPFILES + UTF-16
// 路径列表）；Linux 文件管理器通常给 text/uri-list 或
// x-special/gnome-copied-files；复制普通文字时只有 text/plain。
//
// 本包只做两件事：
//  1. 把这些线格式解析成归一化的 Content（文件路径列表 + 纯文本）；
//  2. 给出唯一的来源判定 Classify：文件还是文本（含“纯文本里其实是文件列表”
//     这种容易走错分支的情况）。
//
// 粘贴入口与拖放入口最终都把载荷交给 internal/intake 的同一条处理链，
// 分类只在这里发生一次。
package clipboard

import (
	"encoding/binary"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"unicode/utf16"
)

// Format 是剪贴板里的一种线格式。
type Format string

const (
	// FormatCFHDROP 是 Windows 资源管理器复制文件时的原生文件列表格式。
	FormatCFHDROP Format = "CF_HDROP"
	// FormatURIList 是通用的 text/uri-list（每行一个 URI，# 开头为注释）。
	FormatURIList Format = "text/uri-list"
	// FormatGnomeCopied 是 GNOME/Nautilus 的 x-special/gnome-copied-files，
	// 首行是 copy/cut，其余行是 file:// URI。
	FormatGnomeCopied Format = "x-special/gnome-copied-files"
	// FormatPlainText 是 text/plain 纯文本。
	FormatPlainText Format = "text/plain"
)

// FileOrigin 标记文件列表是怎么来的，用于命中处理链的不同分支。
type FileOrigin string

const (
	// FileOriginNative 表示来自原生文件格式（CF_HDROP / uri-list / gnome）
	// 或拖放事件直接给出的路径。
	FileOriginNative FileOrigin = "native"
	// FileOriginTextList 表示只拿到 text/plain，但其内容是一行行文件引用，
	// 经保守识别后提升到文件分支。
	FileOriginTextList FileOrigin = "text-list"
	// FileOriginPlainText 表示就是普通文本。
	FileOriginPlainText FileOrigin = "plain-text"
)

// Kind 是剪贴板来源的三分类。
type Kind string

const (
	// KindEmpty 剪贴板没有任何可用内容。
	KindEmpty Kind = "empty"
	// KindFiles 来源是文件（原生文件格式，或文本中的文件列表）。
	KindFiles Kind = "files"
	// KindText 来源是普通文本。
	KindText Kind = "text"
)

// Content 是一次剪贴板读取的归一化结果。
type Content struct {
	// Files 是归一化后的本地文件路径（file:// URI 已转成本地路径）。
	Files []string
	// Text 是 text/plain 原文。
	Text string
	// Source 是 Files 的来源格式；纯文本时为 FormatPlainText；空内容为 ""。
	Source Format
	// FileOrigin 标记 Files 的来源路径（原生格式还是文本列表提升）。
	FileOrigin FileOrigin
}

// Reader 是剪贴板读取器的抽象；真实平台层实现它，测试与核对台用 MemReader。
type Reader interface {
	Read() (Content, error)
}

// MemReader 是内存剪贴板，用于测试、演示与核对台。
type MemReader struct {
	Content Content
	Err     error
}

// Read 实现 Reader。
func (m MemReader) Read() (Content, error) {
	return m.Content, m.Err
}

var windowsDriveRE = regexp.MustCompile(`^/([A-Za-z]):[\\/](.*)$`)
var windowsPathRE = regexp.MustCompile(`^[A-Za-z]:[\\/]`)

// FileURIToPath 把 file:// URI 转成本地路径。
//
//	file:///home/ys/a.png            -> /home/ys/a.png
//	file://localhost/home/ys/a.png   -> /home/ys/a.png
//	file:///C:/Users/ys/a.png        -> C:/Users/ys/a.png
func FileURIToPath(raw string) (string, bool) {
	raw = strings.TrimSpace(raw)
	if !strings.HasPrefix(strings.ToLower(raw), "file:") {
		return raw, false
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "file" {
		return raw, false
	}
	p := u.Path
	if u.Host != "" && u.Host != "localhost" {
		// 非本机 file URI 不做本地路径转换。
		return raw, false
	}
	if m := windowsDriveRE.FindStringSubmatch(p); m != nil {
		p = m[1] + ":" + "/" + m[2]
	}
	if p == "" {
		return raw, false
	}
	return p, true
}

// ParseURIList 解析 text/uri-list：空行与 # 注释行跳过，file:// URI 转本地路径。
func ParseURIList(data []byte) []string {
	var out []string
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(strings.TrimSuffix(line, "\r"))
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if p, ok := FileURIToPath(line); ok {
			out = append(out, p)
		} else {
			out = append(out, line)
		}
	}
	return out
}

// ParseGnomeCopied 解析 x-special/gnome-copied-files。
// 返回操作（"copy" 或 "cut"）与文件路径；首行不是 copy/cut 时按 copy 处理。
func ParseGnomeCopied(data []byte) (string, []string) {
	lines := strings.Split(string(data), "\n")
	op := "copy"
	start := 0
	if len(lines) > 0 {
		first := strings.TrimSpace(strings.TrimSuffix(lines[0], "\r"))
		if first == "copy" || first == "cut" {
			op = first
			start = 1
		}
	}
	var rest []byte
	for i := start; i < len(lines); i++ {
		rest = append(rest, []byte(lines[i])...)
		rest = append(rest, '\n')
	}
	return op, ParseURIList(rest)
}

// dropfileHeaderSize 是 Windows DROPFILES 结构的字节数。
const dropfileHeaderSize = 20

// ParseHDROP 解析 Windows CF_HDROP（DROPFILES）字节。
// 支持 fWide=1 的 UTF-16LE 列表与 fWide=0 的 ANSI 列表。
func ParseHDROP(data []byte) ([]string, error) {
	if len(data) < dropfileHeaderSize {
		return nil, fmt.Errorf("CF_HDROP 数据过短：%d 字节", len(data))
	}
	pFiles := int(binary.LittleEndian.Uint32(data[0:4]))
	fWide := binary.LittleEndian.Uint32(data[16:20]) != 0
	if pFiles < dropfileHeaderSize || pFiles > len(data) {
		return nil, fmt.Errorf("CF_HDROP 偏移 pFiles=%d 越界（总长 %d）", pFiles, len(data))
	}
	payload := data[pFiles:]
	if fWide {
		if len(payload)%2 != 0 {
			payload = payload[:len(payload)-1]
		}
		units := make([]uint16, len(payload)/2)
		for i := range units {
			units[i] = binary.LittleEndian.Uint16(payload[2*i : 2*i+2])
		}
		runes := utf16.Decode(units)
		var out []string
		for _, s := range strings.Split(string(runes), "\x00") {
			if s != "" {
				out = append(out, s)
			}
		}
		return out, nil
	}
	var out []string
	for _, s := range strings.Split(string(payload), "\x00") {
		if s != "" {
			out = append(out, s)
		}
	}
	return out, nil
}

// EncodeHDROP 把路径列表编码成 CF_HDROP 字节（UTF-16LE，fWide=1）。
// 与 ParseHDROP 互为逆操作，供测试、核对台与跨平台演示使用。
func EncodeHDROP(paths []string) []byte {
	var b []byte
	header := make([]byte, dropfileHeaderSize)
	binary.LittleEndian.PutUint32(header[0:4], dropfileHeaderSize) // pFiles
	// pt.x / pt.y / fNC 留零；fWide=1。
	binary.LittleEndian.PutUint32(header[16:20], 1)
	b = append(b, header...)
	for _, p := range paths {
		units := utf16.Encode([]rune(p))
		for _, u := range units {
			var buf [2]byte
			binary.LittleEndian.PutUint16(buf[:], u)
			b = append(b, buf[0], buf[1])
		}
		var nul [2]byte
		b = append(b, nul[:]...) // 每个路径的终止 NUL
	}
	var term [2]byte
	b = append(b, term[:]...) // 列表末尾的额外 NUL
	return b
}

// isAbsolutePath 报告文本行是否像一个绝对路径（Unix 根路径或 Windows 盘符路径）。
func isAbsolutePath(line string) bool {
	return strings.HasPrefix(line, "/") || windowsPathRE.MatchString(line)
}

// ParsePathList 把“纯文本里的文件列表”解析成路径。
//
// 保守策略：每一个非空、非注释行都必须是 file:// URI 或绝对路径，
// 只要有一行像普通散文就返回 nil —— 宁可留在文本分支，也不把一段文字
// 误提升成文件（这正是“走错分支静默失败”的反向防护）。
func ParsePathList(text string) []string {
	var refs []string
	seenLine := false
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(strings.TrimSuffix(line, "\r"))
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		seenLine = true
		if strings.HasPrefix(strings.ToLower(line), "file:") {
			p, ok := FileURIToPath(line)
			if !ok {
				return nil
			}
			refs = append(refs, p)
			continue
		}
		if !isAbsolutePath(line) {
			return nil
		}
		refs = append(refs, line)
	}
	if !seenLine || len(refs) == 0 {
		return nil
	}
	return refs
}

// Resolve 对归一化内容做最后一次来源识别：
// 没有文件列表但文本像文件列表时，把文本提升为文件载荷。
func Resolve(c Content) Content {
	out := c
	if len(out.Files) > 0 {
		if out.FileOrigin == "" {
			out.FileOrigin = FileOriginNative
		}
		return out
	}
	if strings.TrimSpace(out.Text) == "" {
		out.FileOrigin = FileOriginPlainText
		return out
	}
	if refs := ParsePathList(out.Text); len(refs) > 0 {
		out.Files = refs
		out.FileOrigin = FileOriginTextList
		if out.Source == "" {
			out.Source = FormatPlainText
		}
		return out
	}
	out.FileOrigin = FileOriginPlainText
	return out
}

// Read 按优先级从原始格式表中提取文件载荷与纯文本，再做 Resolve。
// 文件格式优先级：CF_HDROP（Windows 资源管理器）> gnome-copied-files > uri-list。
func Read(formats map[Format][]byte) Content {
	var c Content
	if raw, ok := formats[FormatCFHDROP]; ok && len(raw) > 0 {
		if ps, err := ParseHDROP(raw); err == nil && len(ps) > 0 {
			c.Files = ps
			c.Source = FormatCFHDROP
			c.FileOrigin = FileOriginNative
		}
	}
	if len(c.Files) == 0 {
		if raw, ok := formats[FormatGnomeCopied]; ok && len(raw) > 0 {
			if _, ps := ParseGnomeCopied(raw); len(ps) > 0 {
				c.Files = ps
				c.Source = FormatGnomeCopied
				c.FileOrigin = FileOriginNative
			}
		}
	}
	if len(c.Files) == 0 {
		if raw, ok := formats[FormatURIList]; ok && len(raw) > 0 {
			if ps := ParseURIList(raw); len(ps) > 0 {
				c.Files = ps
				c.Source = FormatURIList
				c.FileOrigin = FileOriginNative
			}
		}
	}
	if raw, ok := formats[FormatPlainText]; ok {
		c.Text = string(raw)
	}
	return Resolve(c)
}

// Classify 是唯一的来源分类判定：文件优先于文本，空内容单独成类。
// 调用前应先经过 Resolve，使“文本中的文件列表”已被提升。
func Classify(c Content) Kind {
	switch {
	case len(c.Files) > 0:
		return KindFiles
	case strings.TrimSpace(c.Text) != "":
		return KindText
	default:
		return KindEmpty
	}
}

// String 实现 fmt.Stringer。
func (k Kind) String() string {
	switch k {
	case KindFiles:
		return "files"
	case KindText:
		return "text"
	default:
		return "empty"
	}
}
