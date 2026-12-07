# 托盘图标投放目标注册：与主窗口对齐、图标变色反馈、多选整批

日期：2026-12-08　模块：`internal/tray`（`drop.go`、`replay.go`）、`internal/dropzone`（`rules.go`）、`api`
核对命令：`go run ./cmd/traydropcheck`（输出存 `artifacts/tray-drop-check-output.txt`，结构化数据 `artifacts/tray-drop-stats.json`，任务核对报告 `artifacts/tray-drop-analysis.md`）
测试：`go test ./...`、`go test -race ./internal/tray/ ./internal/dropzone/ ./api/`（输出存 `artifacts/test-output.txt`）

## 1. 故障现象与根因

窗口最小化到托盘后，用户把文件拖到托盘图标上，**没有任何反应**：图标不变色、文件不导入、也没有提示，用户据此认为"托盘不支持拖放"。

根因在代码里很直接：`internal/tray` 此前只有 `Menu`（右键菜单的启用规则与勾选状态），**托盘图标从未注册为拖放目标**。平台（Windows `RegisterDragDrop`/通知区图标、Linux XDND/StatusNotifier、macOS `NSStatusItem` 的拖拽类型）把拖放事件投给托盘宿主后，应用侧没有目标注册、没有 enter/over/drop 处理器，事件在平台/适配层被静默丢弃。对比之下，主窗口投放区有完整的 `dropzone` 判定模块（扩展名白名单、文件头双判定、深度、悬停节流），所以拖到主窗口是好的——问题不是"拖放能力不存在"，而是**托盘这个面没有接上同一套能力**。

## 2. 托盘投放该注册哪些目标（清单）

注册分两层：**投放面（surface）** 与 **每个面上的载荷/规则/反馈**。清单同时落在代码里：`tray.RegistrationChecklist()` 与 `tray.MemoryRegistrar` 的真实注册记录，核对命令第 1 节直接打印。

### 2.1 投放面清单

| # | 投放面 | 是否注册 | 理由与边界 |
|---|---|:---:|---|
| 1 | **托盘图标本体** `tray-icon` | ✅ 必须注册 | 本次缺失项。最小化到托盘后用户唯一可见、可拖的常驻目标；对应 Windows 通知区图标、Linux StatusNotifierItem、macOS `NSStatusItem.button` |
| 2 | **主窗口投放区** `main-window` | ✅ 保持注册 | 一致性基准。"最小化到托盘"只是隐藏/最小化窗口，窗口对象与它的 DropTarget 注册仍然存在，**不得**在 hide/minimize 时注销 |
| 3 | 托盘右键菜单 `tray-menu` | ❌ 不注册 | 菜单是右键才出现的瞬时弹出层，不是常驻投放面；再注册一个接收者会与图标形成双接收，同一批文件可能被投递两次（误投放） |
| 4 | 托盘气泡/通知 `tray-balloon` | ❌ 不注册 | 气泡是反馈与点击激活通道（见历史任务 `internal/tray/balloon.go`），不是投放面；本方案的结果反馈走图标变色，不新增弹窗 |

### 2.2 每个注册目标的注册内容

