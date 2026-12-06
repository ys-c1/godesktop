# godesktop

桌面端骨架：窗口栈与布局恢复、IPC 请求响应配对、托盘菜单规则、生命周期与单实例、灰度更新。

- `internal/window/` Z 序、夹屏、快照恢复
- `internal/ipc/` 通道注册、同步调用超时、异步配对
- `internal/tray/` 启用规则与勾选状态
- `internal/lifecycle/` 单实例锁、退出排空、状态保留
- `internal/update/` 按用户哈希放量、失败率回滚
- `internal/redraw/` 自绘标题栏主题失效事件集合、平台消息归一化、强制重绘入口与主循环统一触发；含事件驱动 vs 定时重绘的残影仿真
- `cmd/godesktop/` 命令行演示

```
make test
go run ./cmd/godesktop demo
```
