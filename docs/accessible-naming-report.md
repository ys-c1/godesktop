# 可读名称补全：必须补名的控件集合与补名前后读错占比差值

## 0. 结论

- **必须补名称（含误标更正）的控件集合是 4 个**，正好等于不补版走查里读错的 4 个控件（10 个控件的面板，读错占比 4/10 = **40.0%**，与题面“四成”一致）：

| 容器 | 控件 ID | 角色 | 基线读出 | 缺陷 | 补名后 zh | 补名后 en |
|---|---|---|---|---|---|---|
| `dlg-main`（主页窗口对话框） | `main.ok` | button | 按钮二 | 无显式名，靠同角色顺序生成 | 确定 | OK |
| `dlg-main` | `main.cancel` | button | 按钮三 | 文案只有空白 | 取消 | Cancel |
| `dlg-main` | `main.save` | button | 确定 | 误标成“确定”，与 `main.ok` 规范名同容器重名 | 保存 | Save |
| `dlg-prefs`（设置窗口对话框） | `prefs.ok` | button | 按钮二 | 无显式名，顺序占位；即“另一个窗口里的确定” | 确定 | OK |

- **差值核对**：同一面板、同一确定性规则预言机下，不补版 zh-CN 读错 **4/10 = 40.0%**；补名版（显式 i18n 名称 + 容器内唯一化）zh-CN 与 en-US 都是 **0/10 = 0.0%**。差值 **Δ = 40.0 个百分点**，相对下降 **100%**（`accessibility.RateDelta(40, 0) == 40`，有测试锁定）。
- **语言切换是独立的第二组证据**：不补版的中文硬编码在 `en-US` 下 10/10 全部对不上语言（3 个顺序占位 + 7 条中文硬编码）；改成 `NameKey` 词典驱动后 en-US 也是 0 读错。
- 规则落地为代码与可执行审计：`internal/accessibility/naming.go`（引擎）、`cli.go`（报告 + 14 项证据断言）、`naming_test.go`（12 个新测试）、`cmd/nameaudit/` 与 `cmd/godesktop nameaudit`（同一入口）、`api.RunNameAudit`。`make test` 全绿，`make audit` 退出码 0。

口径说明：本仓库是无真实 UI 框架的逻辑骨架，没有真机屏幕阅读器采样条件。题面给出的 40% 是两版走查的现场统计；我把走查涉及的 10 个控件固化为 `accessibility.WalkthroughPanel()`，用题面规则写成确定性判定（无随机数、无拟合参数），基线恰好复算为 4/10。命令输出与测试断言都是可复跑的，不把规则模型冒充真机测量。

## 1. 事故链路与根因

题面现象：主窗口的“确定”被读成“按钮二”，设置窗口（`cmd/godesktop/main.go` 里 `ID=prefs、Title=设置` 的窗口）里的“确定”也被读成“按钮二”，用户无法区分。

在本仓库的模型里，根因有三层，分别对应三个已有/新增判定：

1. **控件没有显式可读名称**。种子测试 `internal/accessibility/accessibility_test.go` 的夹具就是 `ok=确定 / cancel="  " / save=确定`：`Missing` 判出 `cancel` 缺名。缺名控件走到框架兜底，按遍历顺序生成角色+序号占位名。
2. **占位名由默认顺序生成，且跨容器重复**。按钮的占位序号按“容器内同角色控件次序”计算：两个对话框的按钮次序都是 `[帮助(1), 确定(2), 取消(3)]`，于是两个无名“确定”都拿到 ordinal=2 → 都是“按钮二”。顺序号是位置属性，不是身份；换布局、换容器、换语言都会变，不能当名称用。
3. **同容器重名 + 硬编码不随语言变化**。种子夹具里 `save` 被标成“确定”，与 `ok` 在同一容器重名（现有 `Duplicates` 判出 `确定=[ok save]`）；而所有文案是中文字面量，切到 en-US 后名称与界面语言对不上。

由此得到题面要求的四条硬规则，全部在代码里强制：

