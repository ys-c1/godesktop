# godesktop

桌面端骨架：窗口栈与布局恢复、IPC 请求响应配对、托盘菜单规则、生命周期与单实例、灰度更新。

- `internal/window/` Z 序、夹屏、快照恢复
- `internal/ipc/` 通道注册、同步调用超时、异步配对
- `internal/tray/` 启用规则与勾选状态
- `internal/lifecycle/` 单实例锁、退出排空、状态保留
- `internal/update/` 按用户哈希放量、失败率回滚、按版本跨度分档选基线
- `cmd/godesktop/` 命令行演示

```
make test
go run ./cmd/godesktop demo
go run ./cmd/godesktop baseline
```

## 更新包按跨度分档

跨度 `span` = 发布序列上目标版本与当前版本的序号差。分档规则：

| span | 包型 | 锚点 | 缺包回退顺序 |
| --- | --- | --- | --- |
| 0 | 不下发 | — | — |
| 1 | delta 相邻增量 | 上一版 | 全量 |
| 2 | baseline 跨度差分 | target-2 | span=1 增量链 → 全量 |
| >=3 | full 全量 | 目标版 | 全量缺失即报错，不静默降级 |

回退只能走向更稳的包型（更窄跨度的相邻链、再到全量），不能往更窄档硬选。
`required=true` 的档缺包直接返回 `ErrNotFound`，防止静默换包。

基线表按 `span` 建 O(1) 索引，运维在 `configs/baseline.example.json`
改体积与档位即可，`Selector.LookupSpan(span)` 直接查、不用现算。

### 失败率与体积核对

`simulate.go` 在显式假设下对比两种策略，默认分布令 span>=2 请求占 18%，
复现「固定相邻增量」线上 18% 的兼容性硬失败：

```
固定相邻 失败率=20.5% 平均体积=28.7MB   （span>=2 全部硬失败，无包可发）
按跨度档 失败率= 2.7% 平均体积=46.7MB   （蒙特卡洛 20 万样本复核一致）
```

假设（单增量步失败 3%、基线包 2%、全量 1%）集中在 `DefaultAssumptions()`，
接真实制品库失败率后替换即可，模型不引用任何外部数据。
