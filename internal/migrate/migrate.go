// Package migrate 管数据结构版本之间的双向迁移：升级走 Up，回滚走 Down。
// 每一步只负责相邻两个版本，引擎保证按版本号逐级、按序执行，不允许跳版本硬转。
package migrate

import (
	"fmt"
	"sort"

	"godesktop/internal/datastore"
	"godesktop/internal/model"
)

// Step 是相邻两个数据版本之间的一条双向迁移。
type Step struct {
	From int
	To   int
	// Up 把 From 版本的记录改写成 To 版本。
	Up func([]datastore.Record) ([]datastore.Record, error)
	// Down 把 To 版本的记录还原成 From 版本；返回无法无损还原的记录数（丢失条数）。
	Down func([]datastore.Record) (records []datastore.Record, lost int, err error)
}

// Engine 持有一组迁移步骤，按版本号建索引。
type Engine struct {
	steps map[int]Step // key 为 From 版本
	maxV  int
}

// New 建引擎并注册步骤，会校验版本连续、无重复、无断档。
func New(steps ...Step) (*Engine, error) {
	e := &Engine{steps: map[int]Step{}}
	for _, st := range steps {
		if st.From < 1 || st.To != st.From+1 {
			return nil, fmt.Errorf("%w: 迁移只能从 v%d 到相邻的 v%d", model.ErrBadOption, st.From, st.From+1)
		}
		if st.Up == nil || st.Down == nil {
			return nil, fmt.Errorf("%w: v%d 迁移缺少 Up/Down", model.ErrBadOption, st.From)
		}
		if _, dup := e.steps[st.From]; dup {
			return nil, fmt.Errorf("%w: v%d 迁移重复注册", model.ErrBadOption, st.From)
		}
		e.steps[st.From] = st
		if st.To > e.maxV {
			e.maxV = st.To
		}
	}
	// 校验从 v1 起连续无断档。
	froms := make([]int, 0, len(e.steps))
	for f := range e.steps {
		froms = append(froms, f)
	}
	sort.Ints(froms)
	for i, f := range froms {
		if f != i+1 {
			return nil, fmt.Errorf("%w: 迁移链断档，缺 v%d 的步骤", model.ErrBadOption, i+1)
		}
	}
	return e, nil
}

// MaxVersion 返回引擎能识别的最高数据版本，即程序内置版本。
func (e *Engine) MaxVersion() int {
	if e.maxV == 0 {
		return 1
	}
	return e.maxV
}

// Upgrade 把数据从当前版本逐级升到 target，返回最终数据。
func (e *Engine) Upgrade(d datastore.Data, target int) (datastore.Data, error) {
	if target < d.Version {
		return datastore.Data{}, fmt.Errorf("%w: Upgrade 不能降版本，请用 Downgrade", model.ErrBadOption)
	}
	cur := d
	for cur.Version < target {
		st, ok := e.steps[cur.Version]
		if !ok {
			return datastore.Data{}, fmt.Errorf("缺少 v%d 的升级步骤", cur.Version)
		}
		recs, err := st.Up(cur.Records)
		if err != nil {
			return datastore.Data{}, fmt.Errorf("v%d->v%d 升级失败: %w", cur.Version, st.To, err)
		}
		cur = datastore.Data{Version: st.To, Records: recs}
	}
	return cur, nil
}

// Downgrade 把数据从当前版本逐级降到 target，累计每一步 Down 报告的丢失条数。
// 这是“回退数据”的核心：能在程序回滚前把新结构还原成旧结构。
func (e *Engine) Downgrade(d datastore.Data, target int) (out datastore.Data, lost int, err error) {
	if target > d.Version {
		return datastore.Data{}, 0, fmt.Errorf("%w: Downgrade 不能升版本，请用 Upgrade", model.ErrBadOption)
	}
	cur := d
	totalLost := 0
	for cur.Version > target {
		st, ok := e.steps[cur.Version-1]
		if !ok {
			return datastore.Data{}, 0, fmt.Errorf("缺少 v%d 的回退步骤", cur.Version)
		}
		recs, n, err := st.Down(cur.Records)
		if err != nil {
			return datastore.Data{}, 0, fmt.Errorf("v%d->v%d 回退失败: %w", cur.Version, st.From, err)
		}
		totalLost += n
		cur = datastore.Data{Version: st.From, Records: recs}
	}
	return cur, totalLost, nil
}
