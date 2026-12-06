package glass

import (
	"path/filepath"
	"testing"
)

// TestDefaultServiceOnUnsupportedHost 在当前（未适配）平台上验证：
// HostDetector 走平台探针，结论必须是安全降级而不是崩溃或误判支持。
func TestDefaultServiceOnUnsupportedHost(t *testing.T) {
	dir := t.TempDir()
	svc := NewDefaultService("1.0.0", dir)
	d := svc.Resolve()
	if d.Supported || d.Style != StyleSolid {
		t.Fatalf("未适配平台必须降级实心底，实为 %+v", d)
	}
	// 不支持不写缓存。
	if _, ok := svc.cache.Load(); ok {
		t.Fatal("未适配平台的不支持结论不应写缓存")
	}

	// 手动 on 仍然可用——降级后保留开关是明确需求。
	if err := svc.SetOverride(OverrideOn); err != nil {
		t.Fatal(err)
	}
	if got := svc.Resolve(); got.Style != StyleGlass || !got.Overridden {
		t.Fatalf("手动 on 应能强行开启，实为 %+v", got)
	}
	// 开关落盘在独立文件，与能力缓存互不干扰。
	prefs := NewFilePrefs(filepath.Join(dir, "glass-prefs.json"))
	if got := prefs.Load(); got != OverrideOn {
		t.Fatalf("开关应已持久化，实为 %s", got)
	}
}

func TestHostDetectorImplementsInterface(t *testing.T) {
	var _ Detector = NewHostDetector("1.0.0")
}
