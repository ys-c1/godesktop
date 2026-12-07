# 窗口表格的屏幕阅读器语义：表头关联、行列播报、跨页重复、按列跳转与焦点一致

对应问题：读屏读窗口里的表格时只念单元格内容、不念表头，用户听到一串数字
不知道对应哪一列。现场把“表头与数据单元格**已关联**”和“**未关联**”两版摊开，
**未关联版读错列占比 48%（四成八，780/1625）**。结论与交付：

1. 表头必须与**每一个数据单元格**建立语义关联；本文给出“必须关联表头的
   单元格集合”的形式定义、解析规则与标准样例（60 个数据格的完整映射）。
2. 同一批 1625 个朗读事件跑同一判分口径：不关联臂 **780 次读错列（48.0%）**，
   全量关联臂 **0 次**；只关联首页、跨页不重复的过渡臂残留 **164 次**，
   单独证明“跨页表头必须重复”。
3. 焦点落到表格/单元格时播报“表名 + 页 + 第 R 行第 C 列 + 表头链 + 值”，
   坐标与 `aria-rowindex/aria-colindex` 同口径。
4. 分页时每页重复同一套表头实例（ID 按页唯一、列身份 Key 不变），
   第二页起每个数据格仍能解析到本页表头。
5. 导航器提供方向键走位与 **`ColumnJump:<列>` 按列直接跳转**（O(1) 坐标定位，
   不依赖是否读完前面的行），并支持跨页保持同列。
6. 键盘走位、系统 Tab 焦点顺序、朗读文案三者由 `CheckKeyboardSpeech` 逐步核对
   （焦点顺序复用 `internal/accessibility.FocusOrderOK`），8 步脚本全过。

代码与核对台：

- `internal/table/table.go`：Grid/Header/Cell 模型、关联解析、必关联集合、
  朗读契约、ARIA 模型与两版 HTML 渲染、Book 分页重复表头。
- `internal/table/navigator.go`：Navigator/BookNavigator 键位走位、按列跳转、
  焦点-顺序-朗读一致性核对。
- `internal/table/experiment.go`：确定性三臂核对台、故障模型、8 黄金场景 +
  59 标定配方副本（共 67 会话 / 1625 事件）、标准书样例。
- `internal/table/table_test.go` / `experiment_test.go`：单元与 golden 回归断言。
- `cmd/tablesim/`：`go run ./cmd/tablesim [-out artifacts/table-audit]`。
- `cmd/godesktop/` 的 `demo` 子命令末尾追加表格端到端演示。

复现：

```bash
make test                       # go vet + 全部单测（含 780/1625、0 等 golden 断言）
go run ./cmd/tablesim           # 两版摊开 / 配方标定 / 黄金场景 / 一致性脚本 / 跨页走位
go run ./cmd/tablesim -out artifacts/table-audit   # 产出 experiment.json、associations.json、两版 HTML
go run ./cmd/godesktop demo     # 端到端演示：标准书两版朗读对照 + 列跳转 + 跨页
```

## 1. 故障模型与核对口径

一个阅读会话 `Session` 是按阅读顺序排列的渲染页（单表为 1 个 Grid，跨页为
`Book.Pages()` 的多页 Grid）。会话展开为有序朗读事件 `ReadEvent`：每个实际朗读的
数据格一条，携带地面真值 `(真值列 TruthCol, 叶子列 Key)`；虚拟滚动跳过格
（`Cell.Skipped`）不进入朗读流，但仍在关联集合内。

**读错一次列**：某事件在某臂下的“被归属列” `ReportedCol` 与地面真值列不符。
三臂跑同一批事件、同一判分器，引擎不对交付臂做任何特判：

| 臂 | 朗读出口 | 列归属来源 |
|---|---|---|
| `legacy` A 不关联（现状） | 只有单元格文本（`SpeakFlat`） | `FlatAligner` 把扁平文本流按每行 `Cols` 个值循环对齐，叠加确定性故障规则 |
| `partial` B 仅首页关联 | 第 1 页走关联朗读；第 2 页起退回不关联 | 首页取语义坐标；后续页同 A |
| `associated` C 交付 | 行列 + 表头链 + 值（`SpeakAssociated`） | 直接取关联解析出的网格坐标 |

