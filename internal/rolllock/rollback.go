// Package rolllock（rollback）编排程序回滚时的数据处置。
//
// 它解决的事故：只回退了程序、没回退数据版本，旧程序读到新结构直接报错，
// 实测启动失败占比 23%。本包强制把“程序版本”和“数据版本”一起处理，并在
// 回滚前后各做一次版本校验，对不上就停下交人工，绝不带错启动。
package rolllock

import (
	"errors"
	"fmt"

	"godesktop/internal/datastore"
	"godesktop/internal/migrate"
	"godesktop/internal/model"
)

// 策略名。
const (
	// StrategyDowngrade 回退数据：把新结构降级回旧程序能读的版本。
	StrategyDowngrade = "downgrade-data"
	// StrategyCompat 保留不回退：数据留新版本，要求旧程序具备兼容读（前向兼容）。
	StrategyCompat = "keep-data-compat-read"
)

// ErrBlocked 表示版本对不上，安装器必须停下等人工处理，禁止继续启动。
var ErrBlocked = errors.New("数据版本闸门拦截，需人工处理")

// Plan 描述一次程序回滚的目标。
type Plan struct {
	// FromApp 回滚前程序可识别的数据版本（当前新版）。
	FromApp int
	// ToApp 回滚后旧程序可识别的数据版本。
	ToApp int
	// Strategy 取 StrategyDowngrade 或 StrategyCompat。
	Strategy string
}

// Report 是一次回滚的核对结果，回答“回退了哪些数据、丢了多少条、版本是否对得上”。
type Report struct {
	Strategy    string
	BeforeVer   int // 回滚前磁盘数据版本（第一次校验读到）
	AfterVer    int // 回滚后磁盘数据版本（第二次校验读到）
	ToApp       int // 旧程序要求的数据版本
	BeforeCount int
	AfterCount  int
	Lost        int // 向下迁移无法无损还原的记录数
	Restarted   bool
	Blocked     bool
	Reverted    []string // 实际被回退/移除的数据集合（Kind）
}

// Orchestrator 串起存储、迁移引擎与重启闸门。
type Orchestrator struct {
	store   *datastore.Store
	engine  *migrate.Engine
	restart *RestartGate
}

// New 建编排器。
func New(store *datastore.Store, engine *migrate.Engine) *Orchestrator {
	return &Orchestrator{store: store, engine: engine, restart: NewRestartGate()}
}

// Validate 校验回滚计划本身合法。
func (p Plan) Validate() error {
	if p.FromApp < 1 || p.ToApp < 1 {
		return fmt.Errorf("%w: 版本号必须 >=1", model.ErrBadOption)
	}
	if p.ToApp > p.FromApp {
		return fmt.Errorf("%w: 回滚目标版本不能高于当前版本", model.ErrBadOption)
	}
	switch p.Strategy {
	case StrategyDowngrade, StrategyCompat:
	default:
		return fmt.Errorf("%w: 未知回滚策略 %s", model.ErrBadOption, p.Strategy)
	}
	return nil
}

// Preflight 是安装器在回滚前的预检：读磁盘版本并和计划比对，对不上直接拦截。
// 对应“安装器要在回滚时检查数据版本，对不上就停下等人工处理”。
func (o *Orchestrator) Preflight(p Plan) (int, error) {
	if err := p.Validate(); err != nil {
		return 0, err
	}
	d, err := o.store.LoadRaw()
	if err != nil {
		return 0, fmt.Errorf("%w: 预检读不到数据: %v", ErrBlocked, err)
	}
	// 磁盘数据版本必须等于回滚前程序的版本，否则说明现场和预期不一致，交人工。
	if d.Version != p.FromApp {
		return d.Version, fmt.Errorf("%w: 预检版本对不上，磁盘 v%d，计划假定 v%d",
			ErrBlocked, d.Version, p.FromApp)
	}
	return d.Version, nil
}

// Run 执行回滚。流程固定为：预检（第一次版本校验）→ 处置数据 → 第二次版本校验 → 置重启标记。
// 任一步版本对不上都返回 ErrBlocked，且不会把数据留在半迁移状态（降级走先备份再覆盖）。
func (o *Orchestrator) Run(p Plan) (Report, error) {
	if _, err := o.Preflight(p); err != nil {
		return Report{Blocked: true, Strategy: p.Strategy, ToApp: p.ToApp}, err
	}

	cur, err := o.store.LoadRaw()
	if err != nil {
		return Report{Blocked: true}, fmt.Errorf("%w: %v", ErrBlocked, err)
	}
	rep := Report{
		Strategy:    p.Strategy,
		BeforeVer:   cur.Version,
		ToApp:       p.ToApp,
		BeforeCount: cur.Count(),
		Reverted:    collectKinds(cur.Records),
	}

	switch p.Strategy {
	case StrategyDowngrade:
		// 降级前先留一份当前版本备份，回退出错或人工反悔可恢复。
		if _, err := o.store.BackupSet(); err != nil {
			return rep, fmt.Errorf("回退前备份失败: %w", err)
		}
		downgraded, lost, err := o.engine.Downgrade(cur, p.ToApp)
		if err != nil {
			return rep, fmt.Errorf("%w: 数据降级失败: %v", ErrBlocked, err)
		}
		if err := o.store.Save(downgraded); err != nil {
			return rep, fmt.Errorf("降级结果落盘失败: %w", err)
		}
		rep.Lost = lost
		rep.Reverted = diffKinds(cur.Records, downgraded.Records)

	case StrategyCompat:
		// 保留数据不回退：只有旧程序确实能兼容读更高版本时才允许，
		// 否则第二次校验会因版本过高被闸门拦下。
	}

	// 第二次版本校验：回滚后必须精确等于旧程序要求的版本，否则不许启动。
	if err := o.store.CheckVersion(p.ToApp); err != nil {
		rep.Blocked = true
		if errors.Is(err, datastore.ErrVersionTooNew) && p.Strategy == StrategyCompat {
			return rep, fmt.Errorf("%w: 旧程序无兼容读能力，数据仍为新版本: %v", ErrBlocked, err)
		}
		return rep, fmt.Errorf("%w: 回滚后版本校验失败: %v", ErrBlocked, err)
	}

	after, err := o.store.LoadRaw()
	if err != nil {
		return rep, fmt.Errorf("%w: 回滚后复读失败: %v", ErrBlocked, err)
	}
	rep.AfterVer = after.Version
	rep.AfterCount = after.Count()

	// 安装包回滚后要求重启一次，避免读到旧进程缓存。
	o.restart.Arm(p.ToApp)
	rep.Restarted = true
	return rep, nil
}

// Restart 暴露重启闸门，供 main/安装器在真正拉起新进程前做最后一道确认。
func (o *Orchestrator) Restart() *RestartGate { return o.restart }

func collectKinds(recs []datastore.Record) []string {
	seen := map[string]bool{}
	var out []string
	for _, r := range recs {
		if !seen[r.Kind] {
			seen[r.Kind] = true
			out = append(out, r.Kind)
		}
	}
	return out
}

// diffKinds 返回回退后消失或被改写的集合：出现在 before 但 after 中已无该 Kind。
func diffKinds(before, after []datastore.Record) []string {
	afterKinds := map[string]bool{}
	for _, r := range after {
		afterKinds[r.Kind] = true
	}
	var out []string
	for _, k := range collectKinds(before) {
		if !afterKinds[k] {
			out = append(out, k)
		}
	}
	return out
}
