# godesktop

桌面端骨架：窗口栈与布局恢复、IPC 请求响应配对、托盘菜单规则、生命周期与单实例、灰度更新。

- `internal/window/` Z 序、夹屏、快照恢复
- `internal/ipc/` 通道注册、同步调用超时、异步配对
- `internal/tray/` 启用规则与勾选状态
- `internal/lifecycle/` 单实例锁、退出排空、状态保留
- `internal/update/` 按用户哈希放量、失败率回滚
- `internal/dropzone/` 投放判定（扩展名/文件头/深度/悬停）与**投放撤销**：
  必须撤销操作集合、审计日志、载荷暂存与覆盖前备份、24h 窗口、同批级联撤销、
  撤回后凭暂存重新投放；见 [`docs/drop-undo.md`](docs/drop-undo.md)
- `cmd/godesktop/` 命令行演示
- `cmd/dropundo/` 投放撤销命令行入口（drop/list/undo/redrop/expire）
- `cmd/undoreport/` 可撤销 vs 不可撤销两版对照与成功率/磁盘差值核算

```
make test
go run ./cmd/godesktop demo

# 两版对照报告（真实文件系统 + 哈希校验，1000 起确定性事故）
make report
go run ./cmd/undoreport -out artifacts/undo-report

# 撤销入口示例
go run ./cmd/dropundo drop   -store /tmp/undo-store -dst /tmp/投件箱 a.png
go run ./cmd/dropundo list   -store /tmp/undo-store
go run ./cmd/dropundo undo   -store /tmp/undo-store <batch-id>
go run ./cmd/dropundo redrop -store /tmp/undo-store <batch-id>
```
