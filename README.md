# godesktop

桌面端骨架：窗口栈与布局恢复、IPC 请求响应配对、托盘菜单规则、生命周期与单实例、灰度更新、快捷键可访问描述。

- `internal/window/` Z 序、夹屏、快照恢复
- `internal/ipc/` 通道注册、同步调用超时、异步配对
- `internal/tray/` 启用规则与勾选状态
- `internal/lifecycle/` 单实例锁、退出排空、状态保留
- `internal/update/` 按用户哈希放量、失败率回滚
- `internal/accessibility/` 快捷键播报（进入可访问描述）、随语言本地化、自定义键位、菜单打开刷新
- `cmd/godesktop/` 命令行演示
- `cmd/shortcutaudit/` 快捷键播报审计

```
make test
make shortcutaudit
go run ./cmd/godesktop demo
```

快捷键规范与两版差值见 `docs/shortcut-accessible-description.md`。
