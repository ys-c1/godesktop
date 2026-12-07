package api

import (
	"godesktop/internal/crashreport"
	"godesktop/internal/redact"
	"godesktop/internal/window"
)

// 崩溃转储脱敏相关类型别名，供外部调用方经 api 包使用。
type (
	CrashReport     = crashreport.Report
	CrashAudit      = crashreport.Audit
	CrashCensus     = crashreport.Census
	CrashPreview    = crashreport.PreviewResult
	CrashCheck      = crashreport.Check
	CrashFrameCheck = crashreport.FrameCheck
	CrashRoots      = crashreport.Roots
	CrashOptions    = crashreport.Options
	RedactLeak      = redact.Leak
	TitleResult     = redact.TitleResult
)

// DefaultCrashOptions 返回与本仓库匹配的脱敏选项。
func DefaultCrashOptions() CrashOptions { return crashreport.DefaultOptions() }

// SampleCrashReport 返回规范原始崩溃转储（含真实路径与行号锚点的演示样本）。
func SampleCrashReport() *CrashReport { return crashreport.Sample() }

// SanitizeCrash 在客户端脱敏一份崩溃转储，返回脱敏副本与审计结果；原报告不变。
func SanitizeCrash(r *CrashReport, opt CrashOptions) (*CrashReport, *CrashAudit) {
	return crashreport.Sanitize(r, opt)
}

// BuildCrashCensus 生成 100 项字段台账与 41% 敏感占比统计。
func BuildCrashCensus(raw, red *CrashReport) *CrashCensus {
	return crashreport.BuildCensus(raw, red)
}

// PreviewCrash 执行上传前预览闸门，OK 为 false 时不得上传。
func PreviewCrash(raw, red *CrashReport, audit *CrashAudit) *CrashPreview {
	return crashreport.Preview(raw, red, audit)
}

// VerifyCrashLocations 用本机源码核对脱敏坐标仍能落到真实文件与行。
func VerifyCrashLocations(r *CrashReport, roots CrashRoots) []CrashFrameCheck {
	return crashreport.VerifyFrames(r, roots)
}

// FindCrashLeaks 扫描文本中的路径/用户名/邮箱/密钥/IP 泄漏模式。
func FindCrashLeaks(s string) []RedactLeak { return redact.FindLeaks(s) }

// SanitizeWindowTitle 去掉窗口标题中的路径（截图分享防护）。
func SanitizeWindowTitle(title string) string { return window.SanitizeTitle(title) }

// SanitizeWindowTitleReport 返回标题脱敏明细。
func SanitizeWindowTitleReport(title string) TitleResult { return window.SanitizeTitleReport(title) }
