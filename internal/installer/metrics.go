package installer

import "sort"

// Metrics 是安装尝试的统计。
type Metrics struct {
	Total    int `json:"total"`
	Elevated int `json:"elevated"` // 走管理员权限的尝试
	User     int `json:"user"`     // 走普通账户权限的尝试（含降级）
	Failed   int `json:"failed"`
	Silent   int `json:"silent"` // 失败且提权没有任何回执
}

// FailedPercent 返回失败占比。
func (m Metrics) FailedPercent() float64 {
	if m.Total == 0 {
		return 0
	}
	return float64(m.Failed) * 100 / float64(m.Total)
}

// SilentPercent 返回静默失败占比。
func (m Metrics) SilentPercent() float64 {
	if m.Total == 0 {
		return 0
	}
	return float64(m.Silent) * 100 / float64(m.Total)
}

// AccountMetrics 按账户权限拆分的统计。
type AccountMetrics struct {
	Admin    Metrics `json:"admin"`
	Standard Metrics `json:"standard"`
}

// Total 返回两种账户的合计。
func (a AccountMetrics) Total() Metrics { return add(a.Admin, a.Standard) }

// SilentShareByAccount 返回静默失败在非管理员账户中的占比。
func (a AccountMetrics) SilentShareByAccount() float64 {
	if a.Admin.Silent+a.Standard.Silent == 0 {
		return 0
	}
	return float64(a.Standard.Silent) * 100 / float64(a.Admin.Silent+a.Standard.Silent)
}

func add(a, b Metrics) Metrics {
	return Metrics{
		Total:    a.Total + b.Total,
		Elevated: a.Elevated + b.Elevated,
		User:     a.User + b.User,
		Failed:   a.Failed + b.Failed,
		Silent:   a.Silent + b.Silent,
	}
}

// Tallies 统计每条安装路径的权限去向、失败与静默失败。
func Tallies(results []Result) AccountMetrics {
	var out AccountMetrics
	for _, r := range results {
		m := &out.Standard
		if r.Account == Admin {
			m = &out.Admin
		}
		for _, s := range r.Steps {
			m.Total++
			if s.Wing == WingElevated {
				m.Elevated++
			} else {
				m.User++
			}
			if s.Installed {
				continue
			}
			m.Failed++
			if s.Elevation != nil && s.Elevation.Silent {
				m.Silent++
			}
		}
	}
	return out
}

// DowngradeSet 返回必须降级的安装路径集合，按原路径排序。
func DowngradeSet(plans []PathPlan) []PathPlan {
	out := MustDowngrade(plans)
	sort.SliceStable(out, func(i, j int) bool { return out[i].From < out[j].From })
	return out
}

// Checklist 返回默认清单中必须降级到用户目录的安装路径集合。
func Checklist(platform Platform, home, app string) ([]PathPlan, error) {
	paths, err := DefaultPaths(platform, home, app)
	if err != nil {
		return nil, err
	}
	plans, err := PlanPaths(paths, platform, home, app)
	if err != nil {
		return nil, err
	}
	return DowngradeSet(plans), nil
}

// Comparison 是降级前后的核对结果。
type Comparison struct {
	Before              AccountMetrics `json:"before"`
	After               AccountMetrics `json:"after"`
	SilentBeforePercent float64        `json:"silentBeforePercent"`
	SilentAfterPercent  float64        `json:"silentAfterPercent"`
	FailedBeforePercent float64        `json:"failedBeforePercent"`
	FailedAfterPercent  float64        `json:"failedAfterPercent"`
	SilentOnlyFromStd   bool           `json:"silentOnlyFromStandard"`
}

// Compare 核对降级前后的失败占比，并证明静默失败是否集中在非管理员账户。
func Compare(before, after []Result) Comparison {
	b := Tallies(before)
	a := Tallies(after)
	c := Comparison{
		Before:              b,
		After:               a,
		SilentBeforePercent: b.Total().SilentPercent(),
		SilentAfterPercent:  a.Total().SilentPercent(),
		FailedBeforePercent: b.Total().FailedPercent(),
		FailedAfterPercent:  a.Total().FailedPercent(),
	}
	c.SilentOnlyFromStd = b.Standard.Silent > 0 && b.Admin.Silent == 0
	return c
}
