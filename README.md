# godesktop

桌面端骨架：窗口栈与布局恢复、IPC 请求响应配对、托盘菜单规则、生命周期与单实例、灰度更新。

- `internal/window/` Z 序、夹屏、快照恢复
- `internal/ipc/` 通道注册、同步调用超时、异步配对
- `internal/tray/` 启用规则与勾选状态
- `internal/lifecycle/` 单实例锁、退出排空、状态保留
- `internal/update/` 按用户哈希放量、失败率回滚
- `internal/dropzone/` 投放判定：扩展名白名单、文件头魔数、目录深度、悬停节流与统一 `Judge` 管线
- `internal/accessibility/` 屏幕阅读器标签与焦点顺序检查
- `internal/clipboard/` 剪贴板格式解析（CF_HDROP / text/uri-list / gnome-copied-files / text-plain）与文件/文本来源识别
- `internal/intake/` 粘贴与拖放共用的唯一接收链 `Chain.Submit`：来源路由、文件三关、文本校验、分支专属错误文案
- `internal/intakecheck/` 两版对照核对台引擎（标定 51% 锚点、分支台账与差值核对）
- `cmd/godesktop/` 命令行演示
- `cmd/intakesim/` 粘贴/拖放统一入口核对台

```
make test
go run ./cmd/godesktop demo
go run ./cmd/intakesim        # 两版对照 + 51% 锚点复现 + 失败数/分支数差值核对，失败时退出码 1
```

粘贴（Ctrl+V / 编辑菜单）与拖放、键盘/无障碍激活、IPC `intake.drop`/`intake.paste`
共用 `internal/intake.Chain`：粘贴先经 `clipboard` 识别来源是文件还是文本（含“文本里是
文件列表”的保守提升），文件载荷进入与拖放相同的 `dropzone.Judge`；各拒绝分支保留独立
中文文案与故障码，不会统一报“失败”。详见 `docs/paste-unified-entry.md`。
