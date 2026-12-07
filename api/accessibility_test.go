package api

import (
	"testing"

	"godesktop/internal/dropzone"
	"godesktop/internal/tray"
)

// TestAppDropRegistrySharesVerdict 验证应用组合根上的 Drops 注册表
// 同时承载主窗口与托盘投放目标，二者走同一套判定。
func TestAppDropRegistrySharesVerdict(t *testing.T) {
	a := New(DefaultOptions())
	criteria := dropzone.Criteria{
		AllowExt: []string{".png"},
		Magic:    []byte{0x89, 'P', 'N', 'G'},
		MaxDepth: 3,
	}
	mainTarget, err := dropzone.NewTarget("main-drop", dropzone.ScopeMainWindow,
		Rect{X: 0, Y: 0, W: 1920, H: 1080}, criteria, 2)
	if err != nil {
		t.Fatal(err)
	}
	trayTarget, err := tray.NewDropTarget("tray-drop",
		Rect{X: 1900, Y: 1000, W: 120, H: 120}, criteria, 2)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Drops.Register(mainTarget); err != nil {
		t.Fatal(err)
	}
	if err := a.Drops.Register(trayTarget.Target); err != nil {
		t.Fatal(err)
	}
	if a.Drops.Count() != 2 {
		t.Fatalf("应注册 2 个目标，实为 %d", a.Drops.Count())
	}

	paths := []string{"a.PNG", "b.txt"}
	heads := map[string][]byte{"a.PNG": {0x89, 'P', 'N', 'G'}}
	_, vm := a.Drops.HandleAt(100, 100, paths, heads)
	tg, vt := a.Drops.HandleAt(1950, 1050, paths, heads)
	if tg.ID != "tray-drop" {
		t.Fatalf("托盘坐标应路由到 tray-drop，实为 %s", tg.ID)
	}
	if len(vm.Accepted) != 1 || vm.Accepted[0] != "a.PNG" || len(vt.Accepted) != 1 {
		t.Fatalf("主/托盘应一致接受 a.PNG：main=%+v tray=%+v", vm, vt)
	}
	if vm.Reason["b.txt"] != "扩展名不在白名单" || vt.Reason["b.txt"] != "扩展名不在白名单" {
		t.Fatalf("两侧拒绝原因应一致：main=%q tray=%q", vm.Reason["b.txt"], vt.Reason["b.txt"])
	}
}
