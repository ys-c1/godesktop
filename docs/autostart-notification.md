# 自启失败提示边界设计（修订稿）

> 触发场景：原设计写“自启失败就静默跳过”。评审意见不接受该处理：
> 1. 用户以为自启已开，开机后却找不到程序；
> 2. 系统禁用自启时应用没有任何回执。
> 把应用内自启状态与系统设置中的启动项摆在一起比对，**被系统禁用的状态占一成五（15%）**。
>
> 本文给出必须提示的失败场景闭集、集合外场景的打扰率证明，以及“系统设置与托盘菜单读同一状态”的实现约定。
> 代码即规格：`internal/autostart/autostart.go` 中的 `MustNotifySet` 与 `Classify`；
> 证明可执行：`internal/autostart/disturbance.go` 与 `disturbance_test.go`。

## 1. 裁决：静默跳过不成立，改为“单一事实源 + 边界提示 + 常驻回执”

静默跳过的根本问题不是“少弹了一个通知”，而是**状态链路在写入成功后就断了**：

- 应用记录的是“我请求写入过 / 本地开关是开”，从不读回系统侧真相；
- 15% 的用户其系统启动项被系统设置、策略或安全软件禁用，应用侧状态却仍显示“已开启”；
- 失败率（15% 的实际未自启）与用户感知（100% 以为已开）完全脱钩，且没有任何事件通道把矛盾送回用户。

修订后的三条原则：

1. **唯一事实源**：`autostart.Status{Wanted, System}`。`Wanted` 是用户持久意图，`System` 是每次 `Read()` 取回的系统实测状态（Linux XDG 下就是 `~/.config/autostart/<app>.desktop` 及其 `Hidden` / `X-GNOME-Autostart-enabled` / `X-KDE-Autostart-enabled` 键——与系统设置读写同一份文件）。托盘勾选位、托盘状态行、设置页 IPC 快照都由 `Status.System.EffectiveOn()` 推导，任何 UI 都不得再用“本地写成功标记”表示开启。
2. **提示按场景闭集裁决**：只有落在 `MustNotifySet`（M1–M6）的事件产生打断式通知；集合外场景只计数、更新常驻状态。
3. **打断与可见性分离**：通知是“新的、未解决的矛盾”的一次性回执（按指纹去重、episode 解除后可复发再提示）；状态本身在托盘菜单与设置页常驻可读——后者零打扰地承担“回执”职责。

判定式（`Classify`）：

```
若读回系统状态可信且 EffectiveOn == Wanted      → 成功族（集合外）
否则若错误是 ErrUnsupported                       → M6
否则若系统状态读不到（重试耗尽）                  → M5
否则若 Wanted=true：
    条目缺失且来自启动对账、自愈失败               → M4
    条目缺失且来自显式开启切换                     → M1
    条目存在但被禁用键/策略关掉                    → M3
否则（Wanted=false 但系统仍生效）                 → M2
```

判定以**读回真相**为准：写入返回错误但读回已一致，归类成功（避免把歧义/瞬时错误误报）。

## 2. 必须提示的失败场景集合 M（闭集）

| ID | 场景（`Scenario`） | 触发条件 | 若静默会发生什么 | 回执形态与动作 | 提示粒度 |
|---|---|---|---|---|---|
| M1 | `enable_write_failed` | 用户显式开启，写入/落盘系统启动项在瞬时重试耗尽后仍失败，且读回未生效 | 用户点了开关、看到（或以为）成功，开机程序不起 | 通知“开机自启未能开启”，动作 `retry` | 每次显式动作一个 episode |
| M2 | `disable_write_failed` | 用户显式关闭，删除启动项最终失败，读回仍生效 | 用户以为已关，下次开机程序仍自启（反向的状态谎言） | 通知“开机自启未能关闭”，动作 `retry` | 每次显式动作一个 episode |
| M3 | `system_disabled` | 读回证实条目存在但被系统设置/策略禁用（`Hidden=true` 等），而 `Wanted=true`。**题面 15% 主场景** | 用户在应用内看到“开”，系统设置里却是关；开机找不到程序且无人告知 | 通知“开机自启被系统设置禁用”，正文带实测来源与禁用键，动作 `open_system_settings`；托盘状态行同步显示“已被系统设置禁用” | 同一状态指纹只提示一次；状态解除后 `Close`，复发可再提示 |
| M4 | `drift_unrepaired` | 启动对账发现条目缺失（清理工具/升级/目录迁移），自动重建一次仍失败 | 正是“开机后找不到程序”的现场，且自愈没成功 | 通知“开机自启项丢失且修复失败”，动作 `retry` | 每次漂移 episode 一条 |
| M5 | `state_unknown_sticky` | 系统状态连续读取失败超过重试阈值，无法给出可信状态 | 托盘/设置若仍显示旧值就是另一种谎言；不提示则回执链整体失效 | 通知“无法读取系统自启状态”，动作 `retry`；菜单状态行显示“未知” | 按指纹去重 |
| M6 | `backend_unavailable` | 平台/环境没有自启后端（如非 Linux、配置目录不可定位），`Apply/Read` 返回 `ErrUnsupported` | 用户的开启请求 100% 无法生效却显示成功 | 通知“当前环境不支持开机自启”，动作 `none`；托盘如实显示状态 | 每次显式动作 |

