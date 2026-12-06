// Package handoff 实现跨进程单实例转交。
//
// 主实例持有 flock 单实例锁并监听 Unix domain socket；第二个实例把
// 启动参数编码成 Request 经进程间通道发送，并同步等待 Receipt 回执。
// 通道失败或等待超时都会让第二个实例以非零退出码报错，绝不静默退出。
//
// 为什么必须是进程间通道而不是共享文件：见 cmd/channelproof 与
// artifacts/channel-proof.md 的并发对照实验——单一共享命令文件在并发
// 启动下发生 last-writer-wins 丢参，且天然没有回执；socket 为每条连接
// 提供独立的请求/回执配对，20 个并发第二实例 20/20 拿到回执。
package handoff

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"time"

	"godesktop/internal/model"
)

const (
	// ActionOpen 在默认主窗口中打开（默认动作）。
	ActionOpen = "open"
	// ActionNewWindow 在新窗口中打开。
	ActionNewWindow = "new-window"
	// ActionActivate 仅唤起并置顶已有主窗口，不打开文件。
	ActionActivate = "activate"

	// DefaultTimeout 是第二实例等待回执的默认超时。
	DefaultTimeout = 2500 * time.Millisecond

	// MaxFrameBytes 限制单帧 16MiB，防止异常对端拖垮内存。
	MaxFrameBytes = 16 << 20

	// SocketName / LockName 是默认家目录下的通道与锁文件名。
	SocketName = "handoff.sock"
	LockName   = "singleton.lock"
)

var (
	// ErrLocked 表示单实例锁已被存活的主实例持有。
	ErrLocked = errors.New("单实例锁已被主实例持有")
	// ErrBadFrame 表示协议帧无法解析或长度非法。
	ErrBadFrame = errors.New("转交协议帧非法")
)

// Request 是转交必须携带的完整参数集合（契约）。
//
// 每个字段都对应一类打开方式，缺任一字段都会有一条打开路径失效，
// 缺失证明见 internal/handoff/dispatch_test.go：
//
//	ID     回执关联与超时重试幂等（无 ID 则重试无法去重、回执无法配对）；
//	CWD    解析相对路径（终端启动 / 部分文件管理器以相对路径传参）；
//	Action 区分 open / new-window / activate（缺动作则 --new-window 退化为
//	       在主窗口打开，--activate 退化为无操作）；
//	Paths  位置参数中的文件与目录（文件关联双击、命令行带文件）；
//	URIs   godesktop:// 深链；
//	Argv   完整原始命令行，保真留档并承载未来新增标志。
type Request struct {
	ID     string   `json:"id"`
	CWD    string   `json:"cwd"`
	Action string   `json:"action"`
	Paths  []string `json:"paths"`
	URIs   []string `json:"uris"`
	Argv   []string `json:"argv"`
}

// ItemResult 是单个路径或 URI 的处理结果（回执的明细）。
type ItemResult struct {
	Input  string `json:"input"`            // 第二实例给出的原始参数
	Target string `json:"target,omitempty"` // 解析后的绝对路径 / URI 目标
	Kind   string `json:"kind,omitempty"`   // file | dir | uri | activate
	Status string `json:"status"`           // opened | rejected | missing | error
	Reason string `json:"reason,omitempty"`
	Window string `json:"window,omitempty"` // 承载该目标的窗口 ID
}

// Receipt 是主实例对一次转交的回执；转交失败也必须有回执或明确超时错误。
type Receipt struct {
	ID            string       `json:"id"`
	OK            bool         `json:"ok"`               // 通道与派发整体是否成功
	Cached        bool         `json:"cached,omitempty"` // 幂等缓存命中（重复 ID）
	Action        string       `json:"action"`
	Items         []ItemResult `json:"items"`
	OpenedWindows []string     `json:"opened_windows,omitempty"`
	Err           string       `json:"error,omitempty"` // 派发级错误（含 handler panic）
	At            time.Time    `json:"at"`
}

// writeFrame 写一帧：4 字节大端长度前缀 + JSON 载荷。
func writeFrame(w io.Writer, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if len(b) == 0 || len(b) > MaxFrameBytes {
		return fmt.Errorf("%w: 载荷长度 %d", ErrBadFrame, len(b))
	}
	var hdr [4]byte
	binary.BigEndian.PutUint32(hdr[:], uint32(len(b)))
	if _, err := w.Write(hdr[:]); err != nil {
		return err
	}
	_, err = w.Write(b)
	return err
}

// readFrame 读一帧并反序列化。
func readFrame(r io.Reader, v any) error {
	var hdr [4]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return err
	}
	n := binary.BigEndian.Uint32(hdr[:])
	if n == 0 || n > MaxFrameBytes {
		return fmt.Errorf("%w: 帧长度 %d", ErrBadFrame, n)
	}
	buf := make([]byte, n)
	if _, err := io.ReadFull(r, buf); err != nil {
		return err
	}
	return json.Unmarshal(buf, v)
}

// isTimeoutErr 判断是否为网络/上下文超时，统一映射到 model.ErrTimeout。
func isTimeoutErr(err error) bool {
	if errors.Is(err, model.ErrTimeout) || errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	var ne net.Error
	if errors.As(err, &ne) {
		return ne.Timeout()
	}
	return false
}
