# 快捷键冲突检测与注册回执规范

## 1. 事故复盘

| 时间 | 事件 |
|---|---|
| 10:02 | 用户报障：快捷键失效 |
| 10:05 | 定位为系统输入法占用同一组合键 |

**根因**：向系统层注册快捷键时没有回执（或注册方未检查回执），注册失败被当成成功，应用内状态显示“已绑定”，实际系统侧未生效。

**统计证据**（本机快捷键与系统键位盘点）：

- 冲突占比约 **20%**，且多数为组合键——单键几乎不冲突，冲突集中在 `Ctrl/Cmd/Alt/Super + 键` 区间，正好是全局快捷键的主力写法；
- 没有回执时，应用自身无法区分“绑定成功”和“被抢占”，冲突只能靠用户按了没反应再上报。**发现延迟 ≈ 用户忍耐时长**（本次 3 分钟），且用户不会对每个失效键都上报，真实漏报高于观测值。

**结论**：全局快捷键不允许存在“无回执注册”和“静默失败”两条路径，检测必须前置到注册时刻，而不是等用户触发。

## 2. 必须检测冲突的键位集合

### 2.1 集合定义（代码：`internal/hotkey/reserved.go`）

```
必检集合 = 应用注册的每一个全局键位 ∪ 当前平台静态保留位
```

准入规则：

1. **无免检绑定**。应用每注册一个全局键，`Detector.MustCheck()` 强制把该键纳入集合，新增绑定自动扩集，不允许加白跳过；
2. 静态保留位按四档来源维护，命中任一档即拦截，不调用系统注册；
3. 顺序触发类（如连按 5 次 Shift 的粘滞键）无法表达为单个组合键，用 `SpecialReserved` 单独列出，检测逻辑在接入层对原始按键流匹配；
4. 静态表是基线。生产装配还必须叠加**动态来源**：系统已注册键位枚举（Windows `RegisterHotKey` 回执 / macOS Carbon `RegisterEventHotKey` / Linux X11 键位抓取结果）与当前输入法键位清单，动态来源通过 `AckFunc` 回执进入同一套判定。

### 2.2 静态保留位基线（数量由代码统计，可复算）

| 平台 | 总数 | 输入法 IME | 系统外壳 | 无障碍 | 桌面/窗口管理 |
|---|---|---|---|---|---|
| windows | 30（含 2 条顺序类） | 6 | 12 | 6 | 6 |
| macos | 24 | 4 | 12 | 1 | 7 |
| linux | 15 | 2 | 5 | 1 | 7 |

复算方式（在模块内临时建 main 调用，internal 包不可模块外引用）：

```go
d := hotkey.NewDetector(runtime.GOOS)
d.ReservedByTier()      // 分级计数
len(d.MustCheck(nil))   // 组合键必检集合大小
d.SpecialReserved()     // 顺序触发类
```

### 2.3 最高危：IME 档全量清单（事故来源，逐条必检）

| 键位 | 平台 | 占用方 |
|---|---|---|
| Ctrl+Space | 全平台 | 中英文切换（本次事故键位） |
| Ctrl+Shift | windows | 输入法切换（纯修饰键组合，解析器已支持） |
| Alt+Shift | windows | 输入语言切换 |
| Ctrl+Period | 全平台 | 表情/符号面板 |
| Ctrl+Comma | macos | 符号面板 |
| Ctrl+Alt+F | macos | 简繁切换 |
| Super+Space | macos | 输入法切换 |
| Ctrl+Alt+Space | linux | 候选/软键盘 |
| Ctrl+Shift+E | windows | 英文模式 |
| Ctrl+Shift+K | windows | 软键盘 |

其余三档（系统外壳/无障碍/桌面管理）的完整条目即 `defaultReserved()`，按平台过滤后生效；跨平台条目（如 Alt+Tab、Alt+F4、PrintScreen）在任何平台都命中。

### 2.4 双重检测

- **静态/动态保留位检测**：`Detector.CheckReserved`，命中返回占用方与分级；
- **应用内互斥检测**：`Registry.findHolder`，两个窗口抢同一键位时第二个被拦，弹窗指明先占绑定的编号。

## 3. 换绑成功率核对

### 3.1 口径（代码：`Stats` / `RebindSuccessRate`）

```
换绑成功率 = RebindOK / RebindTotal
```

