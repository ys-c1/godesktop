# godesktop

桌面端骨架：窗口栈与布局恢复、IPC 请求响应配对、托盘菜单规则、生命周期与单实例、灰度更新。

- `internal/window/` Z 序、夹屏、快照恢复
- `internal/ipc/` 通道注册、同步调用超时、异步配对
- `internal/tray/` 启用规则与勾选状态
- `internal/lifecycle/` 单实例锁、退出排空、状态保留
- `internal/update/` 按用户哈希放量、失败率回滚
- `cmd/godesktop/` 命令行演示
- `cmd/keyaudit/` 放量键字段消融核对（产出 `artifacts/key_audit.md` / `.json`）
- `internal/dropzone/` 拖放与文件类型过滤
- `internal/accessibility/` 无障碍规则

```
make test
go run ./cmd/godesktop demo
go run ./cmd/keyaudit
```

## 灰度分桶键约定

放量桶号只由用户维度决定：`Bucket(userID) = FNV-1a32(userID) % 100`。

- `Plan.Version` 是发布维度，**不得**进入哈希键，否则版本一升同一用户就被重新分桶（实测缺陷键 `H(userID+Version)` 跨发布在 30% 放量阶段约 38% 用户翻转，稳定键 `H(userID)` 为 0%）。
- 最小字段集为 `{ userID }`：去掉 `version` 后跨版本重分桶率归零；去掉 `userID` 后全体用户坍缩到版本常量桶，约 99% 用户相对稳定桶换桶。完整核对见 `artifacts/key_audit.md`，回归断言见 `internal/update/update_test.go`。