集合的封闭性由 `TestMustNotifySetIsClosed` 守护：新增场景必须显式决定归属，`MustNotify` 表外一律不通知。

两个刻意的设计取舍：

- **M3 不自动改写系统禁用键。** 系统设置里的禁用可能是用户本人或管理员/MDM 的明确选择；启动对账若偷偷 `Hidden=false` 会与系统设置对抗。M3 只回执 + 引导；用户在托盘再次点击开关（`Toggle()` 按实测态请求开启）才执行修复写入——这是显式动作。
- **M4 先自愈再裁决。** 条目缺失多为可重写的漂移，`Observe` 先尝试重建并读回；成功归 `healed_drift`（集合外，静默+计数），失败才升级 M4。能自己修好的不打扰用户。

## 3. 集合外场景 O：提示它们必然抬高打扰率

| 场景 | 为什么不该打断 |
|---|---|
| `enable_ok` / `disable_ok` | 操作结果与意图一致，勾选位翻转本身就是回执；再弹“成功”是无新信息噪声 |
| `idempotent` | 目标态已成立的重复设置（如 IPC 重复下发同值），没有任何状态变化 |
| `transient_retry_ok` | 首次写遇瞬时错误（锁竞争/EBUSY），重试已成功、读回一致；提示中间失败等于虚报故障 |
| `read_transient` | 读取瞬时抖动，当次重试恢复；最终状态可信 |
| `healed_drift` | 对账发现漂移但已自动重建并读回生效，用户结果正确 |
| `acked_stable` | 同一 episode 已提示过、状态未变；重复 toast 是纯骚扰，而状态在托盘/设置里始终可见 |
| `render_only` | 打开托盘菜单/设置页触发的只读渲染，不是事件；渲染路径禁止产生通知 |
| 通知通道自身失败 / 日志遥测 / 其他应用的启动项 | 不属于本应用“意图—系统矛盾”，无法通过同一通道回执，记指标即可 |

### 3.1 形式化证明

设场景 `s` 在一个统计周期内每用户发生 `f_s` 次，每次发生产生 `k_s` 条提示；策略 `P` 的期望打扰率（每用户周期提示数）为

```
D(P) = Σ_s f_s · k_s · 1[s ∈ P]
```

边界策略 `P* = M`，且 episode 去重使 `k_s=1`（同一未解决 episode 只提示一次）。
任何把集合外场景也纳入提示的策略 `P′ = P* ∪ O` 都有

```
D(P′) − D(P*) = Σ_{s ∈ O} f_s · k_s ≥ 0
```

只要任一集合外场景在真实使用中频次为正（成功切换、每次开菜单、瞬时重试都是高频事件），增量**严格为正**。该单调性由 `TestDisturbanceDeltaMonotonic` 与 `TestDisturbanceConclusionRobustToParameters`（p∈{0.05,0.15,0.30}、周期∈{7,30,90} 扫参）机器验证。

### 3.2 用题面 15% 锚点的量级算例

`internal/autostart/disturbance.go` 的 `DefaultDisturbanceParams`：队列 1000 名“应用内意图=开”用户，周期 30 天（每天一次对账）；**`PDisabled=0.15` 是题面给定锚点**，其余频率（切换 0.5 次/人月、写失败 0.5%、漂移 2% 且自愈 80%、瞬时读 2%、菜单 4 次/人月等）是显式标注的保守示意假设——单调性结论不依赖它们的取值。

边界策略 `P*` 的提示计数（`go test -v -run TestModelAnchorIsFifteenPercent` 可复现）：

| M 场景 | 每千用户周期提示数 | 计算 |
|---|---:|---|
| M3 `system_disabled` | 150.0 | 1000 × 0.15（每 episode 一条） |
| M1 `enable_write_failed` | 2.5 | 1000 × 0.5 × 0.005 |
| M2 `disable_write_failed` | 2.0 | 1000 × 0.5 × 0.004 |
| M4 `drift_unrepaired` | 4.0 | 1000 × 0.02 × (1−0.8) |
| M5 `state_unknown_sticky` | 2.0 | 1000 × 0.002 |
| M6 | 0 | 目标 Linux 队列无此情况 |
| **合计 D(P\*)** | **160.5** | 每条都是首次出现的可行动矛盾，精度 100% |

对照策略 `P′`（集合外也提示，按发生次数）在 `P*` 基线之外的增量：

| O 场景 | 增量提示数 | 计算 |
|---|---:|---|
| `acked_stable` 同一禁用态被 30 次对账重复观测 | 4350 | 1000 × 0.15 × (30−1) |
| `render_only` 每次开菜单渲染都“汇报” | 4000 | 1000 × 4 |
| `read_transient` 瞬时读失败（重试成功） | 600 | 1000 × 30 × 0.02 |
| `enable_ok` 成功/幂等切换 | 480 | 1000 × 0.5 × 0.96 |
| `healed_drift` 已自愈漂移 | 16 | 1000 × 0.02 × 0.8 |
| `transient_retry_ok` 瞬时写重试成功 | 15 | 1000 × 0.5 × 0.03 |
| **集合外增量 ΔD** | **9461.0** | |