| 注册项 | 内容 | 本骨架实现 |
|---|---|---|
| 拖放载荷 | **文件路径列表（多选批次）**：Windows `CF_HDROP` + `DragQueryFileW`；Linux XDND `text/uri-list`（`file://` URI）；macOS `NSFilenamesPboardType` / `public.file-url` | 统一抽象为 `PayloadFilePaths`（`[]string`），一次拖 N 个文件 = 一个批次 |
| 判定规则 | 与主窗口**同一份** `dropzone.Rules`：扩展名白名单（小写归一、`filepath.Ext` 取最后一段，挡 `photo.png.exe` 伪装）、可选文件头魔数双判定、目录递归深度 `DepthOK`、单批上限 | `dropzone.DefaultRules()`：`.png .jpg .jpeg .gif .webp .pdf` + 图片魔数；`Rules.Fingerprint()` 写入 `Registration.RulesFingerprint` |
| 交付链路 | 与主窗口**同一个** `dropzone.Pipeline` + 同一个 `Sink`（导入管线），仅以 `Source` 留痕区分 `tray-icon` / `main-window` | `api.App.Drop` 是唯一管线；`App.NewTrayDrop` 把控制器挂到它上面 |
| 事件序列 | `DragEnter` → `DragOver`（悬停态）→ `DragLeave`（复位）→ `Drop`（判定+交付+反馈+审计） | `DropController.DragEnter/DragLeave/Drop`；高频 over 节流可复用 `dropzone.Hover` |
| 可视化反馈 | **图标变色为主**：default 灰 `#5B6472` / hover 蓝 `#2F7CF6` / partial 琥珀 `#E8A33D` / accept 绿 `#2FA84F` / reject 红 `#D83A34`；结果色短暂保持后 `ResetFeedback()` 复位 | `IconState` + `ColorHex`；平台适配层映射为图标着色/换图 |
| 无障碍 | 图标状态同步产出朗读文案（悬停提示、接收/拒绝计数），角色为 button/status | `IconState.A11yText()`；测试用 `accessibility.Missing` 校验名称非空 |
| 生命周期 | 启动注册；**桌面宿主/explorer 重启后对新托盘实例重新注册**；应用退出 `Unregister` | `Register()` 幂等覆盖、`Unregister()` 落账移除；`Registrar` 端口由平台实现替换 `MemoryRegistrar` |

平台落地备注：本仓库是纯 Go 逻辑骨架，运行环境是 WSL2（无真实托盘/拖放栈），所以用 `tray.Registrar` 端口 + `MemoryRegistrar` 把"注册了哪些目标、规则指纹是什么"变成可断言、可核对的记录；判定、批次、反馈、计数全部是真实代码路径。接真实平台时只需新增一个 `Registrar` 实现（Windows 侧在通知图标所属窗口上 `RegisterDragDrop` 并处理 `WM_DROPFILES`/IDropTarget；Linux 侧在 SNI 宿主窗口走 XDND 或透明覆盖窗；macOS 侧给 `NSStatusItem.button` 注册 `NSFilenamesPboardType`），上层 `DropController` 与核对语料不用改。

## 3. 为什么"托盘目标必须与主窗口一致"是可证明的

不是约定，而是结构 + 测试 + 核对三层保证：

1. **单一规则来源**：两个面都用 `*dropzone.Rules`（生产装配里就是 `dropzone.DefaultRules()` 同一指针）。托盘注册记录携带 `RulesFingerprint`（白名单+魔数+深度的 SHA256 前 12 位），核对输出里 `main-window` 与 `tray-icon` 两条注册记录指纹都是 `dz-033a9e5d2142`，`RulesAligned=true`。
2. **同一判定函数**：`Rules.Parse` 直接调用包级 `dropzone.Parse`，主窗口既有测试与托盘新测试走同一个函数；`TestTrayAndMainIdenticalVerdicts` 对十个固定批次逐路径比较 Accepted/Rejected/Reason，全部 `DeepEqual`。
3. **同一管线与接收端**：修复版回放中主窗口事件直接 `pipe.Handle(SourceMainWindow, ...)`，托盘事件经 `DropController.Drop` 内部调同一个 `pipe.Handle(SourceTrayIcon, ...)`，sink 是同一个 `RecordingSink`。不存在托盘私有的"另一套判定/另一个导入入口"。
4. **反面对照量化分叉代价**：`registered-divergent` 版本给托盘单独接 `["*"]` 全接收规则与独立 sink，注册动作本身成功（无响应归零），但用权威规则回查交付，**误投放 12 个文件、涉及 7 个事件**。这反向证明：只把托盘"注册上"而不对齐规则，会把 `setup.exe`、`run.bat`、无扩展名 `README`、`invoice.pdf.exe` 等错误送进导入管线。

## 4. 两版并排与"无响应五成"锚点