- 可读名称必须显式给出（`Control.NameKey` 词典或非空可见文本）；补名版不允许走到顺序占位。
- 唯一性以**容器**为界：同一窗口对话框/同一菜单内不得重名；不同窗口（`dlg-main` 与 `dlg-prefs`）里的两个“确定”补名后同名是合法的——容器上下文（窗口标题）负责区分。
- 容器内重名按**角色后缀**区分（`确定（按钮）` / `确定（菜单项）`）；同角色仍撞名时用语义限定词（`确定（主窗口）`）；**绝不追加顺序号**。
- 名称随语言变化：`NameCatalog` 提供 zh-CN/en-US，`CanonicalName(c, loc)` 按语言解析；硬编码 `RawText` 只保留为基线证据。

## 2. 必须补名称的控件集合（判定方法）

集合由 `accessibility.RequiredNamingSet(panel)` 给出，分类与判定口径：

- `missing-name`：`RawText` 为空，且没有任何显式名称 → 基线读出顺序占位（`main.ok`、`prefs.ok`）。
- `blank-name`：`RawText` 去空白后为空（种子式 `"  "`）→ 同样缺名（`main.cancel`）。
- `mislabeled`：有硬编码文案，但与该控件 `NameKey` 在当前语言下的规范名不一致（`main.save` 的 `RawText="确定"`，而 `common.save` 的规范名是“保存/Save”）；它同时是种子 `Duplicates` 夹具里与 `ok` 重名的那个控件。

面板里其余 6 个控件基线名称本身成立，不在必须补名集合：`main.help/prefs.help`（帮助）、`prefs.cancel`（取消）、`tray.open`（打开）、`tray.settings`（设置）、`tray.exit`（退出）。它们仍统一改成 `NameKey` 驱动，为语言切换和唯一化提供同一套来源。

托盘三个菜单项与 `cmd/godesktop/main.go` 的 `api.AppTrayItems()` 同源；`model.TrayItem` 新增纯追加字段 `Key string`，演示菜单改为 `api.NewTray(api.AppTrayItems())`，因此审计的菜单行不是另造的夹具。

## 3. 两版摊开与差值核对

同一面板（10 控件、3 容器）、同一预言机，跑四种组合（`cmd/nameaudit` 实测输出）：

| 版本 | 语言 | 读错/总数 | 占比 |
|---|---|---|---|
| 不补（基线，硬编码+顺序占位） | zh-CN | 4/10 | 40.0% |
| 补名称（显式词典+容器唯一化） | zh-CN | 0/10 | 0.0% |
| 不补且切到英文（中文硬编码） | en-US | 10/10 | 100.0% |
| 补名称后切英文 | en-US | 0/10 | 0.0% |

差值核对：

- 对题面锚点：`40% → 0%`，`RateDelta(40, 0) = 40`（百分点），`RelativeReduction(40, 0) = 100%`。
- 对规则复算：基线 `RatePercent()==40`（测试 `TestWalkthroughBaselineReproducesFortyPercent` 用浮点精确断言），补名版 `MisreadCount()==0`；`RateDelta` 对越界输入（<0 或 >100）返回 `model.ErrBadOption` 包装的错误。
- 因果闭环：基线读错集合 `[main.ok, main.cancel, main.save, prefs.ok]` 与 `RequiredNamingSet` 的 4 个 ID 完全相等（CLI 断言“基线读错集合=必须补名集合(4个)”）。也就是说，要补的集合恰好解释全部 40% 读错；按第 1 节四条规则补完后，规则判定的残留读错为 0。这就是“可证明名称必须显式给出”的可执行形态，而不是口头结论。

复跑：

```bash
go run ./cmd/nameaudit                 # 报告 + 14 项断言，全过退出码 0
go run ./cmd/godesktop nameaudit --lang en
make audit
go test ./internal/accessibility/ -v    # 15 个测试全过
```

## 4. 菜单项与按钮分开判定（默认命名规则不同）

这是题面明确要求的分叉，代码里是两条独立规则，不是一个 `Text==""` 通吃：

| 维度 | 按钮 `button` | 菜单项 `menu-item` / 托盘项 `tray-item` |
|---|---|---|
| 名称首要来源 | 可见文本 / 显式标签 / `NameKey` | 菜单项的 `Label` 文本本身就是默认名称（菜单语义里 label 即 name） |
| 全空时的兜底 | 角色名 + **容器内同角色序号**的本地化占位：zh `按钮二`，en `Button 2` | 仅当 `Label` 缺失才退化，按**容器内菜单族位置**给占位：zh `菜单项二`，en `MenuItem 2`；空标签菜单项记 `menu-label-missing` 缺陷（真实菜单里它应是 separator，而不是无名 item） |
| 本次事故 | `main.ok`/`prefs.ok` 两个无名确定 → 都合成 `按钮二` | 托盘 `open/settings/exit` 都有 Label+Key，基线即显式可读，不产生占位 |
| 接入方式 | `Control{Role: RoleButton}` | `ControlsFromTray([]model.TrayItem, ...)` 适配真实 `tray` 数据，`Role=RoleTrayItem` |

