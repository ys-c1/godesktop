# 托盘气泡点击激活：统一调用链、来源编号与去重

日期：2026-12-07　模块：`internal/activate`、`internal/tray`（`balloon.go`）、`api`
核对命令：`go run ./cmd/activatecheck`（输出存 `artifacts/activation-check-output.txt`，结构化数据 `artifacts/activation-stats.json`，分析报告 `artifacts/activation-analysis.md`）

## 1. 故障现象与根因

托盘气泡（通知）被点击后，主窗口没有前置，只有任务栏图标闪一下。

根因：气泡回调只做了"显示窗口"（等价 `win.show()` / `window.Manager.Show`，只置 `Visible=true`），**没有 Z 序置顶（raise），也没有向窗口管理器发起前台激活（activate）**。窗口虽然可见，却仍停在其他窗口后面；任务栏图标闪烁是窗口管理器的注意力提示（焦点窃取防护下激活请求被拒后的 `FlashWindow`/`flashFrame` 类信号），不是激活成功。

线上 A/B 把两版摆开：

| 版本 | 气泡回调做的事 | 用户二次点击占比（题述观测） |
|---|---|---:|
| 只显示 | `show` | 较高 |
| 显示 + 激活 | 与菜单项相同的完整激活路径 | 约为前者的 **1/2** |

两版二次点击占比差 **2 倍**，说明二次点击是"窗口没到眼前"的重试行为，气泡必须走与托盘菜单项完全相同的激活路径；两套实现各自写 `show/focus` 迟早分叉。

## 2. 激活调用链顺序（唯一路径）

`api.App.ActivateMain(src)` 是菜单与气泡共用的唯一入口，内部由 `activate.Chain.Run` 按固定顺序执行五环，每环都写 `StepRecord`（成功/失败/备注）并进入审计日志 `Chain.Runs()`：

| # | 环节 | 调用 | 职责 | 缺失后果（消融实测） |
|---|---|---|---|---|
| 1 | `show` | `Stack.Show(id)` → `window.Manager.Show` | 保证窗口已映射、取消隐藏/最小化；**不动 Z 序与焦点** | 前置失败率 14.37% → **20.14%**（+5.8pp），隐藏样本彻底不可映射 |
| 2 | `raise` | `Stack.Focus(id)` → `window.Manager.Focus` → `raise` | 应用窗口栈 Z 序置顶；对应平台 `raise`/`moveTop`/`BringWindowToTop` | → **19.90%**（+5.5pp），失去栈顶与 raise 附带前台路径 |
| 3 | `activate` | `OSPort.Activate(id)` | 向 WM 请求前台焦点：Windows `SetForegroundWindow`、X11 `_NET_ACTIVE_WINDOW`、Electron `win.focus()`；受焦点窃取策略约束可能被拒 | → **68.75%**（**+54.4pp**），主因缺口，逼近只显示版 94.97% |
| 4 | `verify` | `OSPort.Foreground()` | 回读真实前台窗口，核对 `Foreground == target`，不假设请求成功 | 真实前置结果不变（14.37%），但失去失败发现能力 |
| 5 | `attend` | `OSPort.Flash(id)` | 仅当 verify 判定未前置时，任务栏图标闪烁兜底并留痕 | 真实前置结果不变（14.37%），但失败时无兜底闪烁 |

顺序理由：**先可见 → 再抬层级 → 再请求前台 → 回读核对 → 失败兜底**。raise 必须在 activate 之前/同时，因为 WM 激活的目标应是 stacking 顶层窗口；activate 是受策略约束的异步请求，所以必须 verify 回读；闪烁是核对失败后的兜底，不能替代激活（旧实现把 WM 的闪烁误当成了"窗口已出来"）。

链不会因单步报错而中断：每环独立执行并记录错误，最终以 verify 的回读结果作为 `Result.BroughtFront`，未前置则 attend 闪烁。

## 3. 两版并排与"少一步"核对（可复现）

`internal/activate/analysis.go` 用固定种子（`Seed=20261207`，N=20000）的配对蒙特卡洛复现题述锚点：同一批会话抽样（初始状态、各环节故障、WM 放行、用户行为）喂给所有策略；实验直接驱动真实的 `Chain.run`，消融通过跳过指定环节实现。

默认参数与完整数值见 `artifacts/activation-analysis.md`。核心结果：

```
版本        前置失败率   二次点击占比
show-only   94.97%      16.16%
full-chain  14.37%       8.05%
二次点击比值 = 2.01x（题述锚点 2.00x）

单步缺失消融（全链基线 14.37%）：
  缺 show      20.14%  (+5.8pp)
  缺 raise     19.90%  (+5.5pp)
  缺 activate  68.75%  (+54.4pp)   ← 旧气泡回调恰好缺这一环
  缺 verify    14.37%  (+0.0pp，失去核对)
  缺 attend    14.37%  (+0.0pp，失去兜底)
```

确定性由 `TestExperimentDeterministic`（两次运行 `reflect.DeepEqual`）与 `TestTwoVariantsSideBySide`、`TestAblationMissingStepFailureShares` 断言守护；`go test ./internal/activate/` 即核对。

## 4. 气泡来源编号与同气泡去重

