# godesktop

桌面端骨架：窗口栈与布局恢复、IPC 请求响应配对、托盘菜单规则、生命周期与单实例、灰度更新。

- `internal/window/` Z 序、夹屏、快照恢复
- `internal/ipc/` 通道注册、同步调用超时、异步配对
- `internal/tray/` 启用规则与勾选状态
- `internal/lifecycle/` 单实例锁、退出排空、状态保留
- `internal/update/` 按用户哈希放量、失败率回滚
- `internal/datastore/` 带版本号与校验和的本地数据、备份集合
- `internal/migrate/` 数据结构版本双向迁移（升级 Up / 回退 Down，逐级执行）
- `internal/rolllock/` 回滚编排：版本闸门、两版策略、两次校验、重启闸门、失败率核对
- `cmd/godesktop/` 命令行演示

```
make test
go run ./cmd/godesktop demo
go run ./cmd/godesktop rollback-demo
```

## 回滚必须连同数据版本一起处理

只回退程序、不回退数据版本时，旧程序读到新版结构会直接报错（实测启动失败约 23%）。
`rolllock` 把程序版本与数据版本绑定，落实四条硬规则：

1. **回退集合可核对**：降级前 `BackupSet` 留底，`Report.Reverted` 给出被回退/移除的集合，
   `BeforeCount/AfterCount/Lost` 核对条数与丢失（无法无损落回旧版的记录计入 `Lost`，不静默吞掉）。
2. **版本号闸门**：`CheckVersion` 磁盘版本高于程序即 `ErrVersionTooNew`，版本对不上 `Load` 返回
   `ErrVersionMismatch`，不许启动。
3. **回滚前后各校验一次**：`Preflight`（第一次）核对现场版本，数据处置后再 `CheckVersion`（第二次），
   只校验一次会漏掉回退中途出错的情形；对不上统一返回 `ErrBlocked`，安装器停下等人工。
4. **强制重启**：`RestartGate` 在回滚后置位，新进程 `VerifyAfterRestart` 必须确认已重启且版本相符才放行，
   避免读到旧进程缓存的新结构对象。

两种策略在 `Reconcile` 中摊开：`downgrade-data`（数据随程序降级，失败 0%）与
`keep-data-compat-read`（数据保留新版，旧程序无兼容读时被闸门拦下交人工，而非崩溃）。
