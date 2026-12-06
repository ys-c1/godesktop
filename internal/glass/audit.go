package glass

import (
	"strconv"
	"time"
)

// Outcome 是单台机器/单个环境样本的核对结果。
type Outcome struct {
	Name     string
	Capable  bool // 地面真值：该环境客观上是否支持毛玻璃
	Probe    Result
	NoProbe  Result // 不做探测、直接调用新接口的结论（旧逻辑）
	Anomaly  bool   // 界面异常：实际不支持却走了毛玻璃路径
	Degraded bool   // 安全降级：不支持且正确回到实心底
}

// AuditReport 是一批样本的汇总。
type AuditReport struct {
	Total int
	// 客观不支持的样本数，是降级成功率的分母。
	Unsupported int
	Anomalies   int // 异常样本数
	Degraded    int // 正确降级样本数
	// AnomalyRate 是异常占总样本的比例（0~1）。
	AnomalyRate float64
	// FallbackSuccessRate 是降级成功率：不支持样本中被正确降级的比例（0~1）。
	FallbackSuccessRate float64
	Outcomes            []Outcome
}

// Audit 并排核对“做探测”与“不做探测”两版在同一批环境上的表现。
//
// 不做探测的旧逻辑：只做宽松版本判断（Windows 10 及以上一律认为支持，
// 不查接口符号、不查合成器/GPU 等运行时条件），直接调用新接口——
// 这正是旧系统与精简系统上渲染出半透明灰块的根因。
// 探测版：以 Probe 的结论为准，版本与接口双条件加三道运行时闸，
// 超时同样按不支持处理，计入安全降级。
func Audit(samples []Env) AuditReport {
	rep := AuditReport{Total: len(samples)}
	for i, e := range samples {
		probed := Probe(e)
		noProbe := Result{Supported: legacyAssumeSupported(e)}

		capable := probed.Supported
		if !capable {
			rep.Unsupported++
		}
		o := Outcome{
			Name:    sampleName(i, e),
			Capable: capable,
			Probe:   probed,
			NoProbe: noProbe,
		}
		// 旧逻辑在不支持机器上误开毛玻璃 => 界面异常。
		o.Anomaly = !capable && noProbe.Supported
		// 新逻辑在不支持机器上正确回到实心底 => 降级成功。
		o.Degraded = !capable && !probed.Supported
		if o.Anomaly {
			rep.Anomalies++
		}
		if o.Degraded {
			rep.Degraded++
		}
		rep.Outcomes = append(rep.Outcomes, o)
	}
	if rep.Total > 0 {
		rep.AnomalyRate = float64(rep.Anomalies) / float64(rep.Total)
	}
	if rep.Unsupported > 0 {
		rep.FallbackSuccessRate = float64(rep.Degraded) / float64(rep.Unsupported)
	} else {
		rep.FallbackSuccessRate = 1 // 没有需要降级的样本，视为全部成功
	}
	return rep
}

// TimedAudit 把限时探测的超时语义也纳入核对：超时按不支持处理。
// timeout 内拿到环境就用 Probe，超时则合成不支持结论，
// 与 Service 的裁决口径完全一致。
func TimedAudit(samples []Env, detect func(Env) (Env, error), limit time.Duration) AuditReport {
	rep := AuditReport{Total: len(samples)}
	for i, e := range samples {
		truth := Probe(e)
		got := timedOnce(e, detect, limit)

		if !truth.Supported {
			rep.Unsupported++
		}
		o := Outcome{Name: sampleName(i, e), Capable: truth.Supported, Probe: got}
		o.Anomaly = !truth.Supported && got.Supported
		o.Degraded = !truth.Supported && !got.Supported
		if o.Anomaly {
			rep.Anomalies++
		}
		if o.Degraded {
			rep.Degraded++
		}
		rep.Outcomes = append(rep.Outcomes, o)
	}
	if rep.Total > 0 {
		rep.AnomalyRate = float64(rep.Anomalies) / float64(rep.Total)
	}
	if rep.Unsupported > 0 {
		rep.FallbackSuccessRate = float64(rep.Degraded) / float64(rep.Unsupported)
	} else {
		rep.FallbackSuccessRate = 1
	}
	return rep
}

// timedOnce 复刻 Service 的单样本限时探测，供审计独立调用。
func timedOnce(e Env, detect func(Env) (Env, error), limit time.Duration) Result {
	type msg struct {
		env Env
		err error
	}
	done := make(chan msg, 1)
	go func() {
		got, err := detect(e)
		done <- msg{got, err}
	}()
	select {
	case m := <-done:
		if m.err != nil {
			return unsupportedResult(limit, false, "探测流程报错："+m.err.Error())
		}
		return Probe(m.env)
	case <-time.After(limit):
		return unsupportedResult(limit, true, "探测超时，按不支持处理")
	}
}

// legacyAssumeSupported 复刻不做能力探测的旧版本判断：
// Windows 10（build 10240）及以上、macOS 10.10 及以上即认为支持，
// 不校验接口符号是否存在，也不看合成器、透明表面、GPU 等运行时条件。
func legacyAssumeSupported(e Env) bool {
	switch e.Platform {
	case "windows":
		return e.OSBuild >= 10240
	case "darwin":
		return cmpVer(e.OSVer, macVibrancy) >= 0
	default:
		return false
	}
}

func sampleName(i int, e Env) string {
	if e.Platform == "windows" {
		return e.Platform + "-build-" + strconv.Itoa(e.OSBuild)
	}
	return e.Platform + "-" + strconv.Itoa(e.OSVer[0]) + "." + strconv.Itoa(e.OSVer[1])
}
