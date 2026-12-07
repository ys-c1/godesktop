package window

import "godesktop/internal/redact"

// SanitizeTitle 去掉窗口标题里的文件路径与用户名：
// 绝对路径/主目录路径只保留文件基名（文档名），目录结构全部移除。
//
// 窗口标题会直接显示在标题栏并进入截图，分享截图时标题里的
// /home/<user>/... 会连同目录结构一起泄露，因此标题在进入窗口栈前就要脱敏。
//
//	"/home/ys/feedback/x/artifacts/plan.md — godesktop" -> "plan.md — godesktop"
func SanitizeTitle(title string) string {
	return redact.ScrubTitle(title).Text
}

// SanitizeTitleReport 返回带变更明细的标题脱敏结果，供预览与审计使用。
func SanitizeTitleReport(title string) redact.TitleResult {
	return redact.ScrubTitle(title)
}
