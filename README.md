# godesktop

桌面端骨架：窗口栈与布局恢复、IPC 请求响应配对、托盘菜单规则、生命周期与单实例、灰度更新。

- `internal/window/` Z 序、夹屏、快照恢复
- `internal/ipc/` 通道注册、同步调用超时、异步配对
- `internal/tray/` 启用规则与勾选状态
- `internal/lifecycle/` 单实例锁、退出排空、状态保留
- `internal/update/` 按用户哈希放量、失败率回滚；`downgrade.go` 通道切换的降级跨度区间（上界由数据结构兼容性压住，端点启动失败率与字段丢失条数核对），推导见 `internal/update/downgrade_policy.md`
- `cmd/godesktop/` 命令行演示

```
make test
go run ./cmd/godesktop demo
```
