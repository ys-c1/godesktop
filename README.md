# godesktop

桌面端骨架：窗口栈与布局恢复、IPC 请求响应配对、托盘菜单规则、生命周期与单实例、灰度更新；
拖放模块提供扩展名/文件头判定、悬停节流，以及**同名冲突显式策略、覆盖前回收与一键找回、
策略记忆、平台大小写规则**。

- `internal/window/` Z 序、夹屏、快照恢复
- `internal/ipc/` 通道注册、同步调用超时、异步配对
- `internal/tray/` 启用规则与勾选状态
- `internal/lifecycle/` 单实例锁、退出排空、状态保留
- `internal/update/` 按用户哈希放量、失败率回滚
- `internal/dropzone/` 投放判定、同名策略（ask/rename/overwrite/skip）、批次内冲突规划、
  策略记忆、平台大小写规则、投放执行与策略核对语料
- `internal/recycle/` 覆盖前旧文件回收目录、清单、一键找回
- `api/drop_ipc.go` 投放/策略/回收 IPC 通道（`drop.plan`、`drop.run`、`drop.policy.*`、`recycle.*`）
- `cmd/godesktop/` 命令行演示（`demo` / `drop` / `report`）
- `cmd/strategyreport/` 生成同名策略核对表

```
make test
go run ./cmd/godesktop demo      # 原有骨架演示
go run ./cmd/godesktop drop      # 三同名事故 → 询问/记忆 → 回收一键找回 端到端演练
go run ./cmd/godesktop report    # 同名策略表：每种策略的覆盖次数与确认率
make report                      # 重新生成 docs/strategy-report.md
```

同名策略设计与核对数字见 [`docs/同名策略方案.md`](docs/同名策略方案.md)
与自动生成的 [`docs/strategy-report.md`](docs/strategy-report.md)。
