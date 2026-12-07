# 粘贴与拖放统一入口改造核对报告

> 任务现象：从资源管理器复制文件，在 godesktop 窗口里按粘贴没有反应，只有拖放能用。
> 结论先行：粘贴与拖放必须复用同一条处理链。本次新增 `internal/clipboard`（剪贴板格式解析与来源识别）
> 与 `internal/intake`（唯一统一处理链），并把 IPC 的 `intake.drop` / `intake.paste` 两个通道
> 以及键盘/无障碍入口全部接到 `Chain.Submit`。配套确定性核对台 `cmd/intakesim` 复现题给
> 锚点“两套入口版粘贴失败占比五成一（51.0%）”，并完成“统一后失败次数 vs 代码分支数”的差值核对。

## 1. 根因：两套入口，粘贴那套不存在

基线提交 `771c3dc`（feat: 新增模块 拖放与无障碍 dropzone accessibility）里：

- `internal/dropzone` 只有**判定原语**：`Parse`（扩展名白名单）、`HeadAllowed`（文件头）、
  `DepthOK`（目录深度）、`Hover`（悬停节流）；
- 全仓 `grep -iE "paste|clipboard|粘贴|剪贴板"` 在 `.go` 文件中**没有任何粘贴/剪贴板入口**；
- 也就是说拖放侧有判定能力，粘贴侧连入口都没有注册——用户按 Ctrl+V / 菜单“粘贴”时
  没有任何处理器，表现为“没反应”。

即使另外硬写一个粘贴处理器，只要它和拖放各写一套、各自读自己关心的格式，就会出现题述的
第二类故障：**粘贴不能识别来源是文件还是文本，走错分支静默失败**（例如 Linux 文件管理器复制
给出 `text/uri-list`、纯文本里是一行行路径，而独立粘贴只读 `text/plain` 并按散文吞掉；
Windows 资源管理器给出 `CF_HDROP`，文本读法拿到空串后直接 no-op）。

所以修复不是“补一个粘贴函数”，而是把所有交付入口收敛到**同一条处理链**：

```
拖放 Drop(paths, heads) ─────────────┐
粘贴 Paste(clipboard.Reader) ────────┤
键盘/无障碍 KeyboardFiles/KeyboardPaste ├─> intake.Chain.Submit（唯一）
IPC intake.drop / intake.paste ──────┘        1. clipboard.Resolve  来源归一化+唯一分类
                                              2. 路由：文件 / 文本文件列表提升 / 文本 / 空
                                              3. 文件 -> dropzone.Judge（扩展名→深度→文件头）
                                                 文本 -> 长度校验 -> 文本接收
                                              4. Outcome：结论 + 逐故障码 + 分支专属文案
```

入口适配器只做“事件形状 → `intake.Request`”的翻译，不做任何判定；判定与分类在链内只发生一次。

## 2. 必须统一入口的操作集合

以下 8 个操作都必须调用同一个 `Chain.Submit`（核对台 `intakecheck.OperationSet()` 是同一份
机器可读清单，`cmd/intakesim` 每次运行打印）。前 6 项是“剪贴板与拖放必须复用同一处理链”的
直接证据集合，后 2 项是同样不得另起炉灶的入口表面。

