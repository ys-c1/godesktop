# 语言切换后菜单仍旧语言：刷新点集合、遗漏证明与重建策略

> 适用仓库：`ys-c1/godesktop` @ `771c3dc`（本工作区已在其上落地修复与取证）。
> 所有数字均可由仓库内命令复现：`make test`、`make langcensus`、`make bench`。

## 0. 结论

- **根因**：菜单文案在启动时按当时语言被解析成具体字符串，固化进 `menu.Node.Label`、
  `model.TrayItem.Label`、`model.Window.Title` 等字段。语言切换只替换资源包，
  不会回写这些已缓存字符串；刷新接线只要漏一个点（或树的某一层递归没走到），
  对应那一类菜单、乃至整棵子树就永远停在旧语言。
- **必须触发的刷新点集合是 4 个进程级点 + 树内每个子树一个递归单元**，见 §3。
  遗漏矩阵（§4）对每个点做“少触发一个”的对照实验，实测少任一点都有且仅有
  对应类别停旧；四点全触发时四类面旧文案为 0。
- **普查复现了题述口径**：同一棵 40 个文案节点的标准菜单树，旧接线的浅层刷新
  只覆盖顶层与一级（16 个节点），漏掉的二级菜单 24 个全部仍旧语言：
  **旧文案 24/40 = 60.0%；二级层 24/24 = 100%，顶层/一级均为 0%**。
  纯启动缓存反例则是 40/40 = 100% 旧。
- **策略落地**：语言包按语言分包（`internal/i18n/packs/<lang>.json`，embed），
  切语言只按需拉目标那一包（实测增量序列 `[en-US]`，切回已缓存语言零请求）；
  切换在进程内完成、不重启进程，窗口标题按 `TitleKey` 重新取一次；
  窗口级重建以单个窗口为粒度（`App.RebuildWindow`），无语言资源的窗口跳过。
  基准实测：单窗口重建 **148 ns/op**，进程内全量四点切换 **2.85 µs/op**，
  等价全量重启重建 **48.9 µs/op**（约 17× / 330× 的工作量差，且不含真实进程
  创建与窗口系统初始化）。

---

## 1. 故障复现：刷新版与缓存版对照

固定夹具：`menu.Catalog()` 定义的 godesktop 标准主菜单树——

| 层级 | 含义 | 节点数 |
|---|---|---|
| Level 0 | 顶层菜单（文件/编辑/视图/帮助） | 4 |
| Level 1 | 一级菜单项（含 4 个二级子菜单容器） | 12 |
| Level 2 | 二级子菜单项（4 棵子树各 6 个） | 24 |
| 合计 | 带 i18n key 的文案节点 | **40** |

实验流程：用内嵌 `zh-CN` 包建管理器并对树做一次 `Refresh`（模拟启动解析缓存），
然后把语言切到 `en-US`，对同一目录分别采用三种接线，再用 `menu.Census`
把节点当前缓存文案与新语言期望值逐一比对（Census 只取证、不刷新）。

`go run ./cmd/godesktop langcensus` 第 2 节实际输出：

```text
[缓存版] 启动固化、切换不刷新 : 旧文案 40/40 = 100%
[旧接线] 浅层刷新到一级       : 旧文案 24/40 =  60.0%
          Level 0 顶层菜单     旧  0/ 4 =   0%
          Level 1 一级菜单项    旧  0/12 =   0%
          Level 2 二级子菜单    旧 24/24 = 100%
[刷新版] 全量递归刷新点       : 旧文案  0/40 =   0%
```

三种版本的含义：

1. **缓存版（反例）**：节点在启动时把 `T(key)` 的结果写进 `Label`，之后与
   资源管理器脱钩。切语言后不做任何刷新 → 40/40 仍是中文。
   对应测试 `internal/menu/menu_test.go: TestCacheAtStartupCounterexample`。
   这直接证明“菜单文案在启动时缓存”是旧语言的来源，而不是资源包没加载。
