// Package redact 提供客户端脱敏原语：用户路径、用户名、邮箱、密钥、IP 与窗口标题。
//
// 所有脱敏都必须在数据离开本机之前完成。本包只做“抹掉谁”，不负责崩溃栈的
// 定位坐标保留——那部分由 internal/crashreport 在结构化字段上完成。
//
// 策略要点：
//   - /home/<user>、/Users/<user>、C:\Users\<user> 这类用户主目录前缀是泄露
//     用户名与目录结构的源头，统一折叠为占位符，通用路径只保留末段文件名；
//   - GOROOT、GOMODCACHE、安装目录等“人人相同”的系统根替换为稳定令牌，
//     其后的版本/模块坐标原样保留；
//   - 窗口标题中的路径只保留文件基名（如 shot.png），目录结构全部去掉；
//   - FindLeaks 是脱敏前后共用的泄漏检测器，供上传前预览做残留扫描。
package redact

import (
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"strings"
)

// 占位令牌。输出中出现这些令牌即表示该处已脱敏。
const (
	TokenUser       = "<USER>"
	TokenHost       = "<HOST>"
	TokenHome       = "<HOME>"
	TokenGOROOT     = "<GOROOT>"
	TokenMod        = "<GOMODCACHE>"
	TokenInstall    = "<INSTALL>"
	TokenModuleRoot = "<MODULE_ROOT>"
	TokenEmail      = "<EMAIL>"
	TokenIP         = "<IP>"
	TokenSecret     = "<REDACTED>"
	TokenDevice     = "<DEVICE>"
)

// LeakKind 标识一类敏感内容。
type LeakKind string

const (
	LeakHomePath    LeakKind = "home-path"
	LeakWindowsPath LeakKind = "windows-path"
	LeakTildePath   LeakKind = "tilde-path"
	LeakEmail       LeakKind = "email"
	LeakSecret      LeakKind = "secret"
	LeakDSN         LeakKind = "dsn-credential"
	LeakIP          LeakKind = "ip-address"
)

// Leak 是在一段文本中检出的一处敏感内容。
type Leak struct {
	Kind  LeakKind `json:"kind"`
	Value string   `json:"value"`
}

var (
	// 路径字符集排除空白与常见 JSON/标点边界；路径内允许 . _ - 等文件名字符。
	reUnixHome = regexp.MustCompile(`(?:/home|/Users)/[A-Za-z0-9._-]+(?:/[^\s"'<>|*?{}\[\]]*)?`)
	reWinHome  = regexp.MustCompile(`[A-Za-z]:[\\/](?:Users|Documents and Settings)[\\/][A-Za-z0-9._ -]+(?:[\\/][^\s"'<>|*?{}\[\]]*)?`)
	reTilde    = regexp.MustCompile(`~[A-Za-z0-9._-]*(?:/[^\s"'<>|*?{}\[\]]*)?`)
	reEmail    = regexp.MustCompile(`[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}`)
	reGitHub   = regexp.MustCompile(`gh[pousr]_[A-Za-z0-9]{20,}`)
	reAWSAK    = regexp.MustCompile(`AKIA[0-9A-Z]{16}`)
	reSecretKV = regexp.MustCompile(`(?i)\b([A-Z0-9_]*(?:TOKEN|SECRET|PASSWORD|PASSWD|APIKEY|API_KEY|DSN|PRIVATE_KEY)[A-Z0-9_]*)([ \t]*[=:][ \t]*)([^\s"',}\]]+)`)
	reDSNCred  = regexp.MustCompile(`([a-z][a-z0-9+.-]*://)[^@/\s"'` + "`" + `]+@`)
	reIPv4     = regexp.MustCompile(`(?:\d{1,3}\.){3}\d{1,3}`)
	reWinUser  = regexp.MustCompile(`^[A-Za-z]:/(?:Users|Documents and Settings)/([^/]+)(?:/(.*))?$`)
	reGoRoot   = regexp.MustCompile(`^(/usr/lib/go(?:-[0-9]+(?:\.[0-9]+)*)?|/usr/local/go|/opt/go)(/.*)?$`)
	reInstall  = regexp.MustCompile(`^(/opt/godesktop|/usr/local/godesktop|/usr/lib/godesktop|/Applications/godesktop\.app|/Applications/Godesktop\.app|[A-Za-z]:/Program Files(?: \(x86\))?/godesktop)(/.*)?$`)
)

