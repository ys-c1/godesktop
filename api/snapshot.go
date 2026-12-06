package api

import (
	"time"

	"godesktop/internal/window"
)

// RecoveryResult 是一次启动布局恢复的结果。
type RecoveryResult struct {
	// UsedDefault 为 true 表示快照未通过迁移/校验，已整体丢弃并回默认布局。
	UsedDefault bool `json:"used_default"`
	// Reason 是回默认布局的原因（校验/版本/JSON 错误），正常恢复时为空。
	Reason string `json:"reason,omitempty"`
	// Snapshot 是成功迁移并校验后的快照（回默认时为 nil）。
	Snapshot *window.Snapshot `json:"snapshot,omitempty"`
	// Restore 是恢复计数（恢复条数、因年龄/隐藏跳过的条数）。
	Restore window.RestoreReport `json:"restore"`
}

// RecoverLayout 是启动时的布局恢复入口：
//  1. 解析快照字节，内部完成 v0→v1 迁移与版本/字段范围整体校验；
//  2. 任何错误都把坏快照整体丢弃，清空栈并打开安全默认布局；
//  3. 成功则按当前屏幕做恢复路径二次夹屏，并按 Opt.MaxRecordAge 过滤陈旧记录。
func (a *App) RecoverLayout(data []byte, now time.Time) RecoveryResult {
	snap, err := window.DecodeSnapshot(data)
	if err != nil {
		a.Windows.Reset()
		for _, w := range window.DefaultLayout(a.Windows.Screen()) {
			a.Windows.Open(w)
		}
		return RecoveryResult{UsedDefault: true, Reason: err.Error()}
	}

	a.Windows.Reset()
	rep := window.RestoreSnapshot(a.Windows, snap, now, a.Opt.MaxRecordAge)
	for _, r := range snap.Records {
		a.History.Upsert(r.Window, r.UpdatedAt)
	}
	return RecoveryResult{Snapshot: &snap, Restore: rep}
}

// RememberLayout 把当前窗口栈写入有上限的历史记录库（按 ID upsert），
// 返回写入的记录数。通常在退出落盘或定期保存时调用。
func (a *App) RememberLayout(at time.Time) int {
	wins := a.Windows.Snapshot()
	snap := window.NewSnapshot(wins, a.Windows.Screen(), at)
	for _, r := range snap.Records {
		a.History.Upsert(r.Window, r.UpdatedAt)
	}
	return len(wins)
}

// RestoreHistory 从历史记录库恢复未过期的窗口：先按年龄/条数裁剪语义过滤，
// 再经 Manager.Restore 按当前屏幕二次夹屏。三年前的记录不会被开出。
func (a *App) RestoreHistory(now time.Time) window.RestoreReport {
	a.Windows.Reset()
	n := a.History.Restore(a.Windows, now)
	return window.RestoreReport{Restored: n}
}

// PruneHistory 裁剪历史库（年龄 + 条数上限），返回剩余条数。
func (a *App) PruneHistory(now time.Time) int { return a.History.Prune(now) }