测试锁定差异：`TestButtonAndMenuItemDefaultRulesDiffer` 断言 `DefaultPlaceholder(RoleButton,2,zh)==“按钮二”`、`DefaultPlaceholder(RoleMenuItem,2,zh)==“菜单项二”`、`DefaultPlaceholder(RoleButton,2,en)=="Button 2"`，并验证真实托盘三项全部 `Explicit && !Misread`、空标签菜单项判 `menu-label-missing`。

## 5. 重名消解：角色后缀优先，顺序号禁用

`UniqueNames(cs, loc)` 的策略与证据夹具（`SuffixProofCases`，CLI [4] 段与 `TestRoleSuffixDisambiguation` 锁定）：

1. **先恢复真实动作名**。种子式同角色重名 `ok=确定 / save=确定` 不是加后缀能解决的——`save` 的正确名称是“保存”（`common.save`），补名后 `seed.ok→确定、seed.save→保存`，碰撞自然消失。这对应现实里“控件文案贴错”的修复。
2. **确实同名且角色不同 → 角色后缀**：同一容器内按钮与菜单项都叫“同步”时，zh 输出 `同步（按钮）` / `同步（菜单项）`，en 输出 `Sync (Button)` / `Sync (MenuItem)`。后缀文案走 `roleNames` 词典，随语言变化。
3. **同角色仍撞名 → 语义限定词**：两个“确定”按钮分别属于主窗口/设置窗口语境时，输出 `确定（主窗口）` / `确定（设置窗口）`（`Control.Qualifier`），这是语义区分，不是编号。
4. 测试遍历全部补名结果，断言不含阿拉伯数字；`按钮二/菜单项二` 这类顺序名只允许出现在基线 `AuditBaseline` 的 `Announced` 里，作为缺陷证据。

容器边界由 `UniqueNames` 的分组键 `Container + 规范名` 与 `AuditRemediated` 的容器内唯一性复核共同保证；`TestDuplicatesScopedToContainer` 验证两个不同容器的 `main.ok/prefs.ok` 补名后都保留“确定”且不判重。

## 6. 多语言

- 词典 `NameCatalog` 覆盖面板全部 9 个 key（含 `common.ok/cancel/save`、`button.help`、`tray.open/settings/exit`、两个窗口标题、后缀证明用 `proof.sync`），每个 key 都有 zh-CN 与 en-US；`TestRemediatedCensusZeroInBothLocales` 与 CLI 断言“面板全部 NameKey 双语词典齐套”。
- `Localized` 目标语言缺失时回退中文；`AuditBaseline` 对 `RawLang != Locale` 的硬编码文案记 `locale-mismatch`。
- `model.TrayItem.Key` 是纯追加字段，`api.AppTrayItems()` 给三个托盘项挂上 key；`cmd/godesktop demo` 的托盘改为同源数据（演示输出 `tray enabled: 2 check: true`：open/settings 可点，exit 被规则禁用）。
- 切语言不需要改控件树：审计以 `Locale` 参数重算名称；未来接真实 i18n 资源包时，只需让 `Localized` 背后的词典可替换为分包加载，判定与 census 不变。

## 7. 落地文件与验证