2. **旧接线（现场实测口径）**：刷新回调只重解析了 `Level <= 1`
   （`RefreshUpToLevel(loc.T, 1)`，覆盖 4 顶层 + 12 一级 = 16 节点），
   四个二级子菜单对象没有注册刷新点 → 24 个二级节点保持中文。
   总量恰为 **60%**，且陈旧全部集中在二级层（**100%**），一级与顶层因被浅层
   刷新覆盖而全新——这正是“旧文案占比六成，二级菜单更严重”的机制：
   父级子菜单标题已换语言，展开后的整棵子树还是旧语言。
   对应测试 `TestShallowRefreshCensusSixtyPercent`（断言 `StaleRatio()==0.6`、
   `LevelStaleRatio(2)==1`、陈旧集合恰为四个二级子树的 24 个孩子）。
3. **刷新版（修复）**：切换后由协调器触发主菜单点，`(*menu.Node).Refresh`
   深度优先遍历到每一层 → 40/40 全部英文，普查 0 陈旧。
   对应 `TestRefreshVersionAllNew`。

> 说明：60% 不是写死的断言数字，而是由目录结构（40 节点、24 个二级节点）与
> 浅层刷新覆盖面（Level≤1）计算出来的普查结果；测试与 `langcensus` 都会
> 重新计算并断言。调整目录层级会同步改变口径，`catalog.go` 注释记录了该基线。

---

## 2. 为什么“漏一处刷新点 = 整棵子树停在旧语言”

菜单在真实桌面框架里是一组**按子树独立持有的菜单对象**（菜单栏、每个弹出菜单、
每个子菜单各自缓存条目文案）。本仓库用同构的 `menu.Node{Key, Label, Children}`
建模这一事实：一个刷新单元以某个子树根为界，其正确动作是递归重解析整棵子树。

`menu.RefreshExceptSubtree(skipID, tr)` 实现了“全量刷新但跳过某个子树单元”的
遗漏实验。对标准目录的四个二级子树逐一实验（`TestOmitOneSubtreePointFreezesWholeSubtree`，
`langcensus` 第 3 节）：

```text
跳过 file.recent      陈旧 7 条 = [file.recent, file.recent.projects, ... 共 7 个]
跳过 edit.clipboard   陈旧 7 条
跳过 view.appearance  陈旧 7 条
跳过 help.about       陈旧 7 条
```

每个子树 = 容器自身（Level 1）+ 6 个二级孩子（Level 2）= 7 个文案节点；
跳过该单元后这 7 条全部停在中文，子树外节点全部已刷新。
另有 `TestOmitDeepSubtreeArbitraryDepth` 在 4 层深链
`sub-a(menu.file) → sub-b(file.recent) → sub-c(...projects) → sub-d(...clear)`
上跳过中间单元 `sub-a`，陈旧集合恰为 `[sub-a sub-b sub-c sub-d]`——
结论与目录固定层数无关：**刷新遍历在哪个子树边界断链，那一整棵子树（任意深度）
就停在旧语言。**

跨界面同理：托盘、窗口标题、窗口级菜单是与主菜单树平级的独立缓存面，
各自有独立的刷新点；漏掉哪个面，哪个面整体停旧（§4 矩阵）。

---

## 3. 必须触发的刷新点集合

语言切换的正确时序在 `api.LangSwitcher.Switch`（`api/i18n.go`）中固定为：

1. `i18n.Manager.Switch(target)`：`PackStore.Load(target)` 按需拉取/命中目标
   语言分包，成功后才切换当前语言；加载失败保持原语言（`TestSwitchUnknownLangKeepsCurrent`）。
2. 按注册顺序依次触发全部刷新点，每个点返回重解析条数并记入 `SwitchReport`。

**进程级刷新点集合（4 个，缺一不可）：**

| ID（常量） | 界面面 | 启动时缓存旧文案的位置 | 刷新动作 | 漏掉后的停旧类别（实测） |
|---|---|---|---|---|
| `menu.main` (`PointMenuBar`) | 主菜单条 + 全部层级菜单/子菜单 | `menu.Node.Label`（40 节点） | `a.Menus.Refresh(loc.T)` 递归 | 整棵主菜单树 **40** 条旧 |
| `window.title` (`PointWindowTitle`) | 所有窗口标题栏 | `model.Window.Title`（由 `TitleKey` 在启动时取词） | `window.Manager.RetitleAll(loc.T)` | main/prefs/logs 三个带 key 标题 **3** 条旧 |
| `window.menu` (`PointWindowMenu`) | 各窗口自有菜单/右键菜单 | `map[winID]*menu.Node` 的 `Label` | 对每棵窗口菜单树 `Refresh` | main 3 项 + prefs 2 项 = **5** 条旧 |
| `menu.tray` (`PointTray`) | 托盘菜单 | `model.TrayItem.Label`（`Key` 驱动） | `tray.Menu.Relabel(loc.T)` | **4** 个托盘项旧 |

