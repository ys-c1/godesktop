package dropzone

import (
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
)

// CaseMode 是同名判定的大小写规则模式。
type CaseMode string

const (
	// CaseAuto 按运行平台的默认文件系统规则判定。
	CaseAuto CaseMode = "auto"
	// CaseSensitive 严格区分大小写（Linux 及多数类 Unix 默认）。
	CaseSensitive CaseMode = "sensitive"
	// CaseInsensitive 不区分大小写但保留原名（Windows、macOS 默认卷）。
	CaseInsensitive CaseMode = "insensitive"
)

// Valid 报告模式取值是否受支持。
func (m CaseMode) Valid() bool {
	switch m {
	case CaseAuto, CaseSensitive, CaseInsensitive:
		return true
	default:
		return false
	}
}

// CaseSensitiveForGOOS 返回目标 GOOS 上文件系统默认的文件名大小写规则。
//
// Windows（NTFS）与 macOS（默认 APFS/HFS+）卷默认不区分大小写、但保留大小写，
// 因此 "Report.PDF" 与 "report.pdf" 是同一个名字；Linux 及其他类 Unix
// 文件系统（ext4/xfs/btrfs 等）默认严格区分，二者是两个文件。
// 注意 macOS 也可格式化为大小写敏感卷，此时可用 CaseSensitive 显式覆盖。
func CaseSensitiveForGOOS(goos string) bool {
	switch strings.ToLower(strings.TrimSpace(goos)) {
	case "windows", "darwin":
		return false
	default:
		return true
	}
}

// CaseSensitive 按模式解析出是否区分大小写；auto 取当前运行平台。
func (m CaseMode) CaseSensitive() bool {
	switch m {
	case CaseSensitive:
		return true
	case CaseInsensitive:
		return false
	default:
		return CaseSensitiveForGOOS(runtime.GOOS)
	}
}

// NameKey 返回同名比较键：区分大小写时用原名，否则做小写折叠。
func NameKey(base string, sensitive bool) string {
	if sensitive {
		return base
	}
	return strings.ToLower(base)
}

// SameName 判定两个路径的基名在给定大小写规则下是否指向同一个名字。
// 传入完整路径或纯基名均可。
func SameName(a, b string, sensitive bool) bool {
	return NameKey(filepath.Base(a), sensitive) == NameKey(filepath.Base(b), sensitive)
}

// CaseVariant 报告两个名字是否仅大小写不同（在不区分大小写规则下同名、
// 但字面不同）。完全相同的名字返回 false。
func CaseVariant(a, b string, sensitive bool) bool {
	ba, bb := filepath.Base(a), filepath.Base(b)
	return ba != bb && SameName(ba, bb, sensitive)
}

// UniqueName 在 taken 已占用的比较键集合中，为 name 找一个不冲突的新基名。
//
// 命名形态沿用系统通用惯例："报告.pdf" -> "报告 (1).pdf" -> "报告 (2).pdf"；
// 无扩展名时为 "notes" -> "notes (1)"。taken 以 NameKey 为键，
// 因此在不区分大小写的文件系统上 "REPORT.PDF" 也会被视为已占用。
func UniqueName(name string, taken func(key string) bool, sensitive bool) string {
	base := filepath.Base(name)
	ext := filepath.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	keyOf := func(n string) string { return NameKey(n, sensitive) }
	if !taken(keyOf(base)) {
		return base
	}
	for i := 1; ; i++ {
		cand := fmt.Sprintf("%s (%d)%s", stem, i, ext)
		if !taken(keyOf(cand)) {
			return cand
		}
	}
}