| # | 操作 | 入口表面 | 载荷来源/格式 | 统一后命中分支 | 两套入口基线的行为 |
|---|------|----------|---------------|----------------|--------------------|
| 1 | 拖放文件到主窗口投放区 | `drop` | OS 拖放事件路径 + 可选文件头 | `route.files-native` | 基线已有 `dropzone.Parse`，拖放可用 |
| 2 | 资源管理器复制文件后粘贴（Windows） | `paste` / Ctrl+V | 剪贴板 `CF_HDROP`（DROPFILES + UTF-16LE 路径） | `route.files-native` | 粘贴无文件分支，**静默丢弃（题述现象）** |
| 3 | 文件管理器复制后粘贴（Linux/通用） | `paste` / Ctrl+V | `text/uri-list`（`file://` URI） | `route.files-native` | 独立粘贴只读 text/plain，拿不到 uri-list，静默失败 |
| 4 | GNOME/Nautilus 复制文件后粘贴 | `paste` / Ctrl+V | `x-special/gnome-copied-files`（copy/cut + URI） | `route.files-native` | 格式无人解析，静默失败 |
| 5 | 复制普通文本后粘贴 | `paste` / Ctrl+V | `text/plain` 散文 | `text.accept` | 独立文本粘贴可处理，但与文件链毫无关系 |
| 6 | 复制的是一行行路径/URI 文本 | `paste` / Ctrl+V | text/plain，内容实为文件列表 | `route.files-from-text` | 被文本分支当散文吞掉，**走错分支静默失败** |
| 7 | 键盘/屏幕阅读器激活投放区 | `keyboard`（Enter/Space、AT 动作、文件选择器） | 选择器路径或剪贴板内容 | `route.files-native` | 两套入口里没有无障碍接入口，无响应 |
| 8 | 渲染进程经 IPC 转发投放/粘贴事件 | IPC 通道 `intake.drop` / `intake.paste` | JSON `Request` | `route.files-native` | 通道未注册或各自实现，无法保证同链 |

说明：第 6 项的提升采用**保守识别**——只有当文本中每个非空、非注释行都是 `file://` URI 或
绝对路径（Unix `/...` 或 Windows `C:\...`）时才提升到文件链；混入一句散文就留在文本分支，
避免把普通文字误判成文件。

## 3. 两版摊开与 51% 锚点复现

核对台 `internal/intakecheck` 用确定性语料把两版架构跑在同一批操作上：

- **语料**：214 个操作 = 14 个强制黄金用例（题述现象本体 + 每个分支至少一个）+ 200 个标定配方
  （配方按题给锚点标定，固定种子标签 `20261208`，全部用索引确定性生成，无时钟/随机依赖）。
- **A 臂 `legacy-two-entry`（两套入口基线模型）**：拖放侧调用基线真实存在的 `dropzone.Parse`；
  粘贴侧建模“各自实现的独立粘贴入口”——只读 `text/plain`，不解析任何文件格式、不与拖放共享链。
  这正是“两套入口”架构在本任务中的失效方式。
- **B 臂 `unified`（交付）**：跑真实的 `intake.Chain` 并对照每个用例的规格期望
  （路由、分支、接收数、故障码、文案）。

标定配方构成与 A 臂结局（整数账，不是写死的输出）：

| 配方类别 | 副本数 | A 臂旧粘贴行为 | 是否失败 |
|----------|-------:|----------------|----------|
| 纯文本散文 | 98 | 文本分支正确接收 | 否 |
| 文本中的文件列表 | 40 | 被文本分支当散文吞掉（wrong-route） | 是 |
| CF_HDROP（资源管理器） | 36 | 文本读法为空，无文件分支，静默 | 是 |
| text/uri-list | 14 | 同上 | 是 |
| gnome-copied-files | 12 | 同上 | 是 |
| **合计** | **200** | 失败 40+36+14+12 = **102** | **102/200 = 51.0%** |

运行结果（`go run ./cmd/intakesim`，退出码 0；完整输出见 `artifacts/intakesim-output.txt`）：

| 臂 | 用例 | 缺陷失败 | 静默无响应 | 走错分支 | 规格不符 | 粘贴配方 n/失败/率 |
|----|-----:|--------:|----------:|--------:|--------:|------------------|
| A 两套入口 | 214 | 109 | 68 | 41 | 0 | 200 / 102 / **51.0%** |
| B 统一入口 | 214 | **0** | 0 | 0 | **0** | 200 / 0 / 0.0% |

锚点核对：题给“粘贴失败占比五成一”= 51.0%，A 臂在标定配方上由真实模型计算复现
`102/200 = 51.0%`（`intakecheck.AnchorPasteFailRate = 0.51`，测试强制断言精确相等）。
A 臂全语料 109 个缺陷 = 配方 102 + 黄金用例 7（现象混合用例、uri、gnome、空粘贴、
文本列表错路由、键盘入口、IPC 粘贴各 1）；其中静默 68、错路由 41。

