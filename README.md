# godesktop

桌面端骨架：窗口栈与布局恢复、IPC 请求响应配对、托盘菜单规则、生命周期与单实例、灰度更新、拖放与无障碍、合盖唤醒时间跳变。

- `internal/window/` Z 序、夹屏、快照恢复
- `internal/ipc/` 通道注册、同步调用超时、异步配对
- `internal/tray/` 启用规则与勾选状态
- `internal/lifecycle/` 单实例锁、退出排空、状态保留
- `internal/update/` 按用户哈希放量、失败率回滚
- `internal/dropzone/` 投放双判定、悬停节流、深度限制
- `internal/accessibility/` 无障碍角色与标签核对
- `internal/wake/` 合盖唤醒：必须监听的事件集合、时间跳变事件的恰好一次广播与模块登记表（注册/注销）、各类定时器漂移模型与补齐/不补齐对照
- `cmd/godesktop/` 命令行演示
- `cmd/wakesim/` 唤醒漂移与错峰对照实验台，输出 `artifacts/wake-drift-results.json`

```
make test            # vet + 全量测试（含 wake 的并发/锁定数字断言）
make race            # wake 与 api 的 -race 并发证明
make sim             # 固定种子 20261207 复现漂移/错峰实验，刷新 artifacts/wake-drift-results.json
go run ./cmd/godesktop demo
go run ./cmd/wakesim --out /tmp/wake.json --seed 1
```

## 合盖唤醒与时间跳变（internal/wake）

事故形态：笔记本合盖再打开，窗口里的定时器一起晚了十几秒。根因是休眠期间
**单调时钟冻结、墙钟继续前进**（Linux `CLOCK_MONOTONIC` 不计休眠，Go 运行时
定时器基于单调时钟），缺口 `gap = Δwall − Δmono ≈ 休眠时长` 被不监听唤醒的
定时器永久平移进墙钟调度——漏登记的模块会一直用旧时间。

必须监听的唤醒事件集合（`wake.EventSet`，测试锁定完整性）：

| 事件 | 层级 | 来源 |
|---|---|---|
| `system-resume` | 必须 | logind `PrepareForSleep(false)` / Windows `PBT_APMRESUME*` / macOS `didWakeNotification` |
| `unlock-screen` | 必须 | logind `Session.Unlock` / `WTS_SESSION_UNLOCK` / 会话激活通知 |
| `window-visible` | 必须 | `visibilitychange→visible` / `WM_SHOWWINDOW` / MapNotify（容器、WSL2、远程桌面兜底） |
| `clock-jump` | 必须 | 进程内双时钟缺口自检，不依赖任何平台电源 API |
| `window-focus` | 建议 | `window focus` / `WM_ACTIVATE` / FocusIn（单独出现需缺口校验） |
| `pageshow` | 建议 | `pageshow(persisted=true)` / `didRestore`（WebView bfcache） |

语义保证：

- 一次休眠的多个来源信号由 `CoalesceSignals` 汇聚成**一个 Episode**，只构造并
  广播**一个 `Jump`**；`Bus` 还按 `Jump.ID` 去重，重复广播被压制。
- 多个模块各自 `Bus.Register(name, handler)`，一次广播 fan-out 给全部在册登记；
  回调 panic 隔离，不影响其他模块。
- 模块卸载必须调用 `Subscription.Unregister()`（幂等）；登记表删除条目，
  卸载后的下一次广播不再触发旧回调。只增不减的登记表会误触发（仿真中有对照计数）。
- `Detector` 用双时钟缺口做恰好一次发射并在发射后重新基线化；即使平台事件
  全部缺失，`clock-jump` 自检也能广播一次。

量化结论（`make sim`，种子 `20261207`，休眠 15s，完整报告见
`artifacts/wake-drift-report.md`、数据见 `artifacts/wake-drift-results.json`）：

- 监听缺失时五类定时器的首次漂移**都等于 15s 休眠缺口**；漂移/周期占比随
  周期不同为：防抖 0.5s → 3000%、节流 1s → 1500%、周期 10s → 150%、
  超时 12s → 125%、墙钟计划 15s → 100%；周期类的平移在后续每次发射持续。
- 40 个任务的错峰对照（碰撞窗 250ms）：不补齐（无监听）错峰率 20%（8/40）；
  朴素全量补齐 0%（38 个任务撞在唤醒同一刻）；**Jump 驱动 + 合并 + 按登记序
  均匀错峰拉平 = 100%（40/40），头条差恰好 5.00×**；换 5 个种子比值落在
  3.6–6.7，量级结论稳定。
