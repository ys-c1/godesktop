# godesktop

桌面端骨架：窗口栈与布局恢复、IPC 请求响应配对、托盘菜单规则、生命周期与单实例、灰度更新。

- `internal/window/` Z 序、夹屏、快照恢复
- `internal/ipc/` 通道注册、同步调用超时、异步配对
- `internal/tray/` 启用规则与勾选状态；`tray.DropTarget` 托盘投放目标（委托 dropzone 同一判定）
- `internal/lifecycle/` 单实例锁、退出排空、状态保留
- `internal/update/` 按用户哈希放量、失败率回滚
- `internal/accessibility/` 标签缺失/重名、焦点顺序、自绘焦点框
- `internal/dropzone/` 扩展名+文件头+深度判定、悬停节流；`Registry` 统一命中主窗口/托盘投放目标
- `internal/layout/` 网格行列快照、布局 Diff（带新旧行列与顺序）、带新行列的通知文案
- `internal/narration/` 布局动画期间的朗读策略：强制暂停场景表、位置通知、按当前布局重排恢复、参数取值校验
- `internal/audit/` 确定性两版对照与参数扫描：核对读错位置次数与交互延迟
- `cmd/godesktop/` 命令行演示；`cmd/accesssim/` 无障碍核对台

```
make test
go run ./cmd/godesktop demo
go run ./cmd/accesssim
```

无障碍布局策略的取值权衡、必须暂停场景清单与核对数字见
[`docs/accessibility-layout-policy.md`](docs/accessibility-layout-policy.md)。
最近一次核对输出存档在 `artifacts/accesssim-output.txt`。