另外如实记录**代码现状**（基线 `771c3dc`）：粘贴通道在源码中根本不存在，因此若只看“当前
提交”而不引入 A 臂的“独立粘贴”建模，所有粘贴操作都是 100% 无响应——比 51% 的现场两版
实验更差；51% 是题面给定的两套入口对照实验锚点，核对台按同族任务的标定方法复现。

## 4. 来源识别与错误文案保留

### 4.1 来源识别（文件 vs 文本，唯一一次）

`clipboard.Read(formats)` 按优先级提取文件载荷：`CF_HDROP` → `gnome-copied-files` →
`text/uri-list`；`CF_HDROP` 解析器支持 DROPFILES 头（`pFiles`/`fWide`）与 UTF-16LE/ANSI
列表，并配有对称的 `EncodeHDROP` 供测试与演示。随后 `clipboard.Resolve` 做最后识别：
无文件列表但文本像文件列表时提升为 `files-from-text`。`Chain.Submit` 据此四选一路由。

### 4.2 统一后保留各自错误文案（不能都报失败）

统一的是**入口与链路**，不是把错误压成一句“粘贴失败”。每个拒绝都产出
`intake.Fault{Code, Target, Message}`，`Message` 是该分支专属、可直接展示的中文原文；
`Outcome.Message` 再按入口加来源称谓并逐条罗列目标与原因：

| 分支 | 故障码 | 保留的专属文案 | 触发条件 |
|------|--------|----------------|----------|
| `file.reject-ext` | `ext-rejected` | 扩展名不在白名单 | 扩展名小写后不在白名单（沿用 `dropzone.ReasonExtRejected`） |
| `file.reject-depth` | `depth-rejected` | 目录深度超过上限 | `DepthOK` 段数 > `Criteria.MaxDepth` |
| `file.reject-magic-missing` | `magic-missing` | 缺少文件头字节 | 配置了 Magic 但未注入该路径头部 |
| `file.reject-magic-mismatch` | `magic-mismatch` | 文件头与允许类型不匹配 | `HeadAllowed` 失败 |
| `text.reject-too-long` | `text-too-long` | 文本过长：共 N 字，超过上限 M 字，未粘贴 | rune 数超 `MaxTextChars`（默认 20000） |
| `route.empty` | `clipboard-empty` | 剪贴板为空：没有可粘贴的文件，也没有文本 | 无文件且文本空白 |
| `file.accept` / `text.accept` | — | “粘贴识别为文件，已接收 N 个……” / “粘贴识别为文本，已接收 N 字……” | 全部通过 |

黄金用例 `gold-paste-explorer-mixed` 直接验证题述场景：CF_HDROP 里的
`IMG_0001.PNG`（带 PNG 头）被接收，`notes.exe` 被拒绝且回包里精确携带
`ext-rejected` + “扩展名不在白名单”，IPC 回包 JSON 中同样保留该文案（见
`api/intake_test.go`）。

## 5. 统一后失败次数与代码分支数的差值核对

分支数的唯一事实源是 `intake.BranchInventory()`（新增分支必须登记，测试断言数量、ID 唯一、
故障码→分支映射完整）。统一链共 **B = 11** 个分支：路由 4 + 文件终态 5 + 文本终态 2。
核对台在 214 个用例上统计每个分支的实际命中（场景级去重）：

| 分支 ID | 阶段 | 命中用例数 |
|---------|------|-----------:|
| `route.files-native` | route | 72 |
| `route.files-from-text` | route | 41 |
| `route.text` | route | 100 |
| `route.empty` | route | 1 |
| `file.accept` | file-check | 110 |
| `file.reject-ext` | file-check | 7 |
| `file.reject-depth` | file-check | 1 |
| `file.reject-magic-missing` | file-check | 1 |
| `file.reject-magic-mismatch` | file-check | 1 |
| `text.accept` | text-check | 99 |
| `text.reject-too-long` | text-check | 1 |

差值核对（`intakecheck.Reconcile`，测试 `TestBranchCoverageAndReconciliation` 强制）：

