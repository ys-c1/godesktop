# 投放撤销（Drop Undo）设计与契约

针对反馈“拖错文件，目标目录同名文件被覆盖，找不到撤销入口；投放没记日志，
也没有回收站兜底”，`internal/dropzone` 在既有判定能力（扩展名/文件头/深度/
悬停）之上，新增一套**可证明回到操作前状态**的投放撤销体系，并提供两版对照
实验核对撤销成功率与磁盘占用差值。

- 核心实现：`internal/dropzone/undo.go`、`journal.go`、`store.go`、`audit.go`、`report.go`
- 测试固化：`internal/dropzone/undo_test.go`、`audit_test.go`（`make test`）
- 命令行入口：`cmd/dropundo`（投放/列表/撤销/重投/过期清理）
- 对照报告生成：`cmd/undoreport`（产物 `artifacts/undo-report.md|json`，
  提交快照见 `docs/drop-undo-report.md`）

## 1. 必须支持撤销的投放操作集合

圈定原则：**凡是对目标目录（移动场景还包括源位置）产生了字节级状态变更的
投放，都必须能在撤销窗口内整批撤销回操作前状态。** 集合由
`MandatoryUndoSet()` / `Classify()` 以代码形式固化，报告与测试共用同一份定义：

| 类别（`OpKind`） | 触发条件 | 撤销必须还原的前态 |
| --- | --- | --- |
| `place-copy-new` | 复制投放，目标无同名文件 | 删除本次落入目标的文件；源未动 |
| `place-copy-overwrite` | 复制投放覆盖同名目标（误覆盖事故核心） | 用覆盖前 `prev/` 备份逐字节还原目标（SHA-256 校验、权限与 mtime 还原） |
| `place-move-new` | 移动投放，目标无同名文件 | 删除目标处文件，并把源文件从暂存副本按原权限/时间还原回原路径 |
| `place-move-overwrite` | 移动叠加同名覆盖（风险最高） | 还原被覆盖的旧目标备份；同时把被移走的源文件还原回原路径 |

批级规则：一次拖入的多个文件共享一个 `BatchID`，撤销以批次为单位**级联**
执行——一个 `Undo(BatchID)` 退回全部条目，返回逐条 `EntryResult`；
全部哈希校验通过才把批次置为 `undone`。

**不在集合内**（不产生状态变更，无需撤销）：

- 扩展名白名单/文件头/深度判定被拒的文件（`Parse` 的 `Rejected`，不落盘）；
- 冲突策略 `skip` 跳过的同名条目；
- 悬停状态机事件、UI 判定等纯交互状态；
- 超过 24h 窗口已被 TTL 清除的批次（按约定不再保留，`Undo/Redrop`
  返回 `ErrExpired`；元数据已删时回查 `journal.jsonl` 的诞生时间判定）。

冲突策略 `rename` 会自动改名为 `name (1).ext`，不覆盖任何既有文件，
归入 `place-copy-new` 语义；默认策略为 `overwrite`（覆盖前必先备份）。

## 2. 操作前状态如何被保留（回收站兜底）

撤销仓库（`Config.StoreDir`）布局：

```
<StoreDir>/
  journal.jsonl                     # 只追加审计日志：drop/undo/redrop/expire/drop_failed/undo_failed
  batches/<batch-id>/
    meta.json                       # 批次与条目元数据：路径、哈希、权限、时间、状态、TTL
    payload/<seq>.bin               # 投放载荷的可信暂存副本（每文件一份）
    prev/<seq>.bin                  # 被覆盖目标的操作前备份（仅覆盖条目）
```

每次 `Drop` 对每个条目严格按序执行：

1. **暂存载荷**：先把投放源复制进 `payload/` 并计算 SHA-256。此后落盘、
   校验、撤销还原源、撤回后重投都以这份字节为准——源文件被移动、删除或
   用户找不到原文件都不影响恢复与重投。