// FindLeaks 扫描文本中的敏感片段。结构化字段的键名判定由 crashreport 负责，
// 这里只做值/全文模式匹配，因此刻意不把裸用户名当泄漏（误伤太高）。
func FindLeaks(s string) []Leak {
	var out []Leak
	add := func(kind LeakKind, v string) {
		v = strings.TrimRight(v, ".,;:")
		if v != "" {
			out = append(out, Leak{Kind: kind, Value: v})
		}
	}
	for _, m := range reUnixHome.FindAllString(s, -1) {
		add(LeakHomePath, m)
	}
	for _, m := range reWinHome.FindAllString(s, -1) {
		add(LeakWindowsPath, m)
	}
	for _, m := range reTilde.FindAllString(s, -1) {
		// 单独的 "~" 不算；~/... 才算
		if len(m) > 1 {
			add(LeakTildePath, m)
		}
	}
	for _, m := range reEmail.FindAllString(s, -1) {
		add(LeakEmail, m)
	}
	for _, m := range reGitHub.FindAllString(s, -1) {
		add(LeakSecret, m)
	}
	for _, m := range reAWSAK.FindAllString(s, -1) {
		add(LeakSecret, m)
	}
	for _, m := range reDSNCred.FindAllString(s, -1) {
		add(LeakDSN, m)
	}
	for _, m := range reIPv4.FindAllString(s, -1) {
		if validIPv4Token(s, m) {
			add(LeakIP, m)
		}
	}
	return out
}

// validIPv4Token 校验四段都是 0-255，且匹配两侧不是数字/点/连字符
// （避免把内核版本 6.18.54.1-microsoft 误判成 IP）。
func validIPv4Token(full, tok string) bool {
	idx := strings.Index(full, tok)
	if idx < 0 {
		return false
	}
	parts := strings.Split(tok, ".")
	if len(parts) != 4 {
		return false
	}
	for _, p := range parts {
		if p == "" || len(p) > 3 {
			return false
		}
		n := 0
		for _, c := range p {
			if c < '0' || c > '9' {
				return false
			}
			n = n*10 + int(c-'0')
		}
		if n > 255 {
			return false
		}
	}
	if idx > 0 {
		pre := full[idx-1]
		if pre >= '0' && pre <= '9' || pre == '.' {
			return false
		}
	}
	end := idx + len(tok)
	if end < len(full) {
		post := full[end]
		if post >= '0' && post <= '9' || post == '.' || post == '-' {
			return false
		}
	}
	return true
}

// ScrubText 脱敏一段自由文本（异常 message、面包屑、日志行等）。
// 路径统一折叠为 <HOME>/末段文件名，其余敏感片段替换为对应令牌。
func ScrubText(s string) string {
	if s == "" {
		return s
	}
	s = reWinHome.ReplaceAllStringFunc(s, func(m string) string { return ScrubPath(m) })
	s = reUnixHome.ReplaceAllStringFunc(s, func(m string) string { return ScrubPath(m) })
	s = reTilde.ReplaceAllStringFunc(s, func(m string) string {
		if len(m) <= 1 {
			return m
		}
		return ScrubPath(m)
	})
	s = reEmail.ReplaceAllString(s, TokenEmail)
	s = reGitHub.ReplaceAllString(s, TokenSecret)
	s = reAWSAK.ReplaceAllString(s, TokenSecret)
	s = reDSNCred.ReplaceAllString(s, "${1}"+TokenSecret+"@")
	s = reSecretKV.ReplaceAllStringFunc(s, func(m string) string {
		sub := reSecretKV.FindStringSubmatch(m)
		if len(sub) != 4 {
			return TokenSecret
		}
		return sub[1] + sub[2] + TokenSecret
	})
	s = reIPv4.ReplaceAllStringFunc(s, func(m string) string {
		if validIPv4Token(s, m) {
			return TokenIP
		}
		return m
	})
	return s
}

