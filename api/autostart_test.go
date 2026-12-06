package api

import (
	"encoding/json"
	"strings"
	"testing"

	"godesktop/internal/autostart"
)

// TestAutostartSettingsIPCAndTrayShareOneStatus 验证“系统设置（IPC 快照）”
// 与“托盘菜单”读到的是同一个 Status：外部系统态变化后两边同时反映。
func TestAutostartSettingsIPCAndTrayShareOneStatus(t *testing.T) {
	a := New(DefaultOptions())
	be := &autostart.MemoryBackend{Entry: true} // 系统里已有启动项且生效
	m := autostart.New(autostart.Config{Backend: be, Store: autostart.NewMemoryStore()})
	if err := a.BindAutostart(m); err != nil {
		t.Fatal(err)
	}

	// 初始意图为关、系统项却在 => 矛盾（关闭未生效），设置快照应如实暴露。
	out, err := a.IPC.Call("autostart.status", "")
	if err != nil {
		t.Fatal(err)
	}
	var snap struct {
		Wanted bool `json:"wanted"`
		System struct {
			ReadOK   bool   `json:"readOk"`
			Entry    bool   `json:"entry"`
			Disabled bool   `json:"disabled"`
			Source   string `json:"source"`
		} `json:"system"`
		Label string `json:"label"`
	}
	if err := json.Unmarshal([]byte(out), &snap); err != nil {
		t.Fatal(err)
	}
	if !snap.System.Entry || !snap.System.ReadOK {
		t.Fatalf("设置快照应读到系统启动项：%s", out)
	}
	if !strings.Contains(snap.Label, "关闭未生效") {
		t.Fatalf("状态文案应指出矛盾：%s", snap.Label)
	}

	// 托盘菜单同读一份状态：勾选位 = EffectiveOn（此时 true，因为系统项生效，
	// 尽管用户意图是关——勾选位表达“系统当前是否自启”，与系统设置一致）。
	menu := NewTray(AutostartTrayItems(m))
	items := menu.Render()
	if len(items) != 2 || items[0].ID != AutostartToggleItemID || items[1].ID != AutostartStateItemID {
		t.Fatalf("托盘应含勾选位+状态行两项：%+v", items)
	}
	if !items[0].Checked {
		t.Fatal("托盘勾选位应与系统实测一致为 checked")
	}
	if items[1].Enabled {
		t.Fatal("状态行应为禁用菜单项（只读）")
	}
	if items[1].Label != snap.Label {
		t.Fatalf("托盘状态行 %q 与设置页文案 %q 不同源", items[1].Label, snap.Label)
	}

	// 用户在设置页打开自启。
	if _, err := a.IPC.Call("autostart.set", `{"on":true}`); err != nil {
		t.Fatal(err)
	}
	out, err = a.IPC.Call("autostart.status", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(out), &snap); err != nil {
		t.Fatal(err)
	}
	if !snap.Wanted || !strings.Contains(snap.Label, "已开启") {
		t.Fatalf("开启后快照应为已开启：%s", out)
	}
	items = NewTray(AutostartTrayItems(m)).Render()
	if !items[0].Checked {
		t.Fatal("开启后托盘勾选位应为 checked")
	}

	// 模拟系统设置禁用：下一次 status 调用的 Refresh 必须让托盘与设置同时翻为未勾选。
	be.SetDisabled(true)
	out, _ = a.IPC.Call("autostart.status", "")
	if err := json.Unmarshal([]byte(out), &snap); err != nil {
		t.Fatal(err)
	}
	if !snap.System.Disabled || !strings.Contains(snap.Label, "系统设置禁用") {
		t.Fatalf("系统禁用后设置快照应反映 M3：%s", out)
	}
	items = NewTray(AutostartTrayItems(m)).Render()
	if items[0].Checked {
		t.Fatal("系统禁用后托盘勾选位必须与系统设置一致地取消勾选")
	}
	if !strings.Contains(items[1].Label, "系统设置禁用") {
		t.Fatalf("托盘状态行应同步：%q", items[1].Label)
	}
}

func TestAutostartSetBadPayload(t *testing.T) {
	a := New(DefaultOptions())
	m := autostart.New(autostart.Config{Backend: &autostart.MemoryBackend{}})
	if err := a.BindAutostart(m); err != nil {
		t.Fatal(err)
	}
	if _, err := a.IPC.Call("autostart.set", `{"on":?"}`); err == nil {
		t.Fatal("非法 JSON 应返回错误")
	}
	if _, err := a.IPC.Call("autostart.set", `{}`); err == nil {
		t.Fatal("缺少 on 字段应返回错误")
	}
	if err := a.BindAutostart(m); err == nil {
		t.Fatal("重复绑定同一 IPC 路由应报错")
	}
	if err := a.BindAutostart(nil); err == nil {
		t.Fatal("空管理器应报错")
	}
}