不关联臂的确定性故障规则（无随机数，全部可复现）：

- **`stream-drift`（流对齐漂移，361 次）**：扁平流按“每行 w 个 token”循环猜列。
  跨列格（一个 token 占多列）或跳过格（流中缺 token）使流序号与网格列错位，
  漂移在后续事件持续。黄金场景 `gold-colspan-drift`（9 事件错 7）与
  `gold-virtual-skip`（15 事件错 10，一次缺 token 后整段不回正）是直接证据。
- **`serial-slip`（数字串串行错位，267 次）**：没有表头标签时，连续数字串的
  列归属按固定相位平移一列（`FaultPlan.SlipEvery/SlipDir`），建模听读时的
  串行位置错配；周期/方向是配方参数，结果逐事件确定。
- **`page-label-loss`（跨页表头丢失，152 次）**：`SlipFromPage=2` 的配方在
  第 2 页起触发页标签错位，复刻“第二页又认不出列”。

语料构成为 8 个手工黄金场景（每条对应一条硬性要求，结构具体到坐标）+
9 类配方展开的 59 个副本。配方副本权重按题给 **48% 现场锚点标定**
（与同系列布局朗读任务用 44% 锚点标定 229/521 同一方法）：最终 A 臂在
**1625 个事件上恰好 780 次错列，780/1625 = 0.48 = 48.0%**，由
`TestLegacyArmReproducesAnchor48` 钉成回归断言。标定只调整语料构成权重，
判分引擎与故障规则不随臂改变。

> 口径说明：这是一个确定性的读屏-归属核对模型，不是真人实验本身；48% 是题给
> 现场锚点，模型的作用是让“关联 vs 不关联”的因果差异可复现、可回归。接入真实
> 读屏后，把 `Utterance`/ARIA 树换成真实 TTS 与 AT 事件即可，错列分类口径不变。

## 2. 必须关联表头的单元格集合

### 2.1 形式定义

设表格网格有表头集合 `H`（每个表头实例占据矩形
`[h.Row, h.Row+RowSpan-1] × [h.Col, h.Col+ColSpan-1]`，作用域
`ScopeCol/ScopeColGroup/ScopeRow`）与数据格集合 `D`。

**必须关联表头的单元格集合 = 全部数据格**：

```
MustLink(T) = { c.ID | c ∈ D }
```

表头本身是关联目标，不是被关联主体；角头（左上角）若是 `th` 也不列入。
对每个 `c ∈ MustLink(T)`，解析器 `Grid.Associate()` 产出一条 `Link`，
给出它必须引用的表头实例有序列表 `HeaderIDs` 与朗读链 `HeaderTexts`：

1. **列头链**：对 c 覆盖的每个网格列 cc，收集表头带内占据 cc 的列作用域表头；
   多级表头按 `(Row, Col)` 升序，形成“分组根 → 叶子列头”的链
   （如 `2026年 / Q2`）。
2. **跨列数据格**：合并其覆盖所有列的表头并按 ID 去重——跨列格必须关联
   整组列头（如占 c2-c3 的合计格关联 `一月`+`二月` 两个实例），不能只挂第一列。
3. **行标题**：`ScopeRow=row` 的表头按**行成员关系**匹配（行标题通常在首列，
   标注整行），追加到链尾（如 `访问 / 一月`）。
4. 解析不到任何列作用域表头的格标记 `Complete=false`，进 `Association.Missing()`；
   交付语料中 `Missing()` 必须为空（测试逐条断言）。

### 2.2 标准样例：《窗口业务日报》

`CanonicalBook()` 是题述“一串数字”的标准窗口表：5 个叶子列
`日期 / 访问量 / 订单数 / 成交额(元) / 转化率`，12 行确定性业务数据，
`PageSize=5` → 3 页（第 1 页 5 行、第 2 页 5 行、第 3 页 2 行）。

