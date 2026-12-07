package api

import (
	"encoding/json"
	"strings"
	"testing"

	"godesktop/internal/clipboard"
	"godesktop/internal/dropzone"
	"godesktop/internal/intake"
)

// TestIntakeIPCTwoChannelsOneChain 验证 IPC 上的 drop/paste 两个通道
// 最终都落到同一个 App.Intake 链，且粘贴通道能识别文件与文本。
func TestIntakeIPCTwoChannelsOneChain(t *testing.T) {
	a := New(DefaultOptions())
	reader := clipboard.MemReader{Content: clipboard.Content{
		Files:      []string{"/tmp/from-clipboard.PNG"},
		FileOrigin: clipboard.FileOriginNative,
	}}
	ch, err := a.WireIntake(dropzone.Criteria{AllowExt: []string{".png"}, MaxDepth: 4}, reader)
	if err != nil {
		t.Fatal(err)
	}
	if a.Intake != ch {
		t.Fatal("App.Intake 应是 WireIntake 返回的同一条链")
	}

	// drop 通道：显式路径 JSON。
	dropOut, err := a.IPC.Call("intake.drop", `{"paths":["/tmp/drop-a.PNG"]}`)
	if err != nil {
		t.Fatal(err)
	}
	var dropO intake.Outcome
	if err := json.Unmarshal([]byte(dropOut), &dropO); err != nil {
		t.Fatal(err)
	}
	if dropO.Route != intake.RouteFiles || len(dropO.Accepted) != 1 || dropO.Origin != intake.OriginDrop {
		t.Fatalf("drop 通道结果不对：%+v", dropO)
	}

	// paste 通道：空载荷时用注入的剪贴板读取器（模拟 Ctrl+V 读系统剪贴板）。
	pasteOut, err := a.IPC.Call("intake.paste", "")
	if err != nil {
		t.Fatal(err)
	}
	var pasteO intake.Outcome
	if err := json.Unmarshal([]byte(pasteOut), &pasteO); err != nil {
		t.Fatal(err)
	}
	if pasteO.Route != intake.RouteFiles || len(pasteO.Accepted) != 1 ||
		pasteO.Accepted[0] != "/tmp/from-clipboard.PNG" || pasteO.Origin != intake.OriginPaste {
		t.Fatalf("paste 通道应读取剪贴板并走同一文件链：%+v", pasteO)
	}

	// paste 通道：载荷直接带文本 → 文本分支。
	textOut, err := a.IPC.Call("intake.paste", `{"text":"IPC 来的一段文本"}`)
	if err != nil {
		t.Fatal(err)
	}
	var textO intake.Outcome
	if err := json.Unmarshal([]byte(textOut), &textO); err != nil {
		t.Fatal(err)
	}
	if textO.Route != intake.RouteText || !textO.OK || textO.Text == "" {
		t.Fatalf("paste 通道文本应走文本分支：%+v", textO)
	}

	// paste 通道：坏扩展名必须返回专属文案，而不是 IPC 错误/笼统失败。
	badOut, err := a.IPC.Call("intake.paste", `{"paths":["/tmp/evil.exe"]}`)
	if err != nil {
		t.Fatal(err)
	}
	var badO intake.Outcome
	if err := json.Unmarshal([]byte(badOut), &badO); err != nil {
		t.Fatal(err)
	}
	if badO.OK || len(badO.Faults) != 1 || badO.Faults[0].Message != dropzone.ReasonExtRejected {
		t.Fatalf("坏扩展名应保留专属文案：%+v", badO)
	}
	if !strings.Contains(badOut, dropzone.ReasonExtRejected) {
		t.Fatalf("IPC 回包应包含分支文案：%s", badOut)
	}
}

// TestIntakeIPCDuplicateRegistration 验证重复装配不会静默覆盖通道。
func TestIntakeIPCDuplicateRegistration(t *testing.T) {
	a := New(DefaultOptions())
	if _, err := a.WireIntake(dropzone.Criteria{AllowExt: []string{".png"}}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := a.WireIntake(dropzone.Criteria{AllowExt: []string{".png"}}, nil); err == nil {
		t.Fatal("重复注册 intake 通道应报错")
	}
}
