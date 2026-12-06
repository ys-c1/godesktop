package handoff

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// NewID 生成一条转交请求的关联 ID（回执配对与幂等去重用）。
func NewID() string {
	var b [4]byte
	_, _ = rand.Read(b[:])
	return fmt.Sprintf("h-%d-%s", time.Now().UnixNano(), hex.EncodeToString(b[:]))
}

// HomeDir 返回单实例家目录：$GODESKTOP_HOME 优先，否则用
// 系统缓存目录下的 godesktop（Linux 即 ~/.cache/godesktop）。
func HomeDir() string {
	if h := os.Getenv("GODESKTOP_HOME"); h != "" {
		return h
	}
	if cd, err := os.UserCacheDir(); err == nil && cd != "" {
		return filepath.Join(cd, "godesktop")
	}
	return filepath.Join(os.TempDir(), "godesktop")
}

// SocketPath 返回家目录下的通道 socket 路径。
func SocketPath(home string) string { return filepath.Join(home, SocketName) }

// IsURI 判断一个位置参数是不是 godesktop:// 深链。
func IsURI(s string) bool { return strings.HasPrefix(s, "godesktop://") }

// ResolvePath 把可能相对的路径按发送方 CWD 解析为绝对路径。
// cwd 为空时退化为按主实例进程的当前目录解析——这正是缺少 CWD 字段时
// 相对路径打开方式失效的根因（见 dispatch_test 的缺失证明）。
func ResolvePath(cwd, p string) string {
	if filepath.IsAbs(p) {
		return filepath.Clean(p)
	}
	if cwd == "" {
		return filepath.Clean(p)
	}
	return filepath.Join(cwd, p)
}

// ParseArgs 把程序名之后的命令行参数解析成转交请求。
//
// 解析规则：
//   - "--" 之后的所有 token 一律视为路径（支持以 "-" 开头的文件名）；
//   - --new-window / --activate / --open 设置 Action（支持 = 形式）；
//   - godesktop:// 前缀的 token 归入 URIs；
//   - 其余非选项 token 归入 Paths（保持原样，相对路径交给 CWD 解析）；
//   - 未知选项不参与语义判定，但完整保留在 Argv 中保真。
func ParseArgs(argv []string, cwd string) Request {
	req := Request{
		ID:     NewID(),
		CWD:    cwd,
		Action: ActionOpen,
		Argv:   append([]string(nil), argv...),
	}
	actionSet := false
	afterDashDash := false
	for _, a := range argv {
		if afterDashDash {
			req.Paths = append(req.Paths, a)
			continue
		}
		switch {
		case a == "--":
			afterDashDash = true
		case a == "--new-window" || strings.HasPrefix(a, "--new-window="):
			req.Action = ActionNewWindow
			actionSet = true
		case a == "--activate" || strings.HasPrefix(a, "--activate="):
			req.Action = ActionActivate
			actionSet = true
		case a == "--open" || strings.HasPrefix(a, "--open="):
			req.Action = ActionOpen
			actionSet = true
		case strings.HasPrefix(a, "-") && a != "-":
			// 已知全局开关（--json、--handoff-timeout-ms 等）由 CLI 层
			// 先行剥离；这里遇到的其它选项只保真，不当作文件路径。
			continue
		case IsURI(a):
			req.URIs = append(req.URIs, a)
		default:
			req.Paths = append(req.Paths, a)
		}
	}
	if !actionSet {
		req.Action = ActionOpen
	}
	return req
}

// StripGlobalFlags 从 argv 中剥离 CLI 全局开关，返回剩余启动参数与
// 解析出的 JSON 输出开关、超时（毫秒，0 表示用默认/环境变量）。
func StripGlobalFlags(argv []string) (rest []string, jsonOut bool, timeoutMS int) {
	for i := 0; i < len(argv); i++ {
		a := argv[i]
		switch {
		case a == "--json":
			jsonOut = true
		case strings.HasPrefix(a, "--handoff-timeout-ms="):
			fmt.Sscanf(strings.TrimPrefix(a, "--handoff-timeout-ms="), "%d", &timeoutMS)
		case a == "--handoff-timeout-ms" && i+1 < len(argv):
			i++
			fmt.Sscanf(argv[i], "%d", &timeoutMS)
		default:
			rest = append(rest, a)
		}
	}
	return rest, jsonOut, timeoutMS
}
