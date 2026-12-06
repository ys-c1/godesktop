# godesktop

桌面端骨架：窗口栈与布局恢复、IPC 请求响应配对、托盘菜单规则、生命周期与单实例、灰度更新。

- `internal/window/` Z 序、夹屏、快照恢复
- `internal/ipc/` 通道注册、同步调用超时、异步配对
- `internal/tray/` 启用规则与勾选状态
- `internal/lifecycle/` 单实例锁、退出排空、状态保留
- `internal/update/` 按用户哈希放量、失败率回滚
- `internal/hotkey/` 快捷键冲突检测、注册回执、弹窗/提示条降级、换绑成功率（见 `docs/hotkey-conflict-spec.md`）
- `internal/accessibility/` 无障碍标签与焦点顺序
- `internal/dropzone/` 文件投放双判定、悬停节流
- `cmd/godesktop/` 命令行演示

```
make test
go run ./cmd/godesktop demo
```