// TitleResult 是窗口标题脱敏结果。
type TitleResult struct {
	Text      string `json:"text"`
	Changed   bool   `json:"changed"`
	PathCount int    `json:"path_count"`
	Leaks     []Leak `json:"leaks,omitempty"`
}

// ScrubTitle 去掉窗口标题里的路径：路径只保留文件基名（文档名），
// 目录结构与用户名全部移除；邮箱/密钥/IP 仍按通用规则替换。
// 例："/home/ys/feedback/x/artifacts/shot.png — godesktop"
//
//	-> "shot.png — godesktop"
func ScrubTitle(title string) TitleResult {
	res := TitleResult{Text: title}
	if title == "" {
		return res
	}
	collect := func(m string) string {
		res.PathCount++
		res.Leaks = append(res.Leaks, Leak{Kind: LeakHomePath, Value: m})
		normalized := strings.ReplaceAll(m, `\`, "/")
		return baseSlash(ScrubPath(normalized))
	}
	out := reWinHome.ReplaceAllStringFunc(title, collect)
	out = reUnixHome.ReplaceAllStringFunc(out, collect)
	out = reTilde.ReplaceAllStringFunc(out, func(m string) string {
		if len(m) <= 1 {
			return m
		}
		res.PathCount++
		res.Leaks = append(res.Leaks, Leak{Kind: LeakTildePath, Value: m})
		return baseSlash(ScrubPath(m))
	})
	out = ScrubText(out)
	res.Text = out
	res.Changed = out != title
	return res
}

// ScrubPath 脱敏一个文件系统路径字段：
//   - 用户主目录下的路径折叠为 <HOME>/<末段>，隐藏中间目录与用户名；
//   - 已知系统根（GOROOT、安装目录）替换为稳定令牌并保留后续坐标；
//   - 项目检出根可用 ScrubProjectPath 处理；
//   - 不属于上述规则的系统路径原样返回。
func ScrubPath(p string) string {
	if p == "" {
		return p
	}
	norm := strings.ReplaceAll(p, `\`, "/")
	if tok, _, rest, ok := userHomeRoot(norm); ok {
		// 主目录下的 Go 模块缓存：保留模块坐标（含版本）。
		if mc, ok := trimPrefixSegments(rest, "go/pkg/mod"); ok {
			if mc == "" {
				return TokenMod
			}
			return TokenMod + "/" + mc
		}
		if rest == "" {
			return tok
		}
		return tok + "/" + baseSlash(rest)
	}
	if m := reGoRoot.FindStringSubmatch(norm); m != nil {
		return TokenGOROOT + m[2]
	}
	if m := reInstall.FindStringSubmatch(norm); m != nil {
		return TokenInstall + m[2]
	}
	return p
}

// ScrubProjectPath 把已知项目检出根替换为 <MODULE_ROOT>，根内相对结构保留
// （那是与代码定位相关的项目内坐标，不含用户名）。根列表按最长前缀匹配。
func ScrubProjectPath(p string, roots []string, moduleName string) string {
	if p == "" {
		return p
	}
	norm := strings.ReplaceAll(p, `\`, "/")
	best := ""
	for _, r := range roots {
		rn := strings.TrimSuffix(strings.ReplaceAll(r, `\`, "/"), "/")
		if rn == "" {
			continue
		}
		if norm == rn || strings.HasPrefix(norm, rn+"/") {
			if len(rn) > len(best) {
				best = rn
			}
		}
	}
	if best == "" {
		return ScrubPath(p)
	}
	rel := strings.TrimPrefix(norm, best)
	rel = strings.TrimPrefix(rel, "/")
	label := TokenModuleRoot
	if moduleName != "" {
		label = TokenModuleRoot + ":" + moduleName
	}
	if rel == "" {
		return label
	}
	return label + "/" + rel
}

// FrameCoordinate 把栈帧的绝对文件路径归一化为“源码坐标”，
// 在抹掉用户目录的同时保留定位精度：
//   - 主模块帧优先用包导入路径还原为模块相对路径（godesktop/internal/window/window.go）；
//   - 项目根内的文件直接取相对根路径；
//   - 标准库帧归一为 <GOROOT>/runtime/panic.go（去掉 src/）；
//   - 第三方模块缓存帧保留 <GOMODCACHE>/github.com/...@v1.2.3/x.go 的模块版本坐标；
//   - 其余回退到 ScrubPath。
func FrameCoordinate(file, pkg, mainModule string, projectRoots []string) string {
	f := strings.ReplaceAll(file, `\`, "/")
	if f == "" {
		return ""
	}
	// 项目根内：相对路径就是最稳的坐标。
	if coord, ok := projectRelative(f, projectRoots); ok {
		return coord
	}
	// 主模块：用包路径还原目录，与磁盘检出位置无关。
	if mainModule != "" && (pkg == mainModule || strings.HasPrefix(pkg, mainModule+"/")) {
		relDir := strings.Trim(strings.TrimPrefix(pkg, mainModule), "/")
		base := baseSlash(f)
		if relDir == "" {
			return base
		}
		return relDir + "/" + base
	}
	// GOROOT：<root>/src/runtime/panic.go -> <GOROOT>/runtime/panic.go
	if m := reGoRoot.FindStringSubmatch(f); m != nil {
		rel := strings.TrimPrefix(m[2], "/")
		rel = strings.TrimPrefix(rel, "src/")
		return TokenGOROOT + "/" + rel
	}
	// 用户目录下的模块缓存。
	if _, _, rest, ok := userHomeRoot(f); ok {
		if mc, ok := trimPrefixSegments(rest, "go/pkg/mod"); ok {
			return TokenMod + "/" + mc
		}
	}
	return ScrubPath(f)
}

// Pseudonym 生成稳定的假名标识：同一原值 + 同一盐永远得到同一结果，
// 服务端可据此去重但无法反推真实值。盐不是密钥，部署方可按需替换。
func Pseudonym(value, salt string) string {
	h := sha256.Sum256([]byte(salt + "\x00" + value))
	return "u_" + hex.EncodeToString(h[:5])
}

// userHomeRoot 识别 /home/<user>、/Users/<user> 与 Windows 用户目录，
// 返回占位令牌、用户名与主目录之后的剩余路径（斜杠形式）。
func userHomeRoot(norm string) (token, user, rest string, ok bool) {
	switch {
	case strings.HasPrefix(norm, "/home/"):
		parts := strings.SplitN(norm[1:], "/", 3) // home / user / rest
		if len(parts) >= 2 && parts[1] != "" {
			user = parts[1]
			if len(parts) == 3 {
				rest = parts[2]
			}
			return TokenHome, user, rest, true
		}
	case strings.HasPrefix(norm, "/Users/"):
		parts := strings.SplitN(norm[1:], "/", 3) // Users / user / rest
		if len(parts) >= 2 && parts[1] != "" {
			user = parts[1]
			if len(parts) == 3 {
				rest = parts[2]
			}
			return TokenHome, user, rest, true
		}
	}
	if m := reWinUser.FindStringSubmatch(norm); m != nil {
		user = m[1]
		if len(m) == 3 {
			rest = m[2]
		}
		return TokenHome, user, rest, true
	}
	return "", "", "", false
}

func projectRelative(f string, roots []string) (string, bool) {
	best := ""
	for _, r := range roots {
		rn := strings.TrimSuffix(strings.ReplaceAll(r, `\`, "/"), "/")
		if rn == "" {
			continue
		}
		if f == rn || strings.HasPrefix(f, rn+"/") {
			if len(rn) > len(best) {
				best = rn
			}
		}
	}
	if best == "" {
		return "", false
	}
	return strings.TrimPrefix(f, best+"/"), true
}

// trimPrefixSegments 判断 s 是否以 prefix（斜杠分隔的段）开头，
// 是则返回去掉前缀后的剩余部分。
func trimPrefixSegments(s, prefix string) (string, bool) {
	if s == prefix {
		return "", true
	}
	if strings.HasPrefix(s, prefix+"/") {
		return strings.TrimPrefix(s, prefix+"/"), true
	}
	return "", false
}

func baseSlash(p string) string {
	if i := strings.LastIndex(p, "/"); i >= 0 {
		return p[i+1:]
	}
	return p
}