于是 `D(P′)=9621.5`，是 `D(P*)` 的 **≈60 倍**；提示精度（有效首次 episode 占比）从 100% 跌到 **1.7%**。即使把“重复观测”和“菜单渲染”两类频率控制问题剔除，其余纯良性结果提示（1111 条）仍是整个边界策略量的约 6.9 倍。

结论与用户的判断互为表里：

- **静默跳过（P0）**：M3 这 150/1000 的矛盾没有任何信号，错误感知率 = 15%（`FalseBeliefRateUnderSilent(0.15)`），且失败率与感知完全脱钩；
- **边界提示（P\*）**：同一 150 个 episode 各得到一条高相关、带动作的回执，同时托盘/设置常驻显示真相；总打扰约 0.16 条/人月，且 100% 是有效信息；
- **集合外也提示（P′）**：把打扰放大到约 9.6 条/人月，其中 98.3% 是用户不需要的重复或成功噪声。

## 4. “系统设置可见、托盘读到同一状态”的实现

- `autostart.Manager` 持有唯一 `Status`；`Backend` 抽象系统机制，`XDGBackend` 直接读写 XDG autostart 文件，`MemoryBackend`/`UnsupportedBackend` 供测试与无后端环境。
- 设置页通道（`api/autostart.go`）：
  - IPC `autostart.status`：先 `Refresh()` 读回最新系统真相，再返回 `Snapshot` JSON（含 `wanted`、`system.{readOk,entry,disabled,source,detail}`、`label`、`inMustSet`、`action`）；
  - IPC `autostart.set`：`{"on":bool}` → `SetWanted` → 返回同一快照。
- 托盘（`autostart.TrayItems` + `api.AutostartTrayItems`）：
  - 菜单项 `autostart`（可勾选）：`Checked = Status.EffectiveOn()`——系统实测生效态，与系统设置里的勾选同源；
  - 菜单项 `autostart-state`（只读、禁用点击）：`Label = StatusLabel(Status)`，如“自启状态：已被系统设置禁用”，把 15% 状态直接读在菜单里；
  - 打开菜单前调用 `Refresh()`（demo 与 `autostart.status` 均如此），保证不是旧缓存。
- 跨重启：`FileStore` 原子写意图 JSON；新 `Manager` 载入 `Wanted` 后 `Observe()` 与同一 XDG 目录对账。
- 去重/复发：`Policy` 以 `scn|wanted|entry|disabled|source` 为指纹，每指纹只通知一次；矛盾解除（成功/自愈）时 `Manager.trackEpisodeLocked` 调用 `Policy.Close`，状态复发可再次回执。

## 5. 验证

```
make test          # go vet ./... + go test ./...
go test -race ./internal/autostart/ ./api/
go test ./internal/autostart/ -count=20
go run ./cmd/godesktop autostart
go run ./cmd/godesktop demo
```

关键测试：

- `TestMustNotifySetIsClosed`：闭集恰好 M1–M6，集合外 8 类一律不通知；
- `TestClassifyUsesVerifiedState`：10 个分类表驱动用例，含“写入报错但读回一致不算失败”；
- `TestXDGBackendRealFileCycle`：临时目录内真实 `.desktop` 写入/解析禁用键（重复键取末值）/删除幂等；
- `TestRebootSystemDisabledIsTheFifteenPercent`：开启 → 新 Manager 模拟重启 → 外部追加 `Hidden=true`（等同系统设置禁用）→ 恰好 1 条 M3 通知、二次对账 0 条、托盘勾选与设置快照同为 false 且文案一致 → 托盘 `Toggle` 修复 → 再次禁用复发再提示（累计 2 条）；
- `TestManagerFailurePaths`：M1/M2/M4/M5/M6、瞬时重试成功静默、漂移自愈静默、幂等；
- `api/autostart_test.go`：IPC 快照与托盘菜单在初始矛盾、开启、外部禁用三次变化中始终同源；非法载荷与重复绑定报错；
- `disturbance_test.go`：15% 锚点计数、单调性、扫参稳健性、全提示精度 < 10%。

`autostart` demo 的第 6 段直接打印本文 §3.2 的算例数字，可随代码复现。

## 6. 边界与后续

- 通知投递目前是 `Notifier` 接口 + 收集实现；接真实桌面通知（`notify-send`/Freedesktop Notification）时只需实现该接口，策略与集合不变。
- `XDGBackend` 覆盖 Linux XDG；Windows/macOS 需补注册表/LaunchAgent 后端（当前返回 M6，不会假装成功）。
- `Manager` 内部有互斥锁；UI 线程与 IPC goroutine 可并发调用，但 `Backend` 实现需自身线程安全（`MemoryBackend` 已加锁，`XDGBackend` 操作单文件、依赖 OS 原子语义）。
- 打扰率算例中除 15% 外的频率为示意假设；上线后应用 `Metrics.Counts` 已按场景计数，可用真实分布替换 `DefaultDisturbanceParams` 重算阈值。
