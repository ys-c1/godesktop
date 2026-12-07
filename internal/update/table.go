// 本文件放基线表的默认值、按跨度建索引与配置加载校验。
package update

import (
	"encoding/json"
	"fmt"
	"os"

	"godesktop/internal/model"
)

// 默认分档（体积为示例基线，单位 MB，运维在配置里覆盖真实值）：
//
//	span=1  delta    锚点 prev     35MB
//	span=2  baseline 锚点 target-2 60MB（约为全量 40%），非强制，可回退
//	span>=3 full                   150MB
//
// 全量体积由 BaselineTable.FullSizeMB 统一给出，不占 Rows 档。
func DefaultTable() *BaselineTable {
	return &BaselineTable{
		Versions:   []string{"1.0.0", "1.1.0", "1.2.0", "1.3.0", "1.4.0"},
		FullSizeMB: 150,
		Rows: []BaselineRow{
			{Span: 1, Kind: KindDelta, AnchorRule: AnchorPrev, SizeMB: 35, Required: false},
			{Span: 2, Kind: KindBaseline, AnchorRule: AnchorTarget2, SizeMB: 60, Required: false},
		},
	}
}

// index 按 span 建 O(1) 查询索引。
func (t *BaselineTable) index() *BaselineTable {
	t.rowsBySpan = make(map[int]BaselineRow, len(t.Rows))
	for _, r := range t.Rows {
		t.rowsBySpan[r.Span] = r
	}
	return t
}

// LoadTable 从 JSON 配置读基线表并校验、建索引。
func LoadTable(path string) (*BaselineTable, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var t BaselineTable
	if err := json.Unmarshal(raw, &t); err != nil {
		return nil, err
	}
	if err := t.Validate(); err != nil {
		return nil, err
	}
	return t.index(), nil
}

// Validate 保证运维配置可用：序列非空、跨度连续从 1 起、包型与锚点自洽。
func (t *BaselineTable) Validate() error {
	if len(t.Versions) < 2 {
		return fmt.Errorf("%w: 发布序列至少需要两个版本", model.ErrBadOption)
	}
	if t.FullSizeMB <= 0 {
		return fmt.Errorf("%w: 全量包体积必须为正", model.ErrBadOption)
	}
	seen := make(map[int]bool, len(t.Rows))
	maxSpan := len(t.Versions) - 1
	for _, r := range t.Rows {
		if r.Span < 1 || r.Span > maxSpan {
			return fmt.Errorf("%w: span=%d 超出发布序列范围 1..%d", model.ErrBadOption, r.Span, maxSpan)
		}
		if seen[r.Span] {
			return fmt.Errorf("%w: span=%d 重复建档", model.ErrBadOption, r.Span)
		}
		seen[r.Span] = true
		if r.SizeMB <= 0 {
			return fmt.Errorf("%w: span=%d 体积必须为正", model.ErrBadOption, r.Span)
		}
		switch r.Kind {
		case KindDelta:
			if r.Span != 1 || r.AnchorRule != AnchorPrev {
				return fmt.Errorf("%w: delta 仅允许 span=1 且锚点 prev", model.ErrBadOption)
			}
		case KindBaseline:
			if r.Span < 2 || r.AnchorRule != AnchorTarget2 {
				return fmt.Errorf("%w: baseline 需 span>=2 且锚点 target-2", model.ErrBadOption)
			}
		case KindFull:
			return fmt.Errorf("%w: full 由 fullSizeMb 统一配置，不进分档行", model.ErrBadOption)
		default:
			return fmt.Errorf("%w: 未知包型 %s", model.ErrBadOption, r.Kind)
		}
	}
	if !seen[1] {
		return fmt.Errorf("%w: 缺少 span=1 相邻增量档", model.ErrBadOption)
	}
	t.index()
	return nil
}
