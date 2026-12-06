# 窗口快照版本、校验与恢复治理报告

对应清单四项：

1. 旧快照没有版本号，新版本按新字段解析旧格式，位置读成零值；
2. 旧快照没有校验，损坏条目被当合法值（无校验错位占比约七成）；
3. 恢复后坐标没有按当前屏幕二次夹屏，拔掉外接显示器后仍越界（策略当时未定）；
4. 历史窗口记录没有上限，恢复时把三年前的窗口也一并开出。

结论先行：

- 第 1、2 项由**同一条迁移管线**解决：`DecodeSnapshot` 先识别版本，把 v0 旧快照
  迁移到 v1，再对**版本 + 字段范围**做整体校验；任一不过，整份快照丢弃并回默认布局。
- 第 3 项的决策：**恢复路径必须再夹一次屏，而且用“完整包含”夹取**（`ClampRestore`），
  与交互打开时“至少露出标题栏”的 `Clamp` 分开。理由见下文。
- 第 4 项用 `HistoryStore` 的**条数上限（默认 200）+ 年龄上限（默认 365 天）**解决，
  恢复时按时间过滤，三年前的记录不再入栈。
- 固定确定性语料 1000 例的 A/B 对照（`make snapshot`，数据在
  `artifacts/snapshot/result.json`）：无校验版错位 **700/1000 = 70.0%**；
  迁移+校验版错位 **0/1000 = 0%**，350 条坏快照全部整体拒绝并回默认布局。

## 1. 快照格式与一次迁移

### v1（当前格式，带版本信封）

```json
{
  "version": 1,
  "saved_at": "2026-12-06T16:00:00Z",
  "screen": {"x": 0, "y": 0, "w": 1920, "h": 1080},
  "windows": [
    {
      "id": "main", "title": "主页", "kind": "", "visible": true, "z": 0,
      "bounds": {"x": 120, "y": 80, "w": 800, "h": 600},
      "updated_at": "2026-12-06T16:00:00Z"
    }
  ]
}
```

### v0（旧快照，无版本号）

旧落盘没有信封、没有 `version`，内容是一个裸 JSON 数组，几何字段在演进中存在三种形态，
迁移器全部兼容（`internal/window/snapshot.go` 的 `decodeLegacyRecord`，
`encoding/json` 键名大小写不敏感同时覆盖 Go 默认导出形态）：

| 形态 | 几何字段 | 示例 |
|---|---|---|
| 扁平短名 | 顶层 `x/y/w/h` | `[{"id":"a","x":120,"y":80,"w":700,"h":500}]` |
| 扁平长名 | 顶层 `x/y/width/height` | `[{"id":"a","width":700,"height":500,...}]` |
| Go 默认形态 | `Bounds:{X,Y,W,H}` | `[{"ID":"a","Bounds":{"X":120,"Y":80,"W":700,"H":500}}]` |
| 嵌套小写 | `bounds:{x,y,w,h}` | `[{"id":"a","bounds":{"x":120,...}}]` |

修复前的解析器只按新结构的嵌套 `bounds` 取坐标，旧记录的顶层字段全部落空，
`Rect` 成为零值 `{0,0,0,0}`——这正是第一项“位置读成零值”的机制。
迁移后这些用例的坐标逐字段断言相等（见 `TestLegacySnapshotMigrationCoordinates`）。

版本策略在解析窗口**之前**判定（`wireHeader`）：

- 首字节 `[` → 按 v0 裸数组迁移；
- `{` 且 `version` 缺失/为 0 → 按无版本旧信封迁移；
- `version == 1` → 按 v1 严格解析；
- `version > 1` 或为负 → 直接 `ErrSnapshotVersion`，不尝试按旧字段猜测。

## 2. 校验必须同时覆盖版本与字段范围

`ValidateSnapshot` 在迁移归一化之后执行，规则：

| 校验项 | 规则 | 失败错误 |
|---|---|---|
| 版本 | 必须为当前 `SnapshotVersion`（未来版本在头解析阶段先挡） | `ErrSnapshotVersion` |
| 条数 | `len(records) <= 512` | `ErrSnapshotInvalid` |
| ID | 去空白后非空；快照内唯一 | `ErrSnapshotInvalid` |
| 宽/高 | `1 <= W,H <= 32768`（零、负、天文数字都拒） | `ErrSnapshotInvalid` |
| X/Y | `-1_000_000 <= X,Y <= 1_000_000`（兼容多屏负坐标） | `ErrSnapshotInvalid` |
| Z | `Z >= 0` | `ErrSnapshotInvalid` |
| JSON | 语法/类型错误（如 `"w":"big"`） | `ErrSnapshotCorruptJSON` |

