package main

import (
	"fmt"

	"godesktop/api"
	"godesktop/internal/clipboard"
	"godesktop/internal/dropzone"
)

// demoIntake 演示拖放与粘贴收敛到同一条 intake 链，
// 以及文件/文本来源识别与各分支专属文案。
func demoIntake(app *api.App) {
	crit := dropzone.Criteria{AllowExt: []string{".png", ".jpg"}, MaxDepth: 4}
	chain, err := app.WireIntake(crit, nil)
	if err != nil {
		fmt.Println("intake 装配失败:", err)
		return
	}

	fmt.Println("--- intake 统一入口演示 ---")

	// 1) 拖放：既有可用入口。
	drop := chain.Drop([]string{"/home/ys/Pictures/landing.PNG"}, nil)
	fmt.Println("drop  :", drop.Message)

	// 2) 粘贴资源管理器复制的文件（CF_HDROP）——修复前这条路径没有入口、按了没反应。
	explorer := clipboard.Read(map[clipboard.Format][]byte{
		clipboard.FormatCFHDROP: clipboard.EncodeHDROP([]string{
			`C:\Users\ys\Pictures\copy-001.png`,
			`C:\Users\ys\Desktop\setup.exe`,
		}),
	})
	pasteFiles := chain.PasteContent(explorer)
	fmt.Println("paste 文件(资源管理器):", pasteFiles.Message)
	for _, f := range pasteFiles.Faults {
		fmt.Printf("        拒绝明细 %s [%s]: %s\n", f.Target, f.Code, f.Message)
	}

	// 3) 粘贴普通文本：识别为文本分支。
	pasteText := chain.PasteContent(clipboard.Content{Text: "这段文字来自剪贴板，应按文本接收"})
	fmt.Println("paste 文本:", pasteText.Message)

	// 4) 陷阱：剪贴板只有文本，但内容是文件列表 —— 必须提升到文件链。
	trap := chain.PasteContent(clipboard.Content{
		Text: "/home/ys/work/from-text-list-1.png\n/home/ys/work/from-text-list-2.jpg\n",
	})
	fmt.Println("paste 文本文件列表:", trap.Message)

	// 5) 空粘贴：必须有明确反馈，而不是没反应。
	empty := chain.PasteContent(clipboard.Content{})
	fmt.Println("paste 空剪贴板:", empty.Message)

	// 6) IPC 通道同样走这条链（渲染进程转发）。
	out, err := app.IPC.Call("intake.drop", `{"paths":["/srv/incoming/ipc-shot.jpg"]}`)
	if err != nil {
		fmt.Println("ipc intake.drop 错误:", err)
		return
	}
	fmt.Println("ipc intake.drop 回包:", out)
}
