package dropzone

import (
	"reflect"
	"testing"

	"godesktop/internal/model"
)

func sharedCriteria() Criteria {
	return Criteria{
		AllowExt: []string{".png", ".jpg"},
		Magic:    []byte{0x89, 'P', 'N', 'G'},
		MaxDepth: 2,
	}
}

func TestSharedJudgePipeline(t *testing.T) {
	c := sharedCriteria() // .png/.jpg 白名单 + PNG 头 + 最多 2 段路径
	paths := []string{"IMG.PNG", "nohead.png", "/tmp/b/x.jpg", "/tmp/c/x.exe", "/tmp/a/b/c/deep.png"}
	heads := map[string][]byte{
		"IMG.PNG":             {0x89, 'P', 'N', 'G', 0x0D},
		"/tmp/b/x.jpg":        {0xFF, 0xD8, 0xFF},
		"/tmp/a/b/c/deep.png": {0x89, 'P', 'N', 'G'},
	}
	v := Judge(c, paths, heads)
	// IMG.PNG：扩展名大小写不敏感通过、1 段深度通过、PNG 头匹配 → 唯一接受。
	if len(v.Accepted) != 1 || v.Accepted[0] != "IMG.PNG" {
		t.Fatalf("共用管线判定不对：accepted=%v rejected=%v reasons=%v", v.Accepted, v.Rejected, v.Reason)
	}
	if v.Reason["nohead.png"] != "缺少文件头字节" {
		t.Fatalf("缺文件头原因不对：%q", v.Reason["nohead.png"])
	}
	if v.Reason["/tmp/b/x.jpg"] != "目录深度超过上限" {
		t.Fatalf("x.jpg 扩展名通过但 3 段超深，应先于文件头被深度拒绝，实际：%q", v.Reason["/tmp/b/x.jpg"])
	}
	if v.Reason["/tmp/c/x.exe"] != "扩展名不在白名单" {
		t.Fatalf("exe 原因不对：%q", v.Reason["/tmp/c/x.exe"])
	}
	if v.Reason["/tmp/a/b/c/deep.png"] != "目录深度超过上限" {
		t.Fatalf("超深目录原因不对：%q", v.Reason["/tmp/a/b/c/deep.png"])
	}

	// 关掉文件头与深度限制（MaxDepth=-1 不限）后，同一份输入的 .jpg 也能通过扩展名关。
	loose := Criteria{AllowExt: []string{".png", ".jpg"}, MaxDepth: -1}
	v2 := Judge(loose, []string{"/tmp/b/x.jpg"}, nil)
	if len(v2.Accepted) != 1 || len(v2.Rejected) != 0 {
		t.Fatalf("宽松条件应接受 jpg：%+v", v2)
	}
}

func TestMainAndTrayTargetsShareVerdict(t *testing.T) {
	c := sharedCriteria()
	main, err := NewTarget("main-drop", ScopeMainWindow, model.Rect{X: 0, Y: 0, W: 1000, H: 800}, c, 2)
	if err != nil {
		t.Fatal(err)
	}
	tray, err := NewTarget("tray-drop", ScopeTray, model.Rect{X: 1800, Y: 1000, W: 120, H: 120}, c, 2)
	if err != nil {
		t.Fatal(err)
	}
	paths := []string{"a.png", "b.jpeg", "c.exe"}
	heads := map[string][]byte{"a.png": {0x89, 'P', 'N', 'G'}}

	vm := main.Judge(paths, heads)
	vt := tray.Judge(paths, heads)
	if !reflect.DeepEqual(vm.Accepted, vt.Accepted) || !reflect.DeepEqual(vm.Rejected, vt.Rejected) {
		t.Fatalf("主窗口与托盘判定必须完全一致：main=%+v tray=%+v", vm, vt)
	}
	if len(vm.Accepted) != 1 || vm.Accepted[0] != "a.png" {
		t.Fatalf("应只接受带正确头的 png：%+v", vm)
	}
	// b.jpeg 扩展名不在白名单（白名单是 .jpg）；c.exe 同理。

	reg := NewRegistry(2)
	if err := reg.Register(main); err != nil {
		t.Fatal(err)
	}
	if err := reg.Register(tray); err != nil {
		t.Fatal(err)
	}
	if got := reg.Hit(500, 400); got != main {
		t.Fatalf("主窗口坐标应命中主目标，实为 %+v", got)
	}
	if got := reg.Hit(1850, 1050); got != tray {
		t.Fatalf("托盘坐标应命中托盘目标，实为 %+v", got)
	}
	if got := reg.Hit(10, 10); got == nil || got.ID != "main-drop" {
		t.Fatalf("(10,10) 应命中主目标左上角，实为 %+v", got)
	}
	tg, v := reg.HandleAt(1850, 1050, paths, heads)
	if tg != tray || len(v.Accepted) != 1 {
		t.Fatalf("HandleAt 应路由到托盘并给出同一判定：tg=%+v v=%+v", tg, v)
	}
	// 落点不在任何目标内。
	tg, v = reg.HandleAt(5000, 5000, paths, heads)
	if tg != nil || len(v.Rejected) != 3 {
		t.Fatalf("无命中应全部拒绝：tg=%v v=%+v", tg, v)
	}
}

func TestRegistryDuplicateAndBadCriteria(t *testing.T) {
	reg := NewRegistry(2)
	t1, err := NewTarget("x", ScopeMainWindow, model.Rect{}, Criteria{AllowExt: []string{".png"}}, 2)
	if err != nil {
		t.Fatal(err)
	}
	if err := reg.Register(t1); err != nil {
		t.Fatal(err)
	}
	if err := reg.Register(t1); err == nil {
		t.Fatal("重复 ID 应报错")
	}
	if _, err := NewTarget("", ScopeTray, model.Rect{}, Criteria{}, 2); err == nil {
		t.Fatal("空 ID 应报错")
	}
	if _, err := NewTarget("y", "weird", model.Rect{}, Criteria{}, 2); err == nil {
		t.Fatal("未知 scope 应报错")
	}
	if _, err := NewTarget("z", ScopeMainWindow, model.Rect{}, Criteria{AllowExt: []string{"png"}}, 2); err == nil {
		t.Fatal("不带点的扩展名应报错")
	}
	if _, err := NewTarget("z2", ScopeMainWindow, model.Rect{}, Criteria{MaxDepth: -2}, 2); err == nil {
		t.Fatal("MaxDepth<-1 应报错")
	}
	if _, err := NewTarget("z3", ScopeMainWindow, model.Rect{}, Criteria{}, 0); err == nil {
		t.Fatal("hover throttle<1 应报错")
	}
}

func TestRegistryHoverDelegation(t *testing.T) {
	reg := NewRegistry(2)
	tg, _ := NewTarget("h", ScopeTray, model.Rect{}, Criteria{}, 2)
	if err := reg.Register(tg); err != nil {
		t.Fatal(err)
	}
	// 与 TestHoverThrottle 同一节流语义：第一次事件被节流。
	changed, inside, err := reg.Hover("h", true)
	if err != nil || changed || inside {
		t.Fatalf("第一次悬停事件应被节流：changed=%v inside=%v err=%v", changed, inside, err)
	}
	changed, inside, err = reg.Hover("h", true)
	if err != nil || !changed || !inside {
		t.Fatalf("第二次应进入悬停：changed=%v inside=%v err=%v", changed, inside, err)
	}
	if _, _, err := reg.Hover("missing", true); err == nil {
		t.Fatal("未知目标悬停应报错")
	}
}