固定配对语料 `PairedCorpus()`：10 个批次 B1–B10（单图、单 exe、混合大小写、十文件、全大写、双扩展名伪装、PDF 大小写、无扩展名目录、zip/mp4、图片脚本 md），每批各投主窗口一次（M-01..M-10）与托盘一次（T-01..T-10），共 **20 个事件，托盘占 10 个 = 50%**。同一语料喂三个版本，结果由 `tray.RunReport()` 确定性产出（两次运行 `reflect.DeepEqual`，`TestReportDeterministic` 守护）：

| 版本 | 托盘注册 | 规则对齐 | 无响应事件 | 无响应率 | 误投放文件 | 误投放事件 |
|---|:---:|:---:|---:|---:|---:|---:|
| `unregistered` 不注册（修复前现状） | 否 | — | **10** | **50.00%** | 0 | 0 |
| `registered-aligned` 注册且同规则同管线（本修复） | 是 | 指纹一致 | **0** | 0.00% | **0** | **0** |
| `registered-divergent` 注册但规则分叉（反面对照） | 是 | 指纹分叉 | 0 | 0.00% | **12** | **7** |

不注册版里 10 个托盘事件（T-01..T-10）在 `MemoryRegistrar` 查不到 `tray-icon` 注册，分发器直接记 `no-response`：图标不变、管线不进、sink 不收。因为语料中托盘事件恰占一半，总体无响应率正好 **10/20 = 50%**，与题述"无响应占比五成"锚点一致；而在真实用户流量里，最小化到托盘后拖放几乎只发生在托盘图标上，托盘侧无响应比例实际接近 100%，50% 是把主窗口正常投放一并计入后的保守摊开。

修复版逐批配对结果（节选自 `artifacts/tray-drop-check-output.txt` 第 3 节）：

| 批次 | 文件数 | 权威 接/拒 | 主窗口 接/拒 | 托盘 接/拒 | 托盘图标色 | 一致 |
|---|---:|---:|---:|---:|---|:---:|
| B1 单 PNG | 1 | 1/0 | 1/0 | 1/0 | accept 绿 | ✓ |
| B2 setup.exe | 1 | 0/1 | 0/1 | 0/1 | reject 红 | ✓ |
| B3 jpg+PNG+txt | 3 | 2/1 | 2/1 | 2/1 | partial 琥珀 | ✓ |
| **B4 十文件** | **10** | **6/4** | **6/4** | **6/4** | **partial 琥珀** | ✓ |
| B5 全大写 | 2 | 2/0 | 2/0 | 2/0 | accept 绿 | ✓ |
| B6 photo.png.exe | 1 | 0/1 | 0/1 | 0/1 | reject 红 | ✓ |
| B7 PDF 大小写 | 2 | 2/0 | 2/0 | 2/0 | accept 绿 | ✓ |
| B8 无扩展名目录 | 1 | 0/1 | 0/1 | 0/1 | reject 红 | ✓ |
| B9 zip+mp4 | 2 | 0/2 | 0/2 | 0/2 | reject 红 | ✓ |
| B10 png×2+sh+md | 4 | 2/2 | 2/2 | 2/2 | partial 琥珀 | ✓ |

## 5. 可视化反馈：图标变色优先，不弹提示

设计取舍按题面"图标变色比弹提示更轻"执行：

- **拖拽悬停**：`DragEnter` 立即把图标切到强调蓝 `#2F7CF6` 并置 `Hover=true`，告诉用户"目标是活的、可以松"；`DragLeave` 复位。这一步在修复前完全缺失，是"以为不支持"的直接原因。
- **投放结果**：按整批判定计数选色——全接受绿、有接有拒琥珀、全拒红；颜色与 `DropEvent.Color/Hex` 一起留痕，平台层可做 600–1200ms 的着色/换图闪示后调 `ResetFeedback()` 复位。
- **不发气泡/Toast**：拖放是高频、可逆的批量操作，弹窗会打断且在多选时刷屏；图标变色是原地、零遮挡、可重复的反馈。需要文字详情时（如拒绝原因列表）走主窗口投放区的既有结果面板或日志，不新增托盘通知。
- **无障碍等价反馈**：每个图标状态都有 `A11yText()`，例如 B4 后朗读"托盘投放完成，接收 6 个文件，拒绝 4 个类型不支持的文件"；`TestIconFeedbackStatesAndA11y` 用 `accessibility.Missing` 断言托盘控件名称非空。颜色不是唯一信息载体。