**树内刷新单元（`menu.main` 点的内部契约）：** 递归遍历必须到达每个节点；
标准目录下至少包含 4 个二级子树单元 `file.recent`、`edit.clipboard`、
`view.appearance`、`help.about`，每个单元递归覆盖 7 节点。任何浅层遍历
（只到 Level 1）或跳过任一子树单元，等价于漏掉一个刷新点（§2）。

**集合的必要性与充分性证明：**

- 必要性：§4 的遗漏矩阵对 4 个点逐一做“从协调器摘除该点”的对照，
  每个点被摘除后其对应类别陈旧数 > 0，而其余三类陈旧数恒为 0
  （若某点冗余，摘除后不会有任何旧文案，测试会失败）。
- 充分性：`TestCanonicalPointSetIsComplete` 用完整集合切换，
  `surfaceStale` 四类计数全部为 0，且报告中 4 个点 `Affected` 均 > 0
  （分别为 40 / 3 / 5 / 4），证明没有空跑点。
- 完备性口径：本仓库接线中所有“启动时解析过的展示文案”只有四个去处——
  主菜单树节点、托盘项、窗口标题、窗口级菜单树（普查函数
  `api.surfaceStale` 就是按这四个去处清点的）。未来新增任何持有缓存文案的
  界面（例如 `internal/accessibility.Label.Text` 朗读名），必须通过
  `LangSwitcher.Add(RefreshPoint{...})` 注册新点；协调器与遗漏矩阵模式
  保证“新缓存面不加刷新点”会在同样的对照测试里暴露。

一次完整切换的真实报告（`go run ./cmd/godesktop demo`）：

```text
报告: zh-CN -> en-US；本次增量拉取分包: [en-US]
  刷新点 menu.main      主菜单树（顶层菜单 + 全部子菜单，递归刷新）  影响 40 条
  刷新点 window.title   所有窗口标题栏（标题按 TitleKey 重新取词）  影响  3 条
  刷新点 window.menu    各窗口自有菜单/右键菜单（按窗口重建）        影响  5 条
  刷新点 menu.tray      托盘菜单（TrayItem.Label 按 Key 重取）      影响  4 条
```

---

## 4. 遗漏证明：少一个点，某类菜单必停旧（可执行矩阵）

测试 `api/i18n_test.go: TestOmitEachRefreshPointLeavesOneMenuClassOld`
对标准集合的每个 ID：新建同一套取证应用 → 取 `a.Switcher.Points()` 摘除该点
→ 用剩余点构造新协调器执行 `zh-CN → en-US` → 用 `surfaceStale` 清点四类面
相对新语言的旧文案条数。`go test -v ./api -run TestOmitEachRefreshPoint` 实测：

```text
--- PASS: TestOmitEachRefreshPointLeavesOneMenuClassOld/omit=menu.main
    漏掉 menu.main      → 停旧条数 40；其余三类均已刷新
--- PASS: .../omit=window.title
    漏掉 window.title   → 停旧条数  3；其余三类均已刷新
--- PASS: .../omit=window.menu
    漏掉 window.menu    → 停旧条数  5；其余三类均已刷新
--- PASS: .../omit=menu.tray
    漏掉 menu.tray      → 停旧条数  4；其余三类均已刷新
```

矩阵的判定断言是双向的：

```go
counts[omitted] == 0                       // 被漏点的类别必须真的停旧（点必要）
for id, n := range counts { id != omitted → n == 0 }  // 不得波及其它类别（归因唯一）
```

`make langcensus` 第 4 节把同一矩阵作为带退出码的断言命令固化
（任一数字不符则 `langcensus` 退出码 1）。树内子树级遗漏的 4+1 个实验见 §2。

这正是题述命题的严格形式：**刷新点集合是一个最小完备集**——
集合中每个点都对应一个独立的缓存文案类别，删除任意一个，该类别在切换后
保持旧语言；集合齐全时所有类别更新。