关键策略是**整份快照原子判废**：一条损坏不等于丢弃一个窗口，而是
`DecodeSnapshot` 返回错误 → `App.RecoverLayout` 调用 `Windows.Reset()` 后
打开 `DefaultLayout`（单个 `main` 窗口，经 `ClampRestore` 保证完整在屏内）。
这避免了“好条目 + 坏条目混装”时把垃圾坐标送进窗口栈。

版本与字段范围缺一不可，实验里各有独立证据：

- `corrupt-future-version`（50 例）：`version:2` 且几何改成 `geo:{left,top,width,height}`。
  无校验版按 v1 字段解析 → 坐标全零 → 错位；校验版在版本头就拒绝 → 回默认。
  只校验字段范围挡不住这种“新版本语义”；只校验版本、不校验范围则挡不住
  `w:0`、负宽、`9999999`、重复 ID 等语义损坏。

## 3. A/B 对照实验（有无校验两版摆开）

实现：`internal/window/experiment.go`（确定性生成，无随机数），
命令：`make snapshot` 或 `go run ./cmd/snapshot-check artifacts/snapshot`，
结构化结果：`artifacts/snapshot/result.json`；
回归断言：`internal/window/experiment_test.go` 锁定 700/0 的结论。

语料固定 1000 例，构成对应现场观测到的缺陷分布：

| 类别 | 数量 | 构造 | 无校验版结果 | 校验版去向 | 校验版错位 |
|---|---:|---|---:|---|---:|
| `legacy-v0` | 300 | 无版本裸数组 + 旧扁平字段，坐标真实有效 | 300 错位（坐标读零） | `migrated`，坐标与真值逐值相等 | 0 |
| `corrupt-zero-size` | 50 | `w=0` | 50 错位 | `defaulted` | 0 |
| `corrupt-negative-dim` | 50 | `w=-800` | 50 错位 | `defaulted` | 0 |
| `corrupt-huge-dim` | 50 | `w=9999999` | 50 错位（越界） | `defaulted` | 0 |
| `corrupt-far-coord` | 50 | `x=9000000` | 50 错位（越界） | `defaulted` | 0 |
| `corrupt-duplicate-id` | 50 | 两条同 ID | 50 错位（栈无法表示） | `defaulted` | 0 |
| `corrupt-empty-id` | 50 | `id="  "` | 50 错位 | `defaulted` | 0 |
| `corrupt-future-version` | 50 | `version:2` + `geo` 新字段 | 50 错位（读成零） | `defaulted`（版本拒绝） | 0 |
| `topology-unplug` | 50 | 合法 v1，坐标在已拔掉的右外接屏（虚拟桌面 3840 宽，X≥1920） | 50 错位（不在当前 1920 屏内） | `clamped`，按当前屏完整夹回 | 0 |
| `clean-v1` | 300 | 合法 v1，坐标在当前屏内 | 0 错位 | `valid`，坐标不变 | 0 |
| **合计** | **1000** | | **700 错位 = 70.0%** | **650 恢复 / 350 拒绝并回默认** | **0** |

口径说明：A 版（无校验）复刻修复前行为——解析器只认新嵌套字段、忽略版本、
不做范围检查、恢复时原样落位不夹屏；B 版直接调用生产代码 `DecodeSnapshot` →
`RestoreSnapshot`（含迁移、校验、年龄过滤、当前屏夹屏），坏文件走
`DefaultLayout`。“错位”判定为：ID 空/重复、宽高非正、或矩形不能完整落在
当前 1920×1080 屏幕内；对合法用例还额外比对恢复坐标与生成真值
（拔线类比对 `ClampRestore` 后的期望值）。70% 由程序按固定语料计算并被测试断言，
不是硬编码数字；该实验是对现场七成错位机制的确定性复现，语料配比按清单描述的
缺陷构成设定。

## 4. 第三项决策：恢复路径上夹一次屏，且要“完整夹屏”

**决定：做。** 而且不能复用交互路径的标题栏规则，恢复路径使用新增的
`ClampRestore`（`internal/window/window.go`）：

- 交互 `Open` / 用户拖动沿用 `Clamp`：只保证 `Y + 24（标题栏）` 不超出屏幕底边，
  允许窗口主体部分移出屏幕——这是桌面窗口的常见交互，标题栏仍可拖回。
- 启动恢复面对的是**保存时拓扑 → 当前拓扑**的变化（拔线、分辨率改变、主屏切换），
  目标是“恢复后每个窗口立即可见且可用”，因此 `ClampRestore` 把**整个矩形**
  完整包含进当前屏幕；窗口比屏幕大时先缩到屏幕尺寸，极小屏幕再退化为保标题栏。
