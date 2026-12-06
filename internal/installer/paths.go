// Package installer 把更新安装安全地降级到用户目录：先校验安装包，再选权限路径，
// 每次提权尝试都返回回执，降级安装完成后提示重启。
package installer

import (
	"errors"
	"fmt"
	"path"
	"runtime"
	"sort"
	"strings"
	"unicode"

	"godesktop/internal/model"
)

// ErrBadPath 表示安装路径非法（相对路径、空路径等）。
var ErrBadPath = errors.New("安装路径非法")

// Platform 是安装路径的约定平台。
type Platform string

const (
	Linux   Platform = "linux"
	Darwin  Platform = "darwin"
	Windows Platform = "windows"
)

// CurrentPlatform 返回当前运行平台。
func CurrentPlatform() Platform {
	switch runtime.GOOS {
	case "windows":
		return Windows
	case "darwin":
		return Darwin
	default:
		return Linux
	}
}

func validPlatform(p Platform) bool {
	return p == Linux || p == Darwin || p == Windows
}

// Account 是运行安装器时使用的账户权限。
type Account string

const (
	Admin    Account = "admin"
	Standard Account = "standard"
)

func (a Account) valid() bool { return a == Admin || a == Standard }

// Scope 表示安装目标是机器级还是用户级。
type Scope string

const (
	ScopeMachine Scope = "machine"
	ScopeUser    Scope = "user"
)

// PathPlan 是一条安装路径的权限归属。
type PathPlan struct {
	From           string `json:"from"`           // 原始安装路径
	To             string `json:"to"`             // 普通账户可写的目标路径；用户级路径与 From 相同
	Scope          Scope  `json:"scope"`          // 机器级或用户级
	NeedsElevation bool   `json:"needsElevation"` // 机器级路径需要管理员权限
	Downgraded     bool   `json:"downgraded"`     // 机器级路径已映射到用户目录
}

// UserDir 返回应用在用户目录下的安装根目录。
func UserDir(platform Platform, home, app string) (string, error) {
	if !validPlatform(platform) {
		return "", fmt.Errorf("%w: 未知平台 %q", model.ErrBadOption, platform)
	}
	h := cleanPath(home, platform)
	if h == "" || !isAbsPath(h, platform) {
		return "", fmt.Errorf("%w: 用户目录必须是绝对路径 %q", model.ErrBadOption, home)
	}
	if !validAppName(app) {
		return "", fmt.Errorf("%w: 应用名非法 %q", model.ErrBadOption, app)
	}
	switch platform {
	case Windows:
		return joinPath(platform, h, "AppData", "Local", "Programs", app), nil
	case Darwin:
		return joinPath(platform, h, "Library", "Application Support", app), nil
	default:
		return joinPath(platform, h, ".local", "share", app), nil
	}
}

// DefaultPaths 返回该平台上需要纳入清单的机器级与用户级安装路径。
func DefaultPaths(platform Platform, home, app string) ([]string, error) {
	userDir, err := UserDir(platform, home, app)
	if err != nil {
		return nil, err
	}
	switch platform {
	case Windows:
		return []string{
			joinPath(platform, "C:", "Program Files", app, app+".exe"),
			joinPath(platform, "C:", "ProgramData", app),
			joinPath(platform, home, "AppData", "Local", "Programs", app, app+".exe"),
			userDir,
		}, nil
	case Darwin:
		return []string{
			path.Join("/Applications", app+".app"),
			path.Join("/Library", "Application Support", app),
			joinPath(platform, home, "Applications", app+".app"),
			userDir,
		}, nil
	default:
		return []string{
			path.Join("/opt", app),
			path.Join("/usr/local/bin", app),
			path.Join("/usr/share/applications", app+".desktop"),
			joinPath(platform, home, ".local", "bin", app),
			userDir,
		}, nil
	}
}

// PlanPaths 为每条路径判定权限归属；机器级路径同时给出用户目录降级目标。
func PlanPaths(paths []string, platform Platform, home, app string) ([]PathPlan, error) {
	if _, err := UserDir(platform, home, app); err != nil {
		return nil, err
	}
	roots := machineRoots(platform)
	out := make([]PathPlan, 0, len(paths))
	for _, raw := range paths {
		p := cleanPath(raw, platform)
		if p == "" || !isAbsPath(p, platform) {
			return nil, fmt.Errorf("%w: %q", ErrBadPath, raw)
		}
		plan := PathPlan{From: p, To: p, Scope: ScopeUser}
		for _, root := range roots {
			if !equalOrUnder(p, root.root, platform) {
				continue
			}
			suffix := p[len(root.root):]
			plan.To = joinUserTarget(platform, home, root.userSegments, suffix)
			plan.Scope = ScopeMachine
			plan.NeedsElevation = true
			plan.Downgraded = true
			break
		}
		out = append(out, plan)
	}
	return out, nil
}

// MustDowngrade 从清单中筛出必须降级的机器级安装路径。
func MustDowngrade(plans []PathPlan) []PathPlan {
	out := make([]PathPlan, 0, len(plans))
	for _, p := range plans {
		if p.Downgraded {
			out = append(out, p)
		}
	}
	return out
}

