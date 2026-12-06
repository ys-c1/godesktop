package handoff

import (
	"context"
	"fmt"
	"net"
	"time"

	"godesktop/internal/model"
)

// Send 作为第二实例把 req 发给主实例并等待回执。
//
// 整体交换受 timeout 约束：超时（含主实例卡住、回执迟迟不回）返回
// 包装了 model.ErrTimeout 的错误，调用方必须据此以非零码报错退出。
// 连接被拒/路径暂不存在时在截止时间内短重试，覆盖主实例刚持锁、
// socket 尚未 bind 的启动竞态。
func Send(ctx context.Context, socketPath string, req Request, timeout time.Duration) (*Receipt, error) {
	if req.ID == "" {
		req.ID = NewID()
	}
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	deadline := time.Now().Add(timeout)

	conn, err := dialWithRetry(ctx, socketPath)
	if err != nil {
		// 拨号阶段（通道不存在/拒绝连接，含启动竞态重试耗尽）属于
		// "无主实例通道"；超时保留给"请求已送达但回执超时"（主实例卡住）。
		return nil, fmt.Errorf("%w: 无法连接主实例通道 %s: %v", ErrNoPrimary, socketPath, err)
	}
	defer conn.Close()

	if err := conn.SetDeadline(deadline); err != nil {
		return nil, fmt.Errorf("设置通道截止时间失败: %w", err)
	}
	if err := writeFrame(conn, req); err != nil {
		return nil, fmt.Errorf("发送转交请求失败: %w", err)
	}

	var rec Receipt
	if err := readFrame(conn, &rec); err != nil {
		if isTimeoutErr(err) {
			return nil, fmt.Errorf("%w: 等待主实例回执超时，主实例可能卡住（请求 %s）", model.ErrTimeout, req.ID)
		}
		return nil, fmt.Errorf("读取转交回执失败: %w", err)
	}
	if rec.ID == "" {
		rec.ID = req.ID
	}
	return &rec, nil
}

// ErrNoPrimary 在无主实例监听时返回（与 ErrLocked 区分：锁说有主，
// 通道却连不上，通常意味着主实例正在启动或已异常退出）。
var ErrNoPrimary = fmt.Errorf("无主实例通道")

// dialWithRetry 在总截止时间内对瞬态连接失败做 50ms 间隔重试。
func dialWithRetry(ctx context.Context, path string) (net.Conn, error) {
	dialer := net.Dialer{Timeout: 200 * time.Millisecond}
	var lastErr error
	for {
		conn, err := dialer.DialContext(ctx, "unix", path)
		if err == nil {
			return conn, nil
		}
		lastErr = err
		if ctx.Err() != nil {
			return nil, lastErr
		}
		select {
		case <-ctx.Done():
			return nil, lastErr
		case <-time.After(50 * time.Millisecond):
		}
	}
}