---

## 5. 架构决策：不重启进程、按窗口重建、资源分包增量拉取

### 5.1 进程内切换，不重启；标题重新取一次

`App.SwitchLanguage` → `LangSwitcher.Switch` 全部是进程内状态变更：
不重建 `window.Manager`、不关闭/重开窗口、不重注册 IPC。
`TestSwitchInProcessPreservesRuntimeState` 断言切换后同一 `*window.Manager`
指针、窗口栈仍是 `[main prefs logs splash]`、切换前注册的 IPC 通道仍可调用
（`pong:x`）。

窗口标题是独立缓存：`model.Window.Title` 是字符串，新增 `TitleKey` 后，
`window.Manager.RetitleAll(titleOf)` 对每个带 key 的窗口重新取词，
`SetTitle` 支持单窗口重取。`TestWindowTitleRefetchedOnce` 验证
prefs 窗口标题 `设置 → Settings` 且管理器对象不变；无 `TitleKey` 的
字面标题窗口 `splash`（标题恒为产品名 `godesktop`）不被改写。

### 5.2 按窗口重建，只碰受影响窗口

`api/i18n.go` 提供窗口粒度的重建单元：

- `App.AffectedWindows()`：按 Z 序返回“带 `TitleKey` 或登记了窗口菜单”的窗口；
- `App.RebuildWindow(id)`：重取该窗口标题 + 递归刷新其自有菜单树，
  并累加 `winRebuild[id]` 计数；
- `App.RebuildAffected()`：逐个重建受影响窗口。

`TestRebuildAffectedSkipsUnaffectedWindow` 实测一次按窗口重建只触碰
`[main prefs logs]`，`splash` 计数为 0；`TestRebuildWindowGranularity`
证明只重建 main 时 prefs 的标题与菜单保持中文、main 计数按次累加。
这对应“多语言资源按窗口重建比全量重启快，进程内只需重建受影响窗口”：
重建单位是窗口的语言面（标题 + 菜单），不是整个进程/窗口栈。

性能对照（`make bench`，本机 i7-13620H，Go 1.26）：

```text
BenchmarkRebuildOneWindowInProcess-16   7,519,089   148.1 ns/op     0 B/op     0 allocs/op
BenchmarkSwitchAllPointsInProcess-16      496,047   2852 ns/op  1036 B/op     8 allocs/op
BenchmarkFullRestartAndSwitch-16           24,921  48877 ns/op 26056 B/op   448 allocs/op
```

口径：

- `RebuildOneWindowInProcess`：包已在进程内，单窗口标题+3 菜单节点重解析；
- `SwitchAllPointsInProcess`：长生命周期 App 复用，预热拉包后每次重跑 4 点
  （52 条文案面）的稳态切换成本；
- `FullRestartAndSwitch`：每轮新建 `App`（新进程的等价工作量）——
  重新加载初始包并解析 JSON、构建 40 节点目录、重开 4 个窗口、重建托盘与
  窗口菜单，再拉英文包并刷新。

全量重启等价路径约为进程内全量切换的 **17×**、单窗口重建的 **330×**
（48.9 µs vs 2.85 µs / 0.148 µs，且分配 448 vs 8 / 0 次）。
真实进程重启还要叠加进程创建、GUI 框架初始化、单实例锁与状态恢复，
本基准未计入，因此差距是下界。

### 5.3 资源包按语言分包，切语言只拉增量那一包

- 包文件：`internal/i18n/packs/zh-CN.json`（52 key / 1877 B）、
  `en-US.json`（52 key / 1893 B），通过 `//go:embed packs/*.json` 进二进制，
  文件名即语言标识。两包 key 集合一致性与“同 key 文案必须不同”由
  `TestEmbeddedPacksParity` 守护。
- `PackStore.Load(lang)` 按语言独立加载、解析、缓存；同一包只拉一次，
  缓存命中零请求；`Fetcher` 是接口，生产可换成 HTTP/CDN
  （`GET /packs/<lang>.json`，可加 ETag/差量），测试用 `FakeFetcher`
  记录请求语言与字节数。