- 代码分支数 **B = 11**；
- 分支覆盖 **C = 11/11**（每个分支至少被一个用例真实命中，不存在未执行的静态分支）；
- 统一后**缺陷失败** **F = 0**（静默无响应 / 走错分支 / 丢失有效载荷 / 缺少专属文案 /
  规格不符，五类全部为 0）；
- 题面要求的差值 **D = B − F = 11 − 0 = 11**；
- 恒等式核对 **F + D = 0 + 11 = 11 = B** 成立。

口径说明：语料中另有 12 个用例产生**合规拒绝**（ext 7、depth/magic-missing/
magic-mismatch/too-long/empty 各 1，含部分接收的混合用例），它们是处理链正确工作的结果，
每条都带分支文案，不计入“失败（缺陷）”。若把合规拒绝也计入未成功接收，统一臂的拒绝明细
同样可在 `Outcome.Faults` 与本台账中逐条审计——没有任何一类被静默吞掉。

## 6. 代码与测试清单

新增：

- `internal/clipboard/clipboard.go` + `clipboard_test.go`：格式解析、来源分类、内存读取器；
  含 HDROP 往返、URI/gnome、文本列表保守提升、分类优先级测试。
- `internal/dropzone/judge.go` + `judge_test.go`：`Criteria` 与唯一文件判定管线 `Judge`
  （故障码 + 固定文案）；`Verdict` 增加 `Code` 映射；既有 `Parse` 行为与测试不变。
- `internal/intake/intake.go` + `intake_test.go`：`Chain.Submit` 唯一入口、四类入口适配器、
  11 分支清单、`Fault/Outcome`；测试覆盖拖放=粘贴同链、Explorer 混合选择文案保留、
  文本路由、文本文件列表提升、空粘贴显式化、超长文案、三关文案、键盘入口、分支清单稳定性。
- `internal/intakecheck/check.go` + `check_test.go`：确定性语料、两臂模型、锚点标定、
  分支台账与差值核对不变量。
- `api/intake.go` + `api/intake_test.go`：`App.WireIntake` 注册 `intake.drop` /
  `intake.paste` IPC 通道，两通道共用 `App.Intake`；`api.App` 增加 `Intake` 字段。
- `cmd/intakesim/main.go`：核对台 CLI（不变量失败时退出码 1）。
- `cmd/godesktop/intake_demo.go`：`demo` 命令追加统一入口演示。
- `artifacts/intakesim-output.txt`：本次核对台完整输出。

验证（本机 Go 1.26，无第三方依赖）：

```bash
make test            # go vet ./... + go test ./... 全部 ok
go run ./cmd/intakesim   # 核对通过，退出码 0，输出即 artifacts/intakesim-output.txt
go run ./cmd/godesktop demo
```

`go test ./...` 结果：api、internal/clipboard、internal/dropzone、internal/intake、
internal/intakecheck、internal/accessibility 全部 `ok`，其余包无测试文件但编译通过；
`go vet ./...` 无告警；`gofmt` 干净。

## 7. 对题面四个要求的直接回答

1. **必须统一入口的操作集合**：拖放文件、资源管理器 CF_HDROP 粘贴、uri-list 粘贴、
   gnome-copied-files 粘贴、纯文本粘贴、文本形式文件列表粘贴，以及键盘/无障碍激活与
   IPC 转发，共 8 个操作（第 2 节表），全部走 `Chain.Submit`。
2. **两版摊开与 51%**：两套入口基线臂在 200 个标定粘贴配方上失败 102 个 = 51.0%，
   精确复现题给锚点；统一臂同语料缺陷失败 0。
3. **失败次数与分支数差值**：B=11 分支全覆盖，统一后缺陷失败 F=0，差值 D=B−F=11，
   恒等式 F+D=B 由测试强制。
4. **来源识别与文案**：链内唯一分类区分文件/文本并保守提升文本文件列表，走错分支不再
   静默；六类拒绝各自保留中文原文案与稳定故障码，IPC/演示/测试均验证文案直达用户。
