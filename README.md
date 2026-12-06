# godesktop

桌面端骨架：窗口栈与布局恢复、IPC 请求响应配对、托盘菜单规则、生命周期与单实例、灰度更新。

- `internal/window/` Z 序、夹屏、快照版本化/迁移/校验、恢复二次夹屏、历史上限
- `internal/ipc/` 通道注册、同步调用超时、异步配对
- `internal/tray/` 启用规则与勾选状态
- `internal/lifecycle/` 单实例锁、退出排空、状态保留
- `internal/update/` 按用户哈希放量、失败率回滚
- `cmd/godesktop/` 命令行演示
- `cmd/snapshot-check/` 快照有无校验 A/B 对照实验（结果落盘 `artifacts/snapshot/`）

```
make test
go run ./cmd/godesktop demo
make snapshot   # 1000 例固定语料：无校验错位 70%，迁移+校验后错位 0%
```

## 窗口快照治理

快照落盘格式带 `version` 信封（当前 `v1`），并记录 `saved_at` 与保存时屏幕拓扑；
更早的无版本号裸数组（`v0`，几何用顶层 `x/y/w/h`、`width/height` 或 Go 默认
`Bounds{X,Y,W,H}`）由 `DecodeSnapshot` 在同一条迁移管线里识别并转换，旧坐标不会读成零值。

解析后立即做整体校验：版本必须受支持、窗口数有上限、`id` 非空且唯一、
宽高与坐标落在字段范围内、Z 非负。任何一条不过——包括版本过新——整份快照判废，
恢复入口 `App.RecoverLayout` 会清空栈并打开 `DefaultLayout`，不逐条抢救损坏条目。

恢复路径相对交互打开多一次**按当前屏幕的完整夹屏**（`ClampRestore`）：
快照里位于已拔掉外接屏上的坐标，在单屏环境下会被完整收回当前屏幕
（交互 `Open` 仍只用“至少露出标题栏”的 `Clamp`，允许窗口部分移出）。

历史窗口记录由 `HistoryStore` 按 ID 去重保留，默认最多 200 条、年龄上限 365 天；
恢复时过滤超龄记录，三年前的窗口不会再被一并开出。

对照实验与数据见 `docs/window-snapshot-report.md` 与 `artifacts/snapshot/result.json`。