- `Manager.Restore` 改走 `ClampRestore`；`Manager` 新增 `Screen()`/`SetScreen()`，
  运行时换屏也能让后续恢复按新拓扑夹取。

回归用例 `TestRestoreClampsAgainstCurrentScreenAfterUnplug`：双屏
`{0,0,3840,1080}` 下保存 `ext={2600,120,800,600}` 与
`body-off={100,1000,400,300}`（后者在旧标题栏规则下底边 1300 已超出 1080，
只是标题栏 1000+24 勉强在屏内）；用 1920×1080 新管理器恢复后，两个窗口都满足
`X>=0,Y>=0,X+W<=1920,Y+H<=1080`。demo 中 `ext` 实际被夹到
`{1120,120,800,600}`。

## 5. 第四项：历史记录上限与年龄过滤

`HistoryStore`（`internal/window/snapshot.go`）按窗口 ID 去重 upsert，每条带
`UpdatedAt`：

- 条数上限 `MaxRecords`（默认 `MaxHistoryRecords = 200`）：`Prune(now)` 先删超龄，
  再按 `UpdatedAt` 最旧优先淘汰到上限以内，同时保留其余记录的原有顺序；
- 年龄上限 `MaxAge`（默认 `365*24h`）：`Prune` 与 `Active/Restore` 双重过滤，
  零时间戳的 v0 旧记录视为“年龄未知”保留（迁移保真优先），带时间戳的三年前记录排除；
- 支持 JSON/文件往返（`EncodeHistory/DecodeHistory`、`SaveHistoryFile/LoadHistoryFile`）；
- 带互斥锁，`go test -race` 通过。

实验附带的历史演示（`HistoryDemoReport`）：播种 250 条（200 条近 200 天 +
50 条整三年前），上限 100 条/365 天 → `Prune` 后 100 条，`Active` 100 条，
其中三年前记录 **0**。应用层 `App.RestoreHistory` 经 `Manager.Restore` 恢复，
同样享受恢复路径夹屏。

## 6. 接线与复现

- `api.Options` 新增 `MaxHistoryRecords`、`MaxRecordAge`，`DefaultOptions` 给默认值；
  `api.App` 持有 `History *window.HistoryStore`。
- `api.App.RecoverLayout(data, now)`：迁移+校验+恢复的唯一应用入口，坏快照回默认；
  `RememberLayout` 把当前栈写入历史库；`RestoreHistory`/`PruneHistory` 对应第四项。
- `cmd/godesktop demo` 依次演示 v1 往返、旧快照迁移、坏快照回默认、拔线夹屏、
  三年前记录过滤。
- `Makefile` 新增 `make snapshot`。

测试：

```
make test          # go vet ./... && go test ./...
make snapshot      # 重跑 A/B 并写 artifacts/snapshot/result.json
go run ./cmd/godesktop demo
```

新增/扩展测试：`internal/window/snapshot_test.go`（迁移三形态、14 类坏快照、
往返、拔线夹屏、换屏、历史 cap/年龄/upsert/JSON、快照年龄过滤、默认布局安全、
文件往返、重复 ID 入栈）、`internal/window/experiment_test.go`（700/0 结论与
确定性）、`api/snapshot_test.go`（应用级回退/迁移/拔线/历史）。
全量 `go test ./...` 与 `go test -race ./internal/window ./api` 均通过。

## 7. 涉及文件

| 文件 | 改动 |
|---|---|
| `internal/window/window.go` | 抽出包级 `Clamp`；新增 `ClampRestore`、`Screen/SetScreen/Reset`；`Restore` 改严格夹屏 + 同 ID upsert |
| `internal/window/snapshot.go` | 新增：v1/v0 格式、迁移、校验、编解码/文件、`DefaultLayout`、`RestoreSnapshot`、`HistoryStore` |
| `internal/window/experiment.go` | 新增：1000 例确定性 A/B 语料、两版管线、指标与终端报告、历史演示 |
| `internal/window/snapshot_test.go` / `experiment_test.go` | 新增测试 |
| `api/api.go` / `api/snapshot.go` / `api/snapshot_test.go` | Options 与 App 历史库接线、`RecoverLayout` 等应用入口与测试 |
| `cmd/godesktop/main.go` | demo 串联四项治理 |
| `cmd/snapshot-check/main.go` | 新增实验命令，落盘 `artifacts/snapshot/result.json` |
| `Makefile` / `README.md` / `docs/window-snapshot-report.md` | `snapshot` 目标、文档与本报告 |
| `artifacts/snapshot/result.json` | 实验原始结果 |
