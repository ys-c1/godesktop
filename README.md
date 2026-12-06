# godesktop

桌面端骨架：窗口栈与布局恢复、IPC 请求响应配对、托盘菜单规则、生命周期与单实例、灰度更新、文件投放与无障碍命名审计。

- `internal/window/` Z 序、夹屏、快照恢复
- `internal/ipc/` 通道注册、同步调用超时、异步配对
- `internal/tray/` 启用规则与勾选状态
- `internal/lifecycle/` 单实例锁、退出排空、状态保留
- `internal/update/` 按用户哈希放量、失败率回滚
- `internal/dropzone/` 扩展名与文件头双判定、悬停节流、目录深度
- `internal/accessibility/` 可读名称缺失/重名判定、按钮与菜单项分开的默认命名规则、角色后缀消解、zh-CN/en-US 名称词典、补名前后读错占比差值
- `cmd/godesktop/` 命令行演示（`demo` 端到端；`nameaudit` 命名审计）
- `cmd/nameaudit/` 独立的无障碍命名审计命令

```
make test
make audit
go run ./cmd/godesktop demo
go run ./cmd/godesktop nameaudit
```

命名审计的完整结论与控件清单见 `docs/accessible-naming-report.md`。