2. **备份前态**：若目标已存在同名文件，把旧目标复制进 `prev/`，记录其
   SHA-256、大小、权限位、mtime。这就是“回收站兜底”：覆盖不再销毁旧字节。
3. **落盘**：复制方式从暂存副本原子写入目标（临时文件 + rename）；移动方式
   优先 `os.Rename`（同文件系统原子替换，旧目标已备份），跨设备失败时回退
   为“暂存复制到目标 + 删除源”。
4. **回读校验**：对落盘目标重算哈希，与载荷摘要不一致则整批失败并补偿回滚。

撤销 `Undo` 的还原动作与第 1、2 步一一对应，且每个还原都做摘要校验：

- 覆盖条目：`prev/` → 目标（原子替换，还原权限/mtime），校验 `PrevSHA256`；
- 新增条目：删除目标；
- 移动条目：`payload/` → 原始 Source（还原权限/mtime），校验 `SHA256`。

`TreeDigest(dir)` 把目录树摘要为 `相对路径 -> sha256:size:mode`，
`DigestEqual` 用于测试与审计证明“撤销前后文件树完全一致”。

## 3. 撤销窗口：24 小时硬限制

- `Config.TTL` 默认 `DefaultTTL = 24 * time.Hour`；批次 `ExpiresAt = CreatedAt + TTL`。
- 时钟通过 `Config.Now func() time.Time` 注入，测试与对照实验用可控时钟，
  不依赖真实等待。
- `PurgeExpired()` 删除所有到达窗口的 `batches/<id>/` 目录并逐条写
  `expire` 日志；`Undo/Redrop` 对过期批次返回 `ErrExpired` 且不保留工件。
- 边界语义：到达 `ExpiresAt` 即视为过期（`now >= ExpiresAt`）；
  窗口内（如 23h59m）撤销正常。
- `journal.jsonl` 作为审计日志保留（只含时间、批次、路径、哈希与计数，
  **不含文件字节**）；磁盘核算把“批次工件”与“日志”分开统计。

## 4. 级联撤销与失败语义

- 一个批次 = 一次投放手势的全部文件；`Undo` 遍历全部条目，**不因单条失败
  中断**，最后给出 `UndoReport{Total, Succeeded, Failed, Results[]}`。
- 全部成功：批次 `active → undone`，写 `undo` 日志。
- 存在失败（如备份被外部删除）：成功的条目照常还原，失败条目录入
  `UndoError`，批次保持 `active` 可重试，写 `undo_failed` 日志，
  `Undo` 返回聚合错误——绝不把部分失败报成成功。
- 对已 `undone` 的批次再次 `Undo` 是幂等收敛（`Reapplied=true`），
  仍会按备份重新校验还原。

## 5. 撤回后重新投放（不逼用户找原文件）

`Redrop(BatchID)` 只允许作用于 `undone` 批次（否则 `ErrNotUndone`）：

1. 仅凭父批次 `payload/` 暂存副本，把每个文件重新写到原 `Target`；
   全程不读取、不要求原始 `Source` 仍存在（测试中先删除全部源文件再重投）。
2. 重投产生**新批次**（`ParentID` 指向父批次，状态 `active`，同样享有 24h
   撤销窗口）：重投时目标若已存在（覆盖类在撤销后已还原为旧内容），
   会把当前目标再备份为新批次的 `prev/`，因此**重投本身也可再次撤销**，
   撤销后目标回到“第一次撤回后”的状态。
3. 父批次置为 `redropped` 终态并写 `redrop` 日志，形成可追溯血缘。

## 6. 对外 API 与命令行

