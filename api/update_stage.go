package api

import "godesktop/internal/update"

// RecoverUpdateStaging 是应用启动早期应调用的更新恢复入口：
// 识别并清理所有版本遗留的暂存区（失败一次不再多占一份磁盘），
// 调和切换中途断电留下的日志（补完切换或还原旧目录）。
// root 是当前安装目录；切换中途断电时该路径可能暂时不存在，恢复逻辑可处理。
func RecoverUpdateStaging(root string) (*update.RecoveryReport, error) {
	return update.RecoverOnStartup(root)
}

// RunStagedUpdateCompare 运行就地覆盖与暂存切换的两版对照实验，
// 返回含 17% 锚点、回滚成功率与恢复率的结构化报告。
func RunStagedUpdateCompare() (*update.CompareReport, error) {
	return update.RunCompare()
}
