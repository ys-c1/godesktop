package migrate

import (
	"encoding/json"

	"godesktop/internal/datastore"
)

// 这里用一条真实的结构演进承载回滚逻辑：
//
//	v1 的偏好记录只有 {"theme": "..."}；
//	v2 拆成 {"theme":"...","mode":"..."} 并新增一条 kind=usage 的统计记录。
//
// 升级是无损的；回退时 v2 独有的 mode 字段与 usage 统计无法落回 v1，
// 这些就是“回退数据”必须如实上报的丢失条数，不能静默吞掉。
const (
	KindPrefs = "prefs"
	KindUsage = "usage"
)

type prefsV1 struct {
	Theme string `json:"theme"`
}

type prefsV2 struct {
	Theme string `json:"theme"`
	Mode  string `json:"mode"`
}

// DemoSteps 返回 v1<->v2 的双向迁移，供程序装配与测试共用。
func DemoSteps() []Step {
	return []Step{
		{
			From: 1,
			To:   2,
			Up: func(recs []datastore.Record) ([]datastore.Record, error) {
				out := make([]datastore.Record, 0, len(recs)+1)
				for _, r := range recs {
					if r.Kind != KindPrefs {
						out = append(out, r)
						continue
					}
					var p prefsV1
					if err := json.Unmarshal(r.Data, &p); err != nil {
						return nil, err
					}
					b, err := json.Marshal(prefsV2{Theme: p.Theme, Mode: "auto"})
					if err != nil {
						return nil, err
					}
					r.Data = b
					out = append(out, r)
				}
				// 新版本引入 usage 统计集合。
				out = append(out, datastore.Record{ID: "usage-1", Kind: KindUsage, Data: json.RawMessage(`{"events":0}`)})
				return out, nil
			},
			Down: func(recs []datastore.Record) ([]datastore.Record, int, error) {
				out := make([]datastore.Record, 0, len(recs))
				lost := 0
				for _, r := range recs {
					switch r.Kind {
					case KindUsage:
						// v1 没有这个集合，整条无法还原，计入丢失。
						lost++
						continue
					case KindPrefs:
						var p prefsV2
						if err := json.Unmarshal(r.Data, &p); err != nil {
							return nil, 0, err
						}
						b, err := json.Marshal(prefsV1{Theme: p.Theme})
						if err != nil {
							return nil, 0, err
						}
						r.Data = b
						out = append(out, r)
					default:
						out = append(out, r)
					}
				}
				return out, lost, nil
			},
		},
	}
}
