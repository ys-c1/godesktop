# godesktop

桌面端骨架：窗口栈与布局恢复、IPC 请求响应配对、托盘菜单规则、生命周期与单实例、灰度更新、弹窗焦点转移。

- `internal/window/` Z 序、夹屏、快照恢复
- `internal/ipc/` 通道注册、同步调用超时、异步配对
- `internal/tray/` 启用规则与勾选状态
- `internal/lifecycle/` 单实例锁、退出排空、状态保留
- `internal/update/` 按用户哈希放量、失败率回滚
- `internal/dropzone/` 文件投放白名单、文件头判定、悬停节流
- `internal/accessibility/` 读屏标签、Tab 顺序、自绘焦点框
- `internal/focus/` 弹窗焦点三类时机（进入 / 存续 / 离开）与两版对照计数

```
make test
go run ./cmd/godesktop demo
go run ./cmd/godesktop focus
```

`focus` 用同一段 50 键脚本分别跑“不转移”与“转移”两版，并排打印误输入与读屏漏读的实测数字。