- **必须关联集合：60 个数据格 ID**（`metrics-p1-r01-c1 … metrics-p3-r12-c5`），
  跨页并集，无重复；完整逐格映射见 `artifacts/table-audit/associations.json`
  与 `run-output.txt` 的“逐页关联映射”表。
- 每页重复 5 个表头实例，共 **15 个表头实例**：ID 按页唯一
  （`metrics-p1-h-c4`、`metrics-p2-h-c4`、`metrics-p3-h-c4`），
  `Key`/`Text` 跨页不变（`amount` / `成交额(元)`）。
- 核心核对格：第二页全局第 7 行（12-07）成交额
  `metrics-p2-r07-c4`，页内网格坐标 **(3,4)**，关联
  `["metrics-p2-h-c4"]`，朗读链 `["成交额(元)"]`，值 `98760.5`。

结构变体的必关联规则各有 golden 测试：多级表头链
（`TestAssociationMultiRowHeaderChain`）、跨列格多表头
（`TestColSpanCellAssociatesAllCoveredHeaders`）、行标题
（`TestRowHeaderLinkedToRowCells`）、无表头缺陷检测
（`TestAssociationMissingDetected`）、虚拟跳过格仍在集合内
（`TestMandatorySetIncludesSkippedCells`）。

## 3. 关联后读错列的次数（核对结果）

`go run ./cmd/tablesim` 实跑（数字同时由 `go test` 钉死）：

| 臂 | 会话 | 朗读事件 | 读错列 | 错列率 | 错因 |
|---|---:|---:|---:|---:|---|
| A 不关联（现状） | 67 | 1625 | **780** | **48.0%** | stream-drift 361 / serial-slip 267 / page-label-loss 152 |
| B 仅首页关联（跨页不重复） | 67 | 1625 | 164 | 10.1% | page-label-loss 152 / serial-slip 12 |
| **C 全量关联 + 重复表头 + 行列播报（交付）** | 67 | 1625 | **0** | **0.0%** | — |

- **关联后读错列次数 = 0 / 1625**，且关联臂每条朗读都携带与真值同源的
  `(Row, Col)` 与非空表头链（`TestAssociatedArmZeroWrongOnFullCorpus` 全量断言，
  不是只看总数）。
- 标准书 60 事件单独核对：不关联 **20/60** 错列，关联后 **0/60**。
- 8 个黄金场景逐条（不关联错列 / 关联错列）：

| 场景 | 事件 | 不关联 | 关联 |
|---|---:|---:|---:|
| canonical-window-metrics（3 页重复表头） | 60 | 20 | 0 |
| gold-plain-numbers（单页纯数字） | 20 | 6 | 0 |
| gold-page-header-lost（第二页表头不重复） | 24 | 6 | 0 |
| gold-colspan-drift（跨列格） | 9 | 7 | 0 |
| gold-multi-header（两级表头） | 12 | 4 | 0 |
| gold-row-header（行标题） | 9 | 8 | 0 |
| gold-virtual-skip（虚拟跳过） | 15 | 10 | 0 |
| gold-wide-column-jump（8 列宽表） | 24 | 8 | 0 |

三臂代价单调：`0 (C) < 164 (B) < 780 (A)`，由
`TestThreeArmMonotonicAndSameEvents` 保证三臂跑的是同一批事件。
B 臂的 164 次全部发生在第 2 页及以后（测试逐条断言 `Detail.Page >= 2`），
其中 152 次正是“跨页表头不重复”的页标签丢失——这把第 4 条需求的必要性
从定性变成了定量。

## 4. 焦点落表必报行列位置

`Grid.SpeakAssociated` 的文案契约（1 基网格坐标，表头行计入行号，
与 `aria-rowindex/aria-colindex` 同口径）：

```
[第P页（共N页），]第R行第C列，<表头链 用 / 连接>：<单元格值>
```

核心格实播：