分子分母的边界，防止指标被污染：

- `RebindTotal` 只统计**通过全部冲突检测、真正向系统发起注册的换绑尝试**；候选键位在检测阶段就被拦截的，只计 `RebindBlocked` + `ConflictBlocked`，不进分母（系统注册都没发生，谈不上换绑成败）；
- 回执失败（系统忙/超时）计入 `AckFailed`，绑定转挂起，**不进换绑分母**——那是系统可用性问题，不是候选选择问题；
- 无样本返回 `-1`，禁止用 0 冒充成功率。

配套指标（同一份 `Stats` 输出）：

```
冲突拦截率 = ConflictBlocked / RegisterTotal      // 本机盘点基线约 20%，上线后持续比对
回执失败率 = AckFailed / RegisterTotal
挂起恢复率 = RecheckOK / RecheckTotal
```

### 3.2 验收与核对方式

- 单元测试 `TestRebindSuccessRate` 构造“拦截 1 次 + 回执失败 1 次 + 成功 1 次”的混合样本，断言成功率严格为 0.5、拦截项不进分母、回执失败不进分母——口径被测试锁死，后续改统计必须先改测试；
- 生产验收建议：换绑建议流（候选生成器在接入层实现，经 `Rebind` 落地）周维度成功率 **≥ 90%**，低于阈值说明候选生成策略有问题，应回看 `RebindBlocked` 的占用方分布调整候选；
- 冲突发现延迟作为独立观测项：检测前置后，注册时刻即发现，目标值为 0，不再等于用户忍耐时长。

## 4. 提示策略：弹窗一次，回执失败降提示条，禁止静默

代码：`registry.go` + `notifier.go`，所有 UI 出口收敛到 `Notifier` 接口，测试可断言不存在静默路径。

| 失败情形 | 处置 | 提示形态 | 绑定状态 |
|---|---|---|---|
| 命中保留位/应用内冲突 | 不调用系统注册，直接返回 `ErrConflict` | **阻断弹窗一次**，文案含窗口名、键位、占用方 | 不创建绑定 |
| 系统回执失败 | 返回原始错误，**不得当成功** | 降级为**非阻断提示条**，说明窗口、键位、失败原因、将自动重试 | `pending` 挂起 |
| 挂起后重试成功 | 收起提示条 | — | 转 `active` |
| 挂起后重试仍失败 | 保留原提示条，不重复弹窗 | 提示条维持 | 保持 `pending` |
| 换绑成功 | 收起该绑定的提示条 | — | 转 `active` |

弹窗文案模板（满足“让用户知道哪个窗口的键位被占”）：

```
窗口「{Window}」的快捷键 {Chord} 已被{Owner}占用，请换绑
```

回执失败提示条模板：

```
窗口「{Window}」的快捷键 {Chord} 注册失败（{原因}），已挂起并将自动重试
```

## 5. 落地清单与测试映射

| 需求 | 实现 | 锁定测试 |
|---|---|---|
| 键位规范化、纯修饰键组合 | `chord.go` | `TestParseChordCanonical` / `TestParseChordErrors` |
| 必检集合与四档保留位 | `reserved.go` | `TestDetectorReserved` / `TestMustCheckExpandsWithRegistered` |
| 冲突拦截 + 弹窗一次、不触达系统 | `Registry.Register` | `TestRegisterConflictBlocksAndAlerts` |
| 应用内互斥 | `findHolder` | `TestRegisterInAppConflict` |
| 回执失败挂起 + 提示条、重试恢复 | `Register` / `Recheck` | `TestAckFailureDegradesToBannerNotSilence` |
| 换绑成功率口径 | `Stats.RebindSuccessRate` | `TestRebindSuccessRate` |
| 移除与空样本哨兵 | `Unregister` | `TestRebindNotFoundAndUnregister` / `TestEmptyStatsRateSentinel` |

生产接入待办（本仓库为骨架，不含真实 OS 调用）：

1. 实现真实 `AckFunc`：包装各平台注册 API，**以系统返回值为唯一成功依据**，禁止“调用即成功”；
2. 接入真实 `Notifier`（模态对话框 / 全局提示条组件）；
3. 周期性 `Recheck("")` 重试挂起绑定（建议随窗口激活或 30s 定时器触发）；
4. 动态枚举系统与 IME 键位，补充静态表之外的占用方信息。
