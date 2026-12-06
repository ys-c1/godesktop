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

// Bucket 返回用户在 100 个放量桶中的稳定桶号（0..99）。
//
// 分桶键只能包含用户维度标识 userID：同一用户在一周内的任意版本切换、
// 以及任意两次更新包发布之间，都必须落到同一个桶，运营才能按桶对账。
// 版本号属于发布维度，会随升级变化，严禁进入哈希键——历史缺陷是
// hash(userID + Version)，版本一升同一用户就被重新分桶。
func Bucket(userID string) int {
	h := fnv.New32a()
	_, _ = h.Write([]byte(userID))
	return int(h.Sum32() % 100)
}

// ShouldOffer 按用户标识哈希决定是否下发，同一用户跨版本结果稳定。
func (p Plan) ShouldOffer(userID string) bool {
	if p.RolledOut || p.Percent <= 0 {
		return false
	}
	if p.Percent >= 100 {
		return true
	}
	return Bucket(userID) < p.Percent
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
