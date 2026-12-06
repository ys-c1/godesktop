// Command nameaudit 运行 godesktop 的无障碍可读名称审计：
// 列出必须补名称的控件集合，复算补名称前后读错占比差值，
// 并分开判定按钮与菜单项的默认命名规则、验证角色后缀消解与多语言解析。
//
//	go run ./cmd/nameaudit [--lang zh-CN|en-US]
//
// 全部证据断言通过时退出码 0，否则 1。
package main

import (
	"os"

	"godesktop/internal/accessibility"
)

func main() {
	os.Exit(accessibility.RunCLI(os.Args[1:], os.Stdout))
}