`internal/tray.BalloonCenter`：

- `Publish(title, body)` 分配全局唯一、单调递增的气泡编号 `B-0001`、`B-0002`……（也支持 `Add(Balloon{ID: ...})` 外部编号源，重复编号报错）。
- 每次点击都产生一条 `ClickEvent{BalloonID, At, First}` 进 `Clicks()` 日志——**来源气泡编号逐次留痕**，包括被去重的连点与未知/已关闭编号。
- 去重以**气泡编号为键**（不是时间窗）：同一编号只有第一次 `Click` 返回 `First=true` 并由 `api.App.ClickBalloon` 调用激活链；同一条气泡连点两次（或平台重复投递）只激活一次。不同编号各自放行一次。64 个 goroutine 并发点击同一气泡，只有 1 次放行（`TestConcurrentSameBalloonOnlyOneFirst`，`-race` 通过）。
- `Dismiss` 移除在栏气泡但保留点击与已放行记录，关闭后的迟到连点仍被吞。需要再次激活的用户走托盘菜单项——菜单路径不受气泡去重闸门限制，且与气泡共用同一条链。

`api.App.ClickBalloon` 的固定顺序：**记录点击（含编号）→ 编号去重判定 → 首次才 `ActivateMain(Source{Kind:"balloon", ID: 气泡编号})`**。

## 5. 单一实现，菜单与气泡汇合

```
托盘菜单项点击 ──► api.App.ClickMenuItem(menu, itemID)
                     │  （Render 规则：未知/禁用项不触发）
                     └──► api.App.ActivateMain(Source{Kind: "menu", ID: itemID})
                              │
托盘气泡点击 ──► api.App.ClickBalloon(balloonID)
                     │  BalloonCenter.Click：记录 B-xxxx + 同编号去重
                     └──► api.App.ActivateMain(Source{Kind: "balloon", ID: B-xxxx})
                              │
                              ▼
                     activate.Chain.Run("main", source)
                       show → raise → activate → verify → attend
                              │
                              ▼
              window.Manager（Z 序/可见性） + activate.OSPort（平台前台）
```

- 菜单侧复用既有 `tray.Menu.Render()` 启用规则：被 `Rule` 禁用或不存在的项不进链（`TestDisabledOrUnknownMenuItemDoesNotActivate`）。
- 两条入口的每次运行都在 `App.ActivationLog()` / `Chain.Runs()` 中留下带来源 `kind/id` 的审计记录；`TestMenuItemAndBalloonShareSameActivationPath` 断言菜单 1 次 + 气泡 1 次 = 链执行 2 次，同气泡第二次点击不增加执行，菜单可重复触发。
- `activate.OSPort` 是平台适配缝：骨架默认 `MemoryOS`（维护前台与闪烁计数，可 `Deny`/`Fail` 注入）；真实接入时新增一个实现（Electron/Win32/X11/Wayland），把五环接到平台 API，链本身与两个入口无需改动。`api.NewWithOS(opt, os)` 用于注入故障适配。

## 6. 测试与复现

```bash
make test                      # go vet ./... + go test ./...
go test -race ./internal/tray/ ./internal/activate/ ./api/
go run ./cmd/godesktop demo    # 菜单激活 + 同气泡连点去重 + 审计打印
go run ./cmd/activatecheck     # 两版并排 + 顺序 + 消融表
go run ./cmd/activatecheck --json > artifacts/activation-stats.json
```

新增测试：

- `internal/activate/chain_test.go`：链顺序与逐环记录、全成功路径、WM 拒绝→verify 判负→attend 闪烁、缺窗时三环各自记错不中断、审计来源、MemoryOS 开关。
- `internal/activate/analysis_test.go`：实验确定性、2x 比值区间、消融主因（缺 activate 最致命）、verify/attend 不改变真实前置。
- `internal/tray/balloon_test.go`：编号唯一、同气泡双击一次、不同气泡各一次、未知编号留痕拒绝、Dismiss 后去重保留、重复 Add 报错、64 并发仅一次放行。
- `api/api_test.go`：气泡双击仅一次链执行且日志含编号、两气泡各一次、菜单/气泡汇合同一链与审计顺序、禁用/未知菜单不激活、注入拒绝 OS 时结果如实透出并闪烁。

## 7. 真实平台接入备注

当前仓库是无 OS 依赖的逻辑骨架，`OSPort` 用内存实现表达"前台归属"。落地到真实桌面壳时：

1. 用平台后端实现 `OSPort`：`Activate` 调 `focus()`/`SetForegroundWindow`/`_NET_ACTIVE_WINDOW`；`Foreground` 回读 `getForegroundWindow`/`_NET_ACTIVE_WINDOW`/焦点窗口；`Flash` 调 `flashFrame(true)`/`FlashWindowEx`/`gtk_window_set_urgency_hint`。
2. 用户手势来源（菜单点击、气泡点击事件）是通过焦点窃取防护的关键上下文，平台调用应尽量在事件处理栈内同步发起；气泡事件若经 IPC/异步派发，需保留原始手势时间戳。
3. 仿真参数（WM 放行率等）应在接入后用真实埋点替换 `DefaultParams`，重跑 `activatecheck` 校准消融占比。
