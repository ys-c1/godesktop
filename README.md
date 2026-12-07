# godesktop

桌面端骨架：窗口栈与布局恢复、IPC 请求响应配对、托盘菜单规则、生命周期与单实例、灰度更新。

- `internal/window/` Z 序、夹屏、快照恢复
- `internal/ipc/` 通道注册、同步调用超时、异步配对
- `internal/tray/` 启用规则与勾选状态
- `internal/lifecycle/` 单实例锁、退出排空、状态保留
- `internal/update/` 按用户哈希放量、失败率回滚
- `internal/transfer/` 入库复制：句柄失效转可重试错误、单文件三次上限、失败回收临时文件并保留原路径
- `internal/window/` 进度条支持回退，重试前退掉半途进度、不原地停住
- `cmd/godesktop/` 命令行演示

```
make test
go run ./cmd/godesktop demo
```