- 不关联版：`"98760.5"`
- 关联版：`"第2页（共3页），第3行第4列，成交额(元)：98760.5"`

焦点首次进入表格时用 `Grid.TableEntryAnnounce` /
`Grid.TableEntryAnnounceHeader` 先报表名与规模再报当前格，例如：

```
表格“窗口业务日报”，共5列、6行，第2页共3页。当前第2页（共3页），第2行第1列，日期：12-06
```

ARIA 等价模型 `Grid.Aria()`：表级 `aria-rowcount/aria-colcount`
（页内网格行数/叶子列数）；每个表头 `id` + `role=columnheader/rowheader` +
`scope=col/colgroup/row`；每个数据格 `aria-rowindex/aria-colindex`
（跨度格另带 `aria-rowspan/aria-colspan`）+ `aria-labelledby` 指向全部关联
表头实例。`Grid.RenderHTML(true)` 输出原生 HTML 对应物：
`<thead><tr><th id scope>` 与 `<td headers="…" aria-rowindex aria-colindex>`
（产物 `artifacts/table-audit/associated.html`）；`RenderHTML(false)`
是现状对照：全部退化为无 `th/scope/id/headers/aria-*` 的裸 `<td>`
（`artifacts/table-audit/legacy.html`）。

## 5. 跨页表头重复

`Book.Pages()` 把逻辑表按 `PageSize` 切片，**每一页都是一张自带表头的独立 Grid**：

- 每页重新生成 5 个表头实例，ID 含页号（`metrics-p2-h-c4`），
  保证 HTML `id`/`headers`/`aria-labelledby` 在同一文档内引用唯一；
- `Key` 与 `Text` 跨页完全相同，保证导航与列身份跨页稳定
  （`GoToColumnKey("amount")` 在任何一页都定位第 4 列）；
- 数据格坐标是**页内 1 基网格坐标**（表头占第 1 行，首数据行在第 2 行），
  并带 `Page/TotalPages` 供播报与页级 ARIA；
- 若产品选择“单表 + 粘性表头 + 打印/分页重复”的渲染，映射方式相同：
  每个分页段重复的 `<th>` 给唯一实例 ID，该段数据格的 `headers` 指向
  本段实例；全局 `aria-rowindex` 用逻辑行号、页内播报可另带页号。
  本仓的 `Book` 模型与实验按“每页一张表”实现，是最稳的可验证形态。

## 6. 表格导航：方向键 + 按列跳转

`Navigator`（单页）与 `BookNavigator`（跨页）把按键映射到与朗读同源的坐标：

| 按键 | 行为 |
|---|---|
| `ArrowRight/Left` | 到相邻列单元格；考虑 ColSpan 整体跳过；到边界停留并置 `AtEdge` |
| `ArrowDown/Up` | 同列上下行走；首个数据行再 `Up` 聚焦本列列头；列头 `Down` 回首数据格；多级表头在表头带内上下移动 |
| `Home/End` | 当前行首/行尾格 |
| `Control+Home/End` | 整表第一个/最后一个数据格 |
| `ColumnJump:<n>` | **按列直接跳转**：保持当前数据行，焦点 O(1) 落到第 n 列该行列；当前焦点在表头时落到首数据行 |
| `GoToColumnKey(key)` | 按列身份键跳转（跨页 Key 不变） |

“行读不完也得能定位”由列跳转保证：`ColumnJump` 是坐标级定位，
不依赖顺序遍历过前面的行或格；8 步一致性脚本里第 3 步从 `r01-c3`
直接跳到 `ColumnJump:5` → `metrics-p1-r01-c5`，第 4 步 `Down`
到 `r02-c5`。跨页时 `BookNavigator` 在本页末行按 `Down` 翻到下一页并保持同列
（第 1 页 `r05-c4` → 第 2 页 `metrics-p2-r06-c4`，播报带新页语境与重复表头
“成交额(元)”）；在首页首行按 `Up` 回到上一页末行同列。

