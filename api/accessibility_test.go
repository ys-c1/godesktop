package api

import (
	"strings"
	"testing"
)

func TestRunNameAuditReport(t *testing.T) {
	report, code := RunNameAudit(nil)
	if code != 0 {
		t.Fatalf("名称审计应全部断言通过，code=%d\n%s", code, report)
	}
	for _, want := range []string{
		"必须补名称（含误标更正）的控件集合：4 个",
		"40.0%",
		"差值 Δ = 40.0 个百分点",
		"按钮二",
		"nameaudit: 全部证据断言通过",
	} {
		if !strings.Contains(report, want) {
			t.Fatalf("API 审计报告缺少 %q", want)
		}
	}
	// 共用托盘数据应带 i18n key，且与审计面板的托盘行同源。
	items := AppTrayItems()
	if len(items) != 3 || items[0].Key != "tray.open" || items[2].Key != "tray.exit" {
		t.Fatalf("AppTrayItems 应为 3 个带 Key 的菜单项：%+v", items)
	}
}
