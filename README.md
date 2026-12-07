# godesktop

桌面端骨架：窗口栈与布局恢复、IPC 请求响应配对、托盘菜单规则、生命周期与单实例、灰度更新。

- `internal/window/` Z 序、夹屏、快照恢复
- `internal/ipc/` 通道注册、同步调用超时、异步配对
- `internal/tray/` 启用规则与勾选状态
- `internal/lifecycle/` **跨进程单实例锁**（持有者标识 + 心跳 + 存活检测）、退出排空、状态保留
- `internal/update/` 按用户哈希放量、失败率回滚
- `cmd/godesktop/` 命令行演示与锁运维命令
- `cmd/lockexp/` 两版锁对照实验（真实子进程 + SIGKILL/SIGSTOP），生成 TTL 核对报告

```bash
make test                 # vet + 全部单元测试
go test -race ./...       # 含锁包的竞态检测
go run ./cmd/godesktop demo
make lock-exp             # 重跑对照实验，刷新 artifacts/lock-expiry-report.md
```

## 单实例锁

锁文件默认在 `$XDG_CONFIG_HOME/godesktop/instance.lock`（Linux 即
`~/.config/godesktop/instance.lock`），内容是带 schema 的持有者记录：

```json
{
  "schema": 1,
  "token": "32 位随机所有权凭证",
  "pid": 450596,
  "start_tick": 1340709,
  "boot_id": "9f7916ae-0a70-4213-a4ca-92134b7558c5",
  "host": "Linux",
  "acquired_unix_ns": 1796675854151611600,
  "heartbeat_unix_ns": 1796675854151611600
}
```

关键设计（对应"崩溃后新进程一直等待、界面不出现"的缺陷）：

- **持有者标识**：`pid` + 进程启动 tick（`/proc/<pid>/stat` 第 22 字段）+ `boot_id`
  三元组。同号 PID 被回收重启时 `start_tick` 不同，新进程能认出锁是"前一代"留下的。
- **心跳**：持有者每 2s 用 `Chtimes` 刷新锁文件 mtime（内容不变，读者不会读到半条 JSON）；
  心跳时间也是 TTL 兜底判据。
- **存活检测**：Linux 上通过 `/proc` 判定同代进程是否存活。持有者存活时绝不抢占
  （即使它被 SIGSTOP/睡眠/长 GC 卡住、心跳停更）；进程已死或 pid 跨代则立即接管。
- **内核仲裁**：锁文件上的非阻塞 `flock` 在进程崩溃时由内核自动释放，配合路径 inode
  复核与 `token` 校验处理接管竞态和孤儿 inode。
- **TTL 只作兜底**：推荐区间 **6s–30s，默认 10s**（心跳 2s；下限 = 3 个心跳）。
  有存活检测的平台上崩溃接管是毫秒级，与 TTL 无关；无 `/proc` 的平台退回纯 TTL
  （对照实现 `HeartbeatLock` 保留在 `internal/lifecycle/heartbeat_lock.go`）。

### 残留锁的手工清理（不需要重启系统）

```bash
godesktop lock status                 # 查看锁路径与持有者存活/代际状态
godesktop lock clear                  # 清理残留；存活持有者的锁默认拒绝删除
godesktop lock clear --force          # 确认持有者已卡死时强制清理（有双开窗口）
godesktop lock hold --duration 10m    # 手工持锁，便于复现崩溃/清理流程
rm -f ~/.config/godesktop/instance.lock   # 最直接的手工删除出口
```

正常崩溃残留会被新进程自动接管，通常无需手工干预；`lock clear` 与 `rm` 是兜底出口。
锁路径可用 `godesktop demo --lock-path PATH`、`godesktop lock status --path PATH`
或 `api.Options.LockPath` 覆盖。

### 实验与数据

`cmd/lockexp` 把"有存活检测（`FileLock`）"与"无检测纯 TTL（`HeartbeatLock`）"两版
摊开在同一批真实进程故障上对照：心跳抖动分布、TTL 两端（6s/30s）的误抢与启动等待、
同号 pid 代际识别、以及 100 次启动中 13 次崩溃残留的混合负载（复现一成三启动失败）。

完整结论与本次实测数字见 [`artifacts/lock-expiry-report.md`](artifacts/lock-expiry-report.md)，
原始数据见 `artifacts/lock-experiment.json`。
