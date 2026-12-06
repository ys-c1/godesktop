# godesktop

桌面端骨架：窗口栈与布局恢复、IPC 请求响应配对、托盘菜单规则、生命周期与单实例、灰度更新；另有拖放判定/无障碍检查，以及托盘气泡激活链。

- `internal/window/` Z 序、夹屏、快照恢复、`Show` 可见性
- `internal/ipc/` 通道注册、同步调用超时、异步配对
- `internal/tray/` 启用规则与勾选状态；`balloon.go` 气泡编号、点击来源记录与同气泡去重
- `internal/activate/` 托盘菜单与气泡共用的唯一激活链：show → raise → activate → verify → attend，含两版并排与缺步消融核对
- `internal/lifecycle/` 单实例锁、退出排空、状态保留
- `internal/update/` 按用户哈希放量、失败率回滚
- `internal/dropzone/`、`internal/accessibility/` 拖放判定与无障碍检查
- `cmd/godesktop/` 命令行演示（含菜单/气泡激活与去重）
- `cmd/activatecheck/` 激活链两版对比与单步缺失占比核对

```
make test
go run ./cmd/godesktop demo
go run ./cmd/activatecheck        # 两版并排 + 调用链顺序 + 消融表
```

托盘气泡点击与托盘菜单项点击都汇入 `api.App.ActivateMain` 同一条激活链；
气泡按编号去重，同一条气泡连点两次只激活一次，每次点击都记录来源气泡编号。
分析与核对证据见 `docs/tray-balloon-activation.md` 与 `artifacts/activation-analysis.md`。
