package api

import (
	"bytes"

	"godesktop/internal/accessibility"
)

// RunNameAudit 运行无障碍命名审计并返回完整文本报告与退出码
// （0 表示全部证据断言通过）。供 API 层、测试与外部脚本复用同一套判定。
func RunNameAudit(args []string) (string, int) {
	var buf bytes.Buffer
	code := accessibility.RunCLI(args, &buf)
	return buf.String(), code
}

// AppTrayItems 是演示与命名审计共用的托盘菜单数据（Key 驱动多语言名称）。
func AppTrayItems() []TrayItem {
	return accessibility.AppTrayItems()
}