```go
m, _ := dropzone.New(dropzone.Config{StoreDir: "/var/lib/godesktop/undo"})
res, _ := m.Drop(dropzone.DropRequest{
    DestDir: "/home/u/投件箱", Sources: []string{...},
    Mode: dropzone.ModeCopy, Collision: dropzone.CollisionOverwrite,
    AllowExt: []string{".png", ".jpg"}, // 可选：复用扩展名白名单
})
list, _ := m.List()                 // 撤销入口数据：状态/剩余窗口/文件数/字节/类别
rep, _ := m.Undo(res.Batch.ID)      // 整批级联退回
nb, _ := m.Redrop(res.Batch.ID)     // 撤回后凭暂存重投
n, _ := m.PurgeExpired()            // 24h TTL 清理
total, batchBytes, _ := m.DiskUsage()
```

CLI（与桌面 UI 的撤销菜单共用同一 Manager）：

```bash
go run ./cmd/dropundo drop   -store ~/.godesktop/undo -dst ~/Downloads/投件箱 a.png b.jpg
go run ./cmd/dropundo list   -store ~/.godesktop/undo
go run ./cmd/dropundo undo   -store ~/.godesktop/undo <batch-id>
go run ./cmd/dropundo redrop -store ~/.godesktop/undo <batch-id>
go run ./cmd/dropundo expire -store ~/.godesktop/undo
```

## 7. 两版对照与“成功率 × 磁盘占用”核对

`RunComparison`（`internal/dropzone/audit.go`）在真实文件系统上用固定种子
生成 1000 起确定性事故（恰 430 起同名覆盖，占比 43.0%，对齐现场统计
“误覆盖恢复失败占比四成三”），分别跑：

- **不可撤销版**：直接覆盖/移动，无日志、无备份、无回收站。覆盖类的旧字节
  不可重建 → 430 起失败；新增类可手工清理 → 570 起恢复。成功率 57.0%、
  失败率 43.0%。
- **可撤销版**：同一语料走完整 Manager，逐批 `Undo` 并做哈希/树摘要校验
  → 1000/1000 回到操作前状态，成功率 100.0%。

本次实测（种子 20261208，报告由 `cmd/undoreport` 生成）：

| 指标 | 不可撤销版 | 可撤销版 | 差值 |
| --- | --- | --- | --- |
| 恢复成功率 | 57.0% | 100.0% | **+43.0 个百分点** |
| 误覆盖恢复失败率 | 43.0% | 0.0% | −43.0 pp（430 起全部收敛） |
| 撤销仓库批次工件（投放后） | 0 B | 1.1 MiB（1,166,056 B，均 1166.1 B/事故） | +1.1 MiB |
| 审计日志 | 0 B | 229.3 KiB（不含文件字节） | — |
| TTL 25h 清理后批次工件 | 0 B | 0 B | 实测回收 1.2 MiB（1,237,814 B，含级联/重投批次） |

对照实验内置 6 项证明并全部 PASS：43% 复现、100% 撤销、成功率/磁盘权衡、
6 文件混合批次一次级联且双树摘要一致、删源后 Redrop 且重投可再撤销、
24h TTL 清除 1002 个批次并对过期 Undo 返回 `ErrExpired`。
完整数字与检查明细见 [`docs/drop-undo-report.md`](./drop-undo-report.md)
（运行时产物在 `artifacts/undo-report.md` / `.json`）。

复现：

```bash
make test
go run ./cmd/undoreport -n 1000 -seed 20261208 -ratio 0.43 \
  -work artifacts/undo-audit-work -out artifacts/undo-report
```

## 8. 边界与已知限制

- 执行层目前处理**普通文件**；目录投放返回 `ErrNotFile`（目录递归深度判定
  已由 `DepthOK` 提供，递归执行可在后续接入）。
- 撤销以本地仓库与本地时钟为准；多设备/多实例共享同一 StoreDir 时由
  `Manager.mu` 串行化进程内操作，跨进程并发不在本期范围。
- 撤销语义是“回到本次投放前”；若用户在投放后手工改写了目标文件，撤销会
  用前态覆盖该改写（标准撤销语义）。失败条目不会被静默吞掉。
- TTL 清理只删批次工件；`journal.jsonl` 作为审计日志保留，如需日志留存
  策略可在后续按行归档/轮转。
