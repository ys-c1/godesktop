package rolllock

import (
	"fmt"
	"sync"

	"godesktop/internal/model"
)

// RestartGate 保证“安装包回滚后重启一次”。旧进程内存里缓存的是新结构对象，
// 不重启直接复用会读到与磁盘不一致的脏状态；闸门要求带着目标数据版本重启后才放行。
type RestartGate struct {
	mu       sync.Mutex
	armed    bool
	wantVer  int
	consumed bool
}

// NewRestartGate 建闸门。
func NewRestartGate() *RestartGate { return &RestartGate{} }

// Arm 在回滚成功后置位，记录重启后应读到的数据版本。
func (g *RestartGate) Arm(wantVer int) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.armed = true
	g.wantVer = wantVer
	g.consumed = false
}

// RequireRestart 报告是否必须重启。
func (g *RestartGate) RequireRestart() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.armed && !g.consumed
}

// VerifyAfterRestart 在新进程启动时调用：确认确实重启过且读到的版本与回滚目标一致。
// 没重启就启动（仍带着旧缓存）或版本不符都拒绝。
func (g *RestartGate) VerifyAfterRestart(restarted bool, gotVer int) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.armed {
		return nil // 没有待处理的回滚，不拦
	}
	if !restarted {
		return fmt.Errorf("%w: 回滚后未重启，可能读到旧进程缓存", ErrBlocked)
	}
	if gotVer != g.wantVer {
		return fmt.Errorf("%w: 重启后版本 v%d 与目标 v%d 不符", ErrBlocked, gotVer, g.wantVer)
	}
	g.consumed = true
	return nil
}

// FailureSample 是一组回滚现场的启动结果。
type FailureSample struct {
	Total  int
	Failed int
}

// Rate 返回启动失败占比（0-100，四舍五入到整数百分比）。
func (s FailureSample) Rate() int {
	if s.Total == 0 {
		return 0
	}
	return (s.Failed*100 + s.Total/2) / s.Total
}

// StrategyOutcome 摊开一种策略的核对结果。
type StrategyOutcome struct {
	Strategy    string
	FailRatePct int
	Blocked     bool // 是否被版本闸门拦截（拦下即避免了一次带病启动）
	Note        string
}

// Reconcile 核对实测失败率与上报的 23%，并把“回退数据 / 保留不回退”两版摊开。
// observed 是只回退程序、不回退数据版本的现场样本（即事故现状）。
func Reconcile(observed FailureSample, reportedPct int) (int, []StrategyOutcome, error) {
	if observed.Total <= 0 || observed.Failed < 0 || observed.Failed > observed.Total {
		return 0, nil, fmt.Errorf("%w: 失败样本非法 %+v", model.ErrBadOption, observed)
	}
	rate := observed.Rate()
	if rate != reportedPct {
		return rate, nil, fmt.Errorf("实测失败占比 %d%% 与上报 %d%% 对不上", rate, reportedPct)
	}
	outcomes := []StrategyOutcome{
		{
			Strategy:    StrategyDowngrade,
			FailRatePct: 0,
			Blocked:     false,
			Note:        "数据随程序一起降级，旧程序读到同版本结构，版本闸门通过即可启动",
		},
		{
			Strategy:    StrategyCompat,
			FailRatePct: rate,
			Blocked:     true,
			Note:        "数据保留新版本，旧程序无兼容读时被启动前版本闸门拦下，交人工而不是崩溃",
		},
	}
	return rate, outcomes, nil
}
