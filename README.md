# godesktop

桌面端骨架：窗口栈与布局恢复、IPC 请求响应配对、托盘菜单规则、生命周期与单实例、灰度更新。

- `internal/window/` Z 序、夹屏、快照恢复
- `internal/ipc/` 通道注册、同步调用超时、异步配对
- `internal/transfer/` 大载荷分片：头部含片大小、乱序按片号重组、NACK 缺片重发、阈值区间推导
- `internal/tray/` 启用规则与勾选状态
- `internal/lifecycle/` 单实例锁、退出排空、状态保留
- `internal/update/` 按用户哈希放量、失败率回滚
- `cmd/godesktop/` 命令行演示
- `cmd/chunkcheck/` 分片阈值区间与两端点内存/往返核对器

```
make test
go run ./cmd/godesktop demo
go run ./cmd/chunkcheck   # 10MiB 场景：划出 [64KiB,1MiB] 区间并核对两端点差值
```

分片设计与数值核对见 `docs/chunk-transfer.md`（输出存档 `artifacts/chunk-check-output.txt`）。