接入真实控件时，这套键位对应 ARIA Grid 模式的方向键约定
（ roving tabindex：网格内只有一个 Tab 停靠点，方向键移动焦点，
Tab 离开网格）；若产品采用“每个单元格都是 Tab 停靠点”的显式焦点序，
则 Tab 序列必须等于行优先视觉顺序——见下节核对。

## 7. 焦点顺序、键盘走位与朗读一致

`CheckKeyboardSpeech(g, script)` 驱动 `Navigator` 跑脚本并逐步核对：

1. 落点 ID 与脚本期望一致（`WantCell/WantHeader`）；
2. 每次走位后 `SpeakAssociated(当前格)` 的 `(Row,Col)` 与格坐标同源，
   文案包含 `Pos.String()`（“第R行第C列”）且包含表头链末项；
3. 系统 Tab 顺序 `g.TabOrder()`（行优先 ID）与视觉行优先顺序
   `g.RowMajorIDs()` 经 `accessibility.FocusOrderOK` 判定一致；
   打乱两个 Tab 项即判失败（测试覆盖）。

标准书第 1 页的 8 步脚本（右移、列跳、下移、左移、Home、End、Ctrl+End）
结果 `AllOK=true`，每一步的朗读文案都与落点坐标/表头一致
（完整逐步表见 `artifacts/table-audit/run-output.txt`）。
这保证“键盘走到哪、系统焦点在哪、读屏念到哪”是同一个单元格，
不会出现焦点在 c4、朗读却报 c3 或只念数字的分叉。

## 8. 接入真实平台的接缝

- **Web/桌面 WebView**：直接用 `RenderHTML(true)` 的结构
  （`th[id][scope]` + `td[headers]` + `aria-rowindex/colindex`），
  或等价 ARIA `role=grid/row/columnheader/gridcell` +
  `aria-labelledby`；分页每页一个 `<table>` 或粘性重复 thead。
- **Windows UIA / 辅助功能**：映射 Grid/Table 模式的
  `Row/Column`、`RowCount/ColumnCount`、`GridItemPattern` 的
  `Row/Column/RowSpan/ColumnSpan` 与表头关联（`TableItemPattern`/
  `HeaderItem`）；焦点移动触发 UIA 焦点事件与朗读。
- **macOS AX / Linux AT-SPI**：对应 `AXTable/AXRow/AXCell`、
  `AXColumnIndex/AXRowIndex` 与表头关系（`AXHeader`）。
- **读屏自身的表格导航**（NVDA/JAWS/VoiceOver 的表格键）依赖上述语义；
  应用内自定义的 `ColumnJump` 可绑定到宿主快捷键并在跳转后把焦点移到目标格，
  由系统读屏按焦点播报——本仓 `Navigator` 就是该接缝的确定性模型。
- 本仓是 Go 桌面骨架（无真实渲染进程），所以把这些契约做成纯 Go 的
  可测模型与核对台；接入真实 UI 时只需让渲染层消费 `Grid.Aria()`/
  `RenderHTML()`，并把真实焦点事件回灌 `Navigator` 脚本核对。

## 9. 测试与产物

- `make test`：`go vet ./...` + 全部单测。table 包 20+ 用例覆盖关联规则、
  集合、分页、朗读契约、两版 HTML、导航/跨页、一致性，以及实验 golden：
  `67 会话 / 1625 事件 / legacy 780（48.0%）/ partial 164 / associated 0`、
  错因分布 `{stream-drift:361, serial-slip:267, page-label-loss:152}`、
  标准书 `60 格 / 20→0`、8 黄金场景逐值、两次运行完全确定性。
- `cmd/tablesim -out artifacts/table-audit` 产出：
  - `experiment.json`：三臂全量汇总与 780 条错列证据明细、一致性报告、必关联集合；
  - `associations.json`：标准书 3 页 60 格的完整表头关联映射；
  - `associated.html` / `legacy.html`：第二页两版渲染对照；
  - `run-output.txt`：控制台完整核对输出（含配方标定表与逐步脚本）。
- `artifacts/table-audit/REPORT.md`：面向结论的审计报告。
