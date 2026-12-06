# godesktop

桌面端骨架：窗口栈与布局恢复、IPC 请求响应配对、托盘菜单规则、生命周期与单实例、灰度更新。

- `internal/window/` Z 序、夹屏、快照恢复
- `internal/ipc/` 通道注册、同步调用超时、异步配对
- `internal/tray/` 启用规则与勾选状态
- `internal/autostart/` 自启状态单一事实源、必须提示场景闭集、打扰率模型、XDG 后端（见 `docs/autostart-notification.md`）
- `internal/lifecycle/` 单实例锁、退出排空、状态保留
- `internal/update/` 按用户哈希放量、失败率回滚
- `cmd/godesktop/` 命令行演示

```
make test
go run ./cmd/godesktop demo
go run ./cmd/godesktop autostart   # 自启失败提示边界：重启/系统禁用/托盘同源状态全流程
```
