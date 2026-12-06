// Package update 做灰度放量与回滚判定。
package update

import (
	"hash/fnv"

	"godesktop/internal/model"
)

// Plan 是一次灰度更新。
type Plan struct {
	Version   string
	Percent   int
	RolledOut bool
}

// ShouldOffer 按用户标识哈希决定是否下发，同一用户结果稳定。
func (p Plan) ShouldOffer(userID string) bool {
	if p.RolledOut || p.Percent <= 0 {
		return false
	}
	if p.Percent >= 100 {
		return true
	}
	h := fnv.New32a()
	_, _ = h.Write([]byte(userID + p.Version))
	return int(h.Sum32()%100) < p.Percent
}

// Decide 根据失败率决定继续、持平还是回滚，阈值为百分比。
func Decide(failPercent, limit int, p *Plan) string {
	if p == nil {
		return "skip"
	}
	if failPercent >= limit*2 {
		p.RolledOut = true
		return "rollback"
	}
	if failPercent >= limit {
		return "hold"
	}
	if p.Percent < 100 {
		p.Percent += 10
		if p.Percent > 100 {
			p.Percent = 100
		}
	}
	return "expand"
}

// Validate 检查放量比例合法。
func (p Plan) Validate() error {
	if p.Version == "" {
		return model.ErrBadOption
	}
	if p.Percent < 0 || p.Percent > 100 {
		return model.ErrBadOption
	}
	return nil
}