type rootEntry struct {
	root         string
	userSegments []string
}

var unixRoots = []rootEntry{
	{"/usr/local/bin", []string{".local", "bin"}},
	{"/usr/local/share", []string{".local", "share"}},
	{"/usr/local/lib", []string{".local", "lib"}},
	{"/usr/local", []string{".local"}},
	{"/usr/bin", []string{".local", "bin"}},
	{"/usr/sbin", []string{".local", "bin"}},
	{"/usr/share", []string{".local", "share"}},
	{"/usr/lib", []string{".local", "lib"}},
	{"/usr", []string{".local"}},
	{"/opt", []string{".local", "share"}},
	{"/etc", []string{".config"}},
	{"/var/lib", []string{".local", "share"}},
	{"/var", []string{".local", "state"}},
}

var darwinExtraRoots = []rootEntry{
	{"/Library/Application Support", []string{"Library", "Application Support"}},
	{"/Library", []string{"Library"}},
	{"/Applications", []string{"Applications"}},
}

var windowsRoots = []rootEntry{
	{`C:\Program Files\Common Files`, []string{"AppData", "Local", "Programs", "Common Files"}},
	{`C:\Program Files (x86)`, []string{"AppData", "Local", "Programs"}},
	{`C:\Program Files`, []string{"AppData", "Local", "Programs"}},
	{`C:\ProgramData`, []string{"AppData", "Local", "ProgramData"}},
	{`C:\Windows\System32`, []string{"AppData", "Local", "Programs"}},
	{`C:\Windows`, []string{"AppData", "Local", "Programs"}},
}

// machineRoots 按最长前缀优先返回，避免 /usr/local/bin 被 /usr 抢先匹配。
func machineRoots(platform Platform) []rootEntry {
	var out []rootEntry
	switch platform {
	case Windows:
		out = append(out, windowsRoots...)
	case Darwin:
		out = append(out, unixRoots...)
		out = append(out, darwinExtraRoots...)
	default:
		out = append(out, unixRoots...)
	}
	sort.SliceStable(out, func(i, j int) bool { return len(out[i].root) > len(out[j].root) })
	return out
}

func joinUserTarget(platform Platform, home string, segments []string, suffix string) string {
	base := joinPath(platform, append([]string{home}, segments...)...)
	if suffix == "" {
		return base
	}
	if platform == Windows {
		return strings.TrimSuffix(base, `\`) + `\` + strings.Trim(suffix, `\`)
	}
	return path.Join(base, strings.TrimPrefix(suffix, "/"))
}

func joinPath(platform Platform, elems ...string) string {
	if platform != Windows {
		return path.Join(elems...)
	}
	out := ""
	for _, e := range elems {
		e = strings.Trim(e, `\`)
		if e == "" {
			continue
		}
		if out == "" {
			out = e
			continue
		}
		out += `\` + e
	}
	return out
}

func validAppName(app string) bool {
	if app == "" || app == "." || app == ".." {
		return false
	}
	if strings.ContainsAny(app, "/\\:*?\"<>|") {
		return false
	}
	for _, r := range app {
		if r == 0 || unicode.IsControl(r) {
			return false
		}
	}
	return true
}

func isAbsPath(p string, platform Platform) bool {
	if platform == Windows {
		if len(p) >= 2 && p[0] == '\\' && p[1] == '\\' {
			return true
		}
		if len(p) < 3 || p[1] != ':' || p[2] != '\\' {
			return false
		}
		c := p[0]
		return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
	}
	return strings.HasPrefix(p, "/")
}

// cleanPath 只做语法清理，不解析符号链接；Windows 路径统一成反斜杠。
func cleanPath(p string, platform Platform) string {
	p = strings.TrimSpace(p)
	if p == "" {
		return ""
	}
	if platform != Windows {
		return path.Clean(p)
	}
	return cleanWindowsPath(p)
}

func cleanWindowsPath(p string) string {
	p = strings.ReplaceAll(p, "/", `\`)
	unc := strings.HasPrefix(p, `\\`)
	drive := ""
	rest := p
	if len(p) >= 2 && p[1] == ':' {
		drive = p[:2]
		rest = p[2:]
	} else if unc {
		rest = p[2:]
	}
	parts := make([]string, 0, 8)
	for _, seg := range strings.Split(rest, `\`) {
		switch seg {
		case "", ".":
			continue
		case "..":
			if len(parts) > 0 {
				parts = parts[:len(parts)-1]
			}
		default:
			parts = append(parts, seg)
		}
	}
	base := drive
	if unc && base == "" {
		base = `\\`
	}
	if len(parts) == 0 {
		if drive != "" {
			return drive + `\`
		}
		return base
	}
	return strings.TrimSuffix(base, `\`) + `\` + strings.Join(parts, `\`)
}

func equalOrUnder(child, root string, platform Platform) bool {
	c, r := child, root
	if platform == Windows {
		c = strings.ToLower(c)
		r = strings.ToLower(r)
	}
	if c == r {
		return true
	}
	sep := "/"
	if platform == Windows {
		sep = `\`
	}
	return strings.HasPrefix(c, strings.TrimSuffix(r, sep)+sep)
}
