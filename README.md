# godesktop

桌面端骨架：窗口栈与布局恢复、IPC 请求响应配对、托盘菜单规则、生命周期与单实例、灰度更新与**暂存式原子安装**。

- `internal/window/` Z 序、夹屏、快照恢复
- `internal/ipc/` 通道注册、同步调用超时、异步配对
- `internal/tray/` 启用规则与勾选状态
- `internal/lifecycle/` 单实例锁、退出排空、状态保留
- `internal/update/` 按用户哈希放量、失败率回滚；**暂存区 + 清单完整性校验 + 日志驱动原子切换 + 启动跨版本清扫**
  - `manifest.go` 完整性清单字段、SemVer、路径安全、ed25519 签名
  - `verify.go` 切换前逐字段校验（大小/SHA-256/权限/计数/清单外文件/标记）、安全 tar 解压
  - `updater.go` 写暂存 → 校验 → 预写日志 → 两条 `rename` 原子切换 → 备份收尾
  - `recover.go` 下次启动识别并清理**所有版本**遗留暂存、调和切换中途断电
  - `compare.go` 就地覆盖 vs 暂存切换两版并排故障注入对照实验
- `cmd/godesktop/` 命令行演示
- `cmd/stagebench/` 对照实验驱动，结果写 `artifacts/staged-update/result.json`

```
make test          # go vet + 全部单测（含故障注入与锚点断言）
make stagebench    # 两版对照实验：就地覆盖无法启动 17/100=17%，暂存切换 0%，
                   # 校验失败回滚 190/190=100%，切换窗口断电恢复 5/5=100%
go run ./cmd/godesktop demo
```

设计与核对结论见 `docs/staged-update-report.md`。