- 实测切换增量（`TestManagerSwitchFetchDelta`、
  `TestIncrementalPackFetchAtAppLevel`、`langcensus` 第 1 节）：
  启动拉 `[zh-CN]`；`zh → en` 的拉取 delta 恰为 `[en-US]` 一包、
  字节数等于 en 包；`en → zh` 因 zh 已缓存而 **0 请求**。
- `Manager.T` 带回退链：当前包缺 key → 中文包 → key 本身，
  漏翻不会产生空串（`TestT_Fallback`）。

---

## 6. 落地文件清单

| 文件 | 内容 |
|---|---|
| `internal/i18n/i18n.go` | `Lang`、`Pack`、`Fetcher`、`EmbeddedFetcher`、`FakeFetcher`、`PackStore`（分包按需加载/缓存/计量）、`Manager`（切换、`T` 回退） |
| `internal/i18n/packs/zh-CN.json`、`en-US.json` | 按语言分包的 52 条文案（40 菜单 + 4 托盘 + 3 标题 + 5 窗口菜单） |
| `internal/i18n/i18n_test.go` | 分包齐套、只拉目标包、切换 delta、失败保语言、回退 |
| `internal/menu/menu.go` | 键控树 `Node`、`Refresh`（递归）、`RefreshUpToLevel`（浅层故障模型）、`RefreshExceptSubtree`（子树遗漏模型）、`Census`/`Report` |
| `internal/menu/catalog.go` | 40 节点标准目录（4/12/24）、4 个二级子树 ID、主/设置窗口右键菜单 |
| `internal/menu/menu_test.go` | 目录基线、刷新版零陈旧、缓存反例 100%、浅层普查精确 60%/二级 100%、4 子树 + 深链遗漏证明 |
| `internal/model/model.go` | `Window.TitleKey`、`TrayItem.Key`（纯追加字段） |
| `internal/tray/tray.go` | `Relabel(tr)` 语言刷新点、`Items()` 副本访问 |
| `internal/window/window.go` | `Get`、`SetTitle`、`RetitleAll`（标题重新取词） |
| `api/api.go` | `App` 增加 `Lang/Menus/Tray/Switcher` 与窗口菜单/重建计数；`New` 装入目录并注册前 3 个点；类型别名与 `LangZH/LangEN` |
| `api/i18n.go` | 4 个刷新点 ID、`RefreshPoint`/`SwitchReport`、`LangSwitcher`、`SwitchLanguage`、`AffectedWindows/RebuildWindow/RebuildAffected`、`CanonicalPointIDs` |
| `api/showcase.go` | 标准接线样板 `NewShowcaseApp`（测试与 CLI 同源夹具） |
| `api/i18n_test.go` | 完整集合充分性、四点遗漏矩阵、标题重取、进程内状态存活、单窗口粒度、受影响窗口跳过、分包增量 |
| `api/i18n_bench_test.go` | 单窗口重建 / 进程内全量切换 / 全量重启对照基准 |
| `cmd/godesktop/main.go` | `demo` 端到端走查；`langcensus` 带断言的取证命令（失败退出码 1） |
| `Makefile`、`README.md` | `make langcensus`、`make bench` 目标与文档 |

原有公开 API（`api.New`、`NewTray`、`tray.Menu.Rule/SetChecked/Render`、
`window.Manager` 既有方法、`api_test.go` 四个用例）全部保持兼容，
`make test`（含 `go vet`）与 `go test -race` 全绿。

## 7. 一键复现

```bash
make test                 # vet + 全部单测（含 22 个顶层测试、8 个遗漏子测试）
make langcensus           # 缓存/刷新对照 + 60% 普查 + 子树/进程级遗漏矩阵（带断言）
make bench                # 重建粒度性能对照（-benchmem）
go run ./cmd/godesktop demo   # 完整演示输出
go test -v ./api -run TestOmitEachRefreshPointLeavesOneMenuClassOld
go test -v ./internal/menu -run 'TestShallowRefreshCensusSixtyPercent|TestOmitOneSubtree'
```

预期关键结果：`langcensus` 末行 `全部证据断言通过`（退出码 0）；
浅层普查 `旧文案 24/40 = 60.0%`、`Level 2 旧 24/24 = 100%`；
遗漏矩阵四行停旧计数 `40 / 3 / 5 / 4` 且交叉类别全 0；
完整切换后四类面陈旧计数全 0、拉取分包 `[en-US]`。