| 文件 | 内容 |
|---|---|
| `internal/accessibility/naming.go` | `Role/Locale`、`NameCatalog`、中文序数、按钮/菜单两套 `DefaultPlaceholder`、`Control/Container/WalkthroughPanel/AppTrayItems/ControlsFromTray`、`CanonicalName/UniqueNames`（角色后缀+语义限定）、`AuditBaseline/AuditRemediated/Census`、`RequiredNamingSet`、`RateDelta/RelativeReduction`、`SuffixProofCases` |
| `internal/accessibility/cli.go` | `RunCLI` 报告、宽度对齐表格、`runChecks` 14 项证据断言（失败退出 1）、`--lang` 归一化 |
| `internal/accessibility/naming_test.go` | 12 个新测试：40% 复算、集合精确性、双语零读错、双“按钮二”、按钮/菜单规则差异、后缀三级消解、容器边界、语言切换、差值函数、CLI 报告、未知语言退出码、旧原语回归 |
| `internal/accessibility/accessibility.go` / `_test.go` | 未改；原有 `Missing/Duplicates/FocusOrderOK/NeedsOwnRing` 与 3 个测试保持通过 |
| `cmd/nameaudit/main.go` | 独立审计命令 |
| `cmd/godesktop/main.go` | 增加 `nameaudit` 子命令；demo 托盘改用 `api.AppTrayItems()`（带 Key、新增 settings 项），demo 路径输出保持可跑、退出 0 |
| `api/accessibility.go` / `api/accessibility_test.go` | `RunNameAudit`、`AppTrayItems` 包装与 API 层测试 |
| `internal/model/model.go` | `TrayItem` 追加 `Key string`（纯追加，旧字面量与测试不受影响） |
| `Makefile` / `README.md` | 新增 `make audit` 目标与命令文档 |
| `docs/accessible-naming-report.md` | 本报告 |

实测记录（go1.26.8，`go.mod` 仍声明 go 1.21，无外部依赖）：

- `go vet ./...`：无输出通过。
- `go test ./... -count=1`：全部包 ok；`internal/accessibility` 15 个测试全 PASS（原 3 + 新 12），`api` 5 个全 PASS（原 4 + 新 1）。
- `go test -race ./internal/accessibility/ ./api/`：通过（引擎与词典只读、无共享可变状态）。
- `go build ./...`：通过。
- `go run ./cmd/nameaudit`：退出码 0，末尾 `nameaudit: 全部证据断言通过（14 项）`。
- `go run ./cmd/godesktop demo`：退出码 0；`go run ./cmd/godesktop nameaudit --lang en`：退出码 0。

## 8. 审计命令完整输出（本次实测）

```text
godesktop 无障碍可读名称审计（按钮 / 菜单项分开判定）
语言参数: zh-CN；走查面板控件: 10；容器: 3
口径: 确定性规则判定（非真机读屏采样）；40% 为题面两版走查的现场口径，本审计在同一面板上复算。

[1] 必须补名称（含误标更正）的控件集合：4 个

  容器       控件ID       角色  缺陷分类         基线读出  补名 zh  补名 en
  dlg-main   main.ok      按钮  缺名(顺序占位)   按钮二    确定     OK
  dlg-main   main.cancel  按钮  空白名           按钮三    取消     Cancel
  dlg-main   main.save    按钮  误标/同容器重名  确定      保存     Save
  dlg-prefs  prefs.ok     按钮  缺名(顺序占位)   按钮二    确定     OK

[2] 补名称前后读错占比核对（同一 10 控件面板，同一规则预言机）

  版本                        语言   读错/总数  占比
  不补（基线）                zh-CN  4/10       40.0%
  补名称（显式+i18n+唯一化）  zh-CN  0/10       0.0%
  不补且切到英文（硬编码）    en-US  10/10      100.0%
  补名称后切英文              en-US  0/10       0.0%

  差值核对: 题面锚点 40%（不补 zh 现场口径）→ 补名后 0.0%；
            规则复算基线 40.0% 与锚点一致；差值 Δ = 40.0 个百分点，相对下降 100.0%。

[3] 按钮与菜单项的默认命名规则（分开判定）
  按钮 button 无显式名 → 按钮二（ordinal=2）/ "Button 2"
  菜单项 Label 即名称；空 Label 才退化 → 菜单项二 / "MenuItem 2"

[4] 容器内重名消解
  种子夹具: 缺名=[seed.cancel]；重名组 确定=[seed.ok seed.save]
  跨角色: sync.btn="同步（按钮）"  sync.menu="同步（菜单项）"
  英文:   sync.btn="Sync (Button)"  sync.menu="Sync (MenuItem)"
  同角色: ok.main="确定（主窗口）"  ok.prefs="确定（设置窗口）"

[6] 证据断言: 14/14 PASS
nameaudit: 全部证据断言通过（14 项）
```

完整逐行输出以 `go run ./cmd/nameaudit` 为准；报告中的数字与该命令、与单元测试三者同源（都调用 `AuditBaseline/AuditRemediated/RequiredNamingSet/RateDelta`）。