## 6. 多选：一次拖十个，同一套规则

`Drop(paths []string)` 以整批 `[]string` 为单位：一次调用 → 一次 `Rules.Parse` → 一次 `Pipeline.Handle` 记录 → 一次 `Sink.Deliver(Accepted)` → 一条 `DropEvent`。B4 用恰好 10 个文件（6 个白名单图片/PDF + `setup.exe`、`run.bat`、无扩展名 `README`、`invoice.pdf.exe`）核对：

- 判定结果 **接收 6 / 拒绝 4**，与主窗口同批完全一致；
- `SingleBatchCall=true`：共用管线上托盘侧只有 1 条 10 路径记录，sink 只有 1 次 6 路径交付——**没有**被拆成十次单文件处理；
- 图标给混合结果琥珀色，而不是只看第一个文件或"全收/全拒"二选一；
- 另有 `TestTenFilesOneBatchSameRules` 的 10 个全合法文件用例（10/10 全绿、一次交付 10 个）；
- `TestConcurrentDropsRace` 以 64 goroutine × 20 批并发投放（每批 2 合法 + 1 非法），`-race` 下事件日志 1280 条、管线记录 1280 条、sink 收到 2560 个文件，计数全部吻合。

## 7. 核对结果（注册后无响应与误投放各几次）

对固定语料与真实代码路径核对（数字与 `artifacts/tray-drop-stats.json` 一致，测试 `TestReportCountsPinned` 钉死）：

- **注册并对齐后（交付版本）：无响应 0 次；误投放 0 个文件、0 个事件。** 20 个事件全部 `MatchesExpected=true`。
- 注册前（不注册版）：**无响应 10 次**（全部是托盘事件 T-01..T-10），占 20 事件的 **50%**；无交付所以误投放 0。
- 错误注册对照（托盘私自放宽为全接收）：无响应 0 次，但**误投放 12 个文件、分布在 7 个事件**（B2/B3/B4/B6/B8/B9/B10 中的权威规则拒绝项）。

测试与质量门：`make test`（`go vet ./...` + `go test ./...`）全绿；`go test -race` 覆盖 tray/dropzone/api；`gofmt -l` 无输出。演示 `go run ./cmd/godesktop demo` 可见注册指纹、hover 蓝色、十文件 6/4 琥珀反馈与主窗口同批同指纹。

## 8. 改动文件

- 新增 `internal/dropzone/rules.go`：`Rules`（白名单归一化、指纹、头判定）、`Pipeline`/`Sink`/`RecordingSink`（两面共用管线与审计接收端）。
- 修改 `internal/dropzone/dropzone.go`：`Parse` 支持 `"*"` 通配（对照实验用，生产默认规则不含）。
- 新增 `internal/tray/drop.go`：图标色板与 `IconState`/无障碍文案、`Registration`/`Registrar`/`MemoryRegistrar`、`DropController`（注册生命周期、悬停/结果变色、整批投放与留痕）。
- 新增 `internal/tray/replay.go`：B1–B10 配对语料、三版回放、计数与一致性报告。
- 新增 `cmd/traydropcheck/main.go`：文本/JSON 核对器。
- 扩展 `api/api.go`：`App.Drop` 共用管线、`App.NewTrayDrop`、`App.DropToMain`；扩展 `cmd/godesktop/main.go` 演示。
- 测试：`internal/dropzone/rules_test.go`、`internal/tray/drop_test.go`、`api/api_test.go` 新增用例。
