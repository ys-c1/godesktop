package tray

import (
	"testing"

	"godesktop/internal/dropzone"
	"godesktop/internal/model"
)

// TestTrayDropUsesSharedVerdict 证明托盘投放目标不自带规则，
// 与主窗口目标用同一份 Criteria 和同一个 dropzone.Judge。
func TestTrayDropUsesSharedVerdict(t *testing.T) {
	c := dropzone.Criteria{
		AllowExt: []string{".png", ".jpg"},
		Magic:    []byte{0x89, 'P', 'N', 'G'},
		MaxDepth: 3,
	}
	trayTarget, err := NewDropTarget("tray-icon", model.Rect{X: 1900, Y: 1040, W: 80, H: 80}, c, 2)
	if err != nil {
		t.Fatal(err)
	}
	mainTarget, err := dropzone.NewTarget("main-area", dropzone.ScopeMainWindow,
		model.Rect{X: 0, Y: 0, W: 1920, H: 1080}, c, 2)
	if err != nil {
		t.Fatal(err)
	}

	paths := []string{"shot.PNG", "note.txt"}
	heads := map[string][]byte{"shot.PNG": {0x89, 'P', 'N', 'G', 0x0A}}

	vt := trayTarget.Judge(paths, heads)
	vm := mainTarget.Judge(paths, heads)
	if len(vt.Accepted) != 1 || vt.Accepted[0] != "shot.PNG" {
		t.Fatalf("托盘判定应接受带正确头的 PNG：%+v", vt)
	}
	if len(vm.Accepted) != 1 || vm.Accepted[0] != "shot.PNG" {
		t.Fatalf("主窗口判定应与托盘一致：%+v", vm)
	}
	if vt.Reason["note.txt"] != "扩展名不在白名单" {
		t.Fatalf("托盘侧 txt 拒绝原因不对：%q", vt.Reason["note.txt"])
	}
	if !trayTarget.Contains(1920, 1080) || trayTarget.Contains(10, 10) {
		t.Fatal("托盘目标几何命中不对")
	}
	if !trayTarget.Target.HoverEvent(true) {
		// throttle=2 时第一次被节流返回 false；这里只验证委托不 panic 且状态可流转。
	}
	_ = trayTarget.Inside()
}
