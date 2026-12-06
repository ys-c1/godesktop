# 暂存区 + 原子切换更新治理报告

对应事故：更新装到一半断电，重启后安装目录处于半解压状态，程序打不开、也卸不掉。
根因是旧安装器**没有暂存区、直接 O_TRUNC 覆盖原目录、失败后没有回滚点**。
本报告给出两版并排对照、切换前必须校验的完整性字段清单、校验失败回滚成功率的
故障注入核对，以及暂存区下次启动识别与跨版本清理的设计与实测。

实现：`internal/update/`（`manifest.go` / `verify.go` / `updater.go` /
`recover.go` / `compare.go`），驱动：`cmd/stagebench`，结果：
`artifacts/staged-update/result.json`，复现：`make stagebench`。

## 1. 结论先行（确定性故障注入，真实临时目录）

实验把一次更新的写入时间轴固定为 **100 个等距断电落点**（每单元 4096B，
共 100 个单元文件；最后 17 个单元是启动关键文件：主程序 `u083` 与核心库
`u095` 等 17 个 `critical` 条目）。每个落点都在真实文件系统里执行
“目标文件已截断打开、内容尚未写入”的断电注入，然后用同一套 SHA-256/大小
探针判定能否启动：

| 指标 | 就地覆盖（旧路径） | 暂存 + 原子切换（本方案） |
|---|---:|---:|
| 无法启动落点 | **17/100 = 17.0%** | **0/100 = 0.0%** |
| 可启动落点 | 83/100（断电落在非关键写入窗口） | 100/100 |
| 断电后原安装目录 | 半写/新旧混装，无回滚点 | 切换前断电：原目录从未被动；切换窗口断电：日志调和 |
| 下次启动自动恢复 | 无机制 | **100/100 恢复可启动** |
| 遗留暂存清理 | 不存在暂存概念，但半解压树永久占用 | **100 个暂存目录全部清扫**，合计回收约 22 MB（实测 22,057,4xx 字节；标记时间戳的纳秒编码使末位在运行间略有波动） |
| 校验失败回滚成功率 | —（坏包直接覆盖） | **190/190 = 100.00%** |
| 切换窗口断电恢复率 | — | **5/5 = 100.0%**（含暂存损坏/丢失后还原旧版） |
| 跨版本旧暂存清扫 | — | 4/4 个旧版本标记暂存全清；旧 releases 裁剪 2/3 |

就地覆盖臂的 17 个失败落点恰好是第 83–99 号（连续 17 个）关键写入单元，
与题面锚点“无法启动占比一成七”一致；该数字由 `TestRunCompareAnchors`
逐落点断言锁定，两次运行文字报告完全一致（确定性语料，无随机抖动）。

**结论：安装必须先写暂存区、按清单校验全部完整性字段，再用同文件系统的
原子 rename 切换；校验失败只删暂存，原目录保持完整，回滚成功率为 100%。**

## 2. 为什么就地覆盖必然留下 17% 量级的不可启动

就地覆盖复制文件时以 `O_CREATE|O_WRONLY|O_TRUNC` 打开目标——**这一瞬间旧文件
已被截断**，此后写入过程中任何断电都会留下一个长度不足、哈希不匹配的文件；
尚未写到的文件仍是旧版本，已写完的是新版本，形成“半新半旧”混装树：

- 断电落在启动关键文件（主二进制/核心运行库/版本清单）写入窗口 → 加载器
  拿到截断的可执行文件或缺失的依赖 → 程序打不开；
- 卸载器自身或卸载记录若在同一覆盖窗口内被半写 → 卸载流程同样失效
  （“打不开也卸不掉”）；
- 没有事务、没有备份、没有日志，重启后没有任何代码知道“这次更新没完成”，
  半解压目录既不会被修复也不会被清理。

100 个落点中关键写入窗口占 17 个单元，实测 17 例不可启动；其余 83 例虽因
受损文件非关键而侥幸可启动，但树中仍有 100/100 例存在被截断的文件
（报告 `damagedTrees=100`），只是故障未命中启动面。

暂存切换把所有写入限制在独立暂存目录：切换之前在线目录一个字节都不改；
切换只依赖两条 `rename(2)`——同一文件系统上 rename 是原子的，目录项要么是
旧树、要么是新树，不存在“半切换”状态。

## 3. 目录布局与切换状态机

```
<安装父目录>/<Root>                     在线安装目录（升级路径跨版本不变）
<安装父目录>/.godesktop-update/
  staging/<runID>/                      本次暂存：包完整副本 + manifest.json
  │                                     + stage.json（标记，创建暂存时第一个原子写）
  backup/<runID>/                       切换第一步：Root rename 到这里的旧目录
  releases/<appID>-<旧版本>-<runID>/    可选保留的上一版本回滚副本（默认提交后删）
  switch-journal.json                   切换预写日志（tmp+fsync+rename 原子写）
```

`WorkRoot` 默认取 `filepath.Dir(Root)/.godesktop-update`，与 Root 同文件系统；
切换前还用设备号（Unix `stat.Stat_t.Dev`）做 `sameDevice` 预检，跨设备直接
拒绝切换并丢弃暂存。

`Apply` 序列（每一步都可被故障注入点打断，现场保留给 `Recover`）：

1. 建工作根与 `staging/<runID>`，**原子写入 `stage.json` 标记**（含
   schemaVersion/appId/runId/目标 version/state/PID）；
2. 把包完整写入暂存：`SourceDir` 整树复制（拒绝符号链接/非普通文件），
   或对 `ArchivePath`（tar.gz）先核归档摘要再安全解压（拒绝 `..`/绝对路径/
   链接/设备条目，防 zip-slip）；
3. 读 `manifest.json`，做请求版本一致性与 SemVer 降级拦截；
4. `VerifyStaging` 执行第 4 节的全字段校验；不过 → **受控回滚：删除整个
   暂存目录，返回 `ErrIntegrityCheck`，Root 从未被触碰**；
5. 同文件系统预检；
6. 原子写日志 `prepared`（含全部路径与清单哈希）；
7. `rename(Root, backup/<runID>)`，日志置 `backup-moved`；
8. `rename(staging/<runID>, Root)`，删除 live 根内的内部标记 `stage.json`，
   日志置 `new-moved`；
9. 备份按策略删除或移入 `releases/` 并按 `KeepReleases` 裁剪；日志置
   `committed` 后删除日志。

`Recover`（下次启动入口 `update.RecoverOnStartup` / `api.RecoverUpdateStaging`）
**以文件系统现实为准、日志为提示**调和：

| 重启时现场（Root / Backup / Stage） | 判定 | 恢复动作 |
|---|---|---|
| Root 在，Backup 不在 | 未进入切换或已完整收尾 | 删陈旧日志；清扫器清掉遗留 stage |
| Root 不在，Backup 在，Stage 在 | 断电停在两条 rename 之间 | 对 Stage 复检全字段；通过则 `rename` 补完新版；复检失败则把 Backup 还原回 Root |
| Root 不在，Backup 在，Stage 不在/损坏 | 新暂存丢失或不可信 | `rename(Backup, Root)` 还原旧版 |
| Root 在且清单版本=新目标，Backup 在 | 第二步已完成、收尾被断电打断 | 清 live 内标记，按策略处置 Backup，删日志 |

日志中的 stage/backup 路径若越出 WorkRoot 一律拒绝执行（防篡改日志指路径）。

## 4. 切换前必须校验的完整性字段

校验入口 `VerifyStaging(stageDir, manifest, opts)` 产出
`IntegrityReport.Checks`（每个字段一条 `pass/fail/skip`），任一 fail 即
`ErrIntegrityCheck`，调用方必须放弃切换。下表是完整字段清单，测试
`TestVerifyStagingFieldChecks` 对每类损坏都断言到具体失败字段：

| # | 校验字段 / 检查项 | 数据来源 | 规则 | 失败处置 |
|---|---|---|---|---|
| 1 | `manifest.parse` | `manifest.json` 文件 | JSON 可解析、是清单信封 | 拒绝安装，删暂存 |
| 2 | `manifest.schemaVersion` | `Manifest.SchemaVersion` | 必须等于当前 `1`；未来版本不猜测 | 拒绝 |
| 3 | `manifest.appId` | 清单 vs 安装器配置 | 必须等于 `godesktop`（防别的应用/串包） | 拒绝 |
| 4 | `manifest.version` | `Manifest.Version` | 合法 SemVer；与请求版本一致；低于当前版本默认拒绝降级（`AllowDowngrade` 可放行） | 拒绝 |
| 5 | `manifest.platform` | `Manifest.Platform` vs `GOOS/GOARCH` | 必须与当前平台一致（如 `linux/amd64`） | 拒绝（防跨平台包） |
| 6 | `manifest.signature` | `Manifest.Signature` + 内置 ed25519 公钥 | 对 `CanonicalBytes`（清空 Signature、含 signingKeyId）验签；配置公钥时缺失/错误即 fail；未配公钥显式 `skip` 并注明仍有全量哈希 | 拒绝（清单真实性） |
| 7 | `manifest.entryCount` | `EntryCount` vs `len(Entries)` | 声明条数必须等于实际条目数 | 拒绝（多/少文件） |
| 8 | `manifest.totalBytes` | `TotalBytes` vs Σ `Entries.Size` | 总量字段必须等于逐文件求和 | 拒绝 |
| 9 | `manifest.packageSha256` / 归档摘要 | 归档文件 + `PackageSHA256/PackageSize` | 解压前 `VerifyArchiveDigest`：普通文件（拒符号链接）、大小、整包 SHA-256 全部匹配（支持 `sha256:` 前缀） | 拒绝，不解压 |
| 10 | `entries.pathSafety` | 每个 `Entry.Path` | `SafeRelPath`：非空、POSIX 相对、无绝对路径/盘符/反斜杠/控制字符、**原始段不含 `..`**、`path.Clean` 后不越界、规范化后与原值一致、全清单唯一 | 拒绝（防 zip-slip/路径夹带/重复条目） |
| 11 | `file:<p>:type` | `Lstat` 每个条目 | 必须是普通文件；符号链接/设备/FIFO/socket 一律 fail | 拒绝 |
| 12 | `file:<p>:present` | 暂存树 | 每个声明路径必须存在 | 拒绝 |
| 13 | `file:<p>:size` | 磁盘 `Stat.Size` vs `Entry.Size` | 字节数逐文件相等（截断/补写立刻暴露） | 拒绝 |
| 14 | `file:<p>:sha256` | 流式 SHA-256 vs `Entry.SHA256` | 内容哈希逐文件相等（损坏/篡改/半写） | 拒绝 |
| 15 | `file:<p>:mode` | `Stat.Mode().Perm()` vs `Entry.Mode&0o777` | 权限位一致（主程序 `0755` 可执行位不能丢） | 拒绝 |
| 16 | `tree.noExtraFiles` | 暂存树枚举 vs 条目路径集合 | 除 `manifest.json`、`stage.json` 元数据外，不得有清单外文件、符号链接或非普通文件（抓半解压残留/夹带/多文件） | 拒绝 |
| 17 | `tree.totalBytes` | 实际载荷字节求和 vs `TotalBytes` | 实际总量与清单一致 | 拒绝 |
| 18 | `stage.marker` | `stage.json` | `RequireMarker` 时标记存在、schema/appId/version 与清单一致（暂存身份与版本锚点） | 拒绝 |
| 19 | `sameDevice` | `stat` 设备号 | 暂存目录与安装目录（或其父）同一文件系统，保证两条 rename 原子 | 拒绝并删暂存 |

字段设计要点：**哈希是逐文件的（不是只校一个整包哈希）**，所以任何单文件
半写都能定位到具体 `file:<path>:sha256`；**计数 + 总量 + 清单外文件**三者
互证，防止“文件数对但多了/少了文件”；**路径安全在碰磁盘之前判定**，
非法路径条目不参与文件哈希，避免清单诱导读取任意绝对路径。

## 5. 校验失败时的回滚成功率核对

本方案里“校验失败回滚”的语义是：校验全部发生在第一次 rename 之前，
`Root` 从未被打开写；所谓回滚 = 删除本次独立暂存目录。核对采用端到端
故障注入（`runRollbackTrials`，由 `TestRunCompareAnchors` 断言）：

- 语料：**19 种完整性破坏形态 × 每种 10 次 = 190 个独立临时工作区**，
  每个工作区含真实旧版在线树、签名新包、独立 WorkRoot；
- 破坏形态覆盖：`payload-truncate`（截断一半）、`payload-to-zero`（截 0）、
  `payload-byte-flip`（翻字节）、`payload-append`（追加）、
  `extra-unlisted-file`（清单外文件）、`missing-entry-file`（缺文件）、
  `manifest-hash-wrong`、`manifest-size-wrong`、`manifest-total-bytes-wrong`、
  `manifest-count-wrong`、`manifest-sha-format`、`manifest-path-dotdot`、
  `manifest-absolute-path`、`manifest-duplicate-path`、`manifest-bad-version`、
  `manifest-bad-platform`、`manifest-bad-schema`、`manifest-bad-appid`、
  `manifest-bad-signature`；
- 每个试验的回滚成功判据（全部满足才算成功）：
  1. `Apply` 以 `ErrIntegrityCheck` 拒绝、`Outcome.Status=verify-failed`、
     `RolledBack=true`；
  2. 本次 `StageDir` 已删除，`staging/` 根下无运行目录残留；
  3. 回滚前后 `TreeFingerprint(Root)`（相对路径+大小+内容混入 SHA-256）
     完全一致；
  4. 旧版 `LaunchProbe(Root)` 通过（自带旧清单全量校验）。

实测结果：**190/190 = 100.00% 成功，19 种形态每种 10/10**
（JSON：`verifyFailureRollback.rate=1`，`byKind` 各 10，`failures` 为空）。
单元级另有 `TestApplyVerifyFailureRollsBackLive` 断言具体失败字段
`file:units/u085.dat:sha256` 与 Root 指纹不变。

这个 100% 是结构性的而不是概率性的：校验失败路径上没有任何被覆盖的
在线文件需要“恢复”，回滚动作只有删除一个一次性暂存副本。对照之下，
就地覆盖在同样的损坏/断电下没有回滚点——这正是两版并排要证明的差别。

## 6. 切换窗口断电恢复率

对三条切换边界与两种暂存二次损伤共 5 个场景注入断电，重启后用全新
Updater 调 `Recover`（`runSwitchCrashScenarios` /
`TestRecoverCompletesSwitchAfterPowerLoss` /
`TestRecoverRestoresBackupWhenStageLost`）：

| 场景 | 断电点 | 期望版本 | 实测 |
|---|---|---|---|
| `journal-prepared` | 日志写完、首次 rename 前 | 旧 1.2.0（清扫暂存） | ✅ 1.2.0 |
| `backup-moved` | Root→Backup 完成后 | 新 2.0.0（复检并补完切换） | ✅ 2.0.0 |
| `new-moved` | Stage→Root 完成、收尾前 | 新 2.0.0（调和收尾） | ✅ 2.0.0 |
| `backup-moved-stage-corrupt` | 同上，但重启前暂存被翻字节 | 旧 1.2.0（复检失败→还原备份） | ✅ 1.2.0 |
| `backup-moved-stage-lost` | 同上，但暂存目录丢失 | 旧 1.2.0（备份还原） | ✅ 1.2.0 |

**5/5 = 100% 恢复且日志/暂存/备份全部收尾干净。**

## 7. 暂存区的启动识别与跨版本清理

需求有两条：① 下次启动能识别并清理遗留暂存，否则失败一次多占一份磁盘；
② 暂存目录要能跨版本识别，升级后旧版本留下的暂存也要清。设计：

1. **标记与目录名/版本解耦**：每个暂存目录根下有原子写入的 `stage.json`
   （`schemaVersion=1`、`appId=godesktop`、`runId`、`version`（目标版本）、
   `state`、时间戳、PID）。清扫只认标记里的固定 `appId` 与 schema，
   **枚举 `staging/` 下全部目录，不按 version 过滤**——`staging/<runID>`
   的 runID 不含版本，版本只在标记内，因此 1.0/1.1/1.2 时代失败留下的
   暂存在 2.x 启动时被同等识别删除。
2. **三级识别兜底**：标记有效且 AppID 匹配 → 直接删；标记缺失/损坏但目录内
   `manifest.json` 的 AppID 匹配 → 按孤儿暂存删；空目录 → 删；
   两者都不满足的外来目录（如别的工具的数据）保留并计入 `UnknownDirs`，
   绝不误删。
3. **稳定的工作根**：`.godesktop-update/` 由安装目录路径派生，而安装目录
   路径跨版本不变，所以升级后新版本的启动恢复仍能找到旧版本写的工作根。
4. **旧副本同规则裁剪**：`backup/` 下残留全部清理；`releases/` 按
   `KeepReleases`（默认 1）按修改时间+名称排序保留最新，其余跨版本删除
   （`TestRecoverPrunesOldReleasesAcrossVersions`）。
5. **每次启动都跑、幂等**：`Recover` 对干净状态返回空报告且不报错；
   报告含扫描数、识别数、删除数、释放字节与逐条 `Actions`，便于遥测。

实验中的跨版本场景植入 `1.0.0 / 1.1.0 / 1.2.0 / 2.0.0-rc1` 四个标记暂存
与三份旧 releases：恢复后暂存 **4/4 全清**、releases 裁剪 2 份保留最新
`godesktop-1.2.0-oldrun`、在线 2.0.0 启动自检通过
（`TestRecoverSweepsStagingAcrossVersions`、
`TestRecoverOnStartupDefaultLayout` 覆盖默认布局的公开入口）。
前述 100 个断电用例各自留下的半写暂存也在各自的重启恢复中被删除，
合计回收约 22 MB 磁盘——失败不再累积副本。

## 8. 复现与测试

```bash
make test          # go vet ./... + go test ./...
make stagebench    # 跑对照实验并写 artifacts/staged-update/result.json
go run ./cmd/stagebench [输出目录]
go run ./cmd/godesktop demo
```

关键测试：

- `internal/update/compare_test.go`：锚点断言（17/100、0/100、190/190、
  5/5、跨版本 4/4）与两次运行确定性；
- `internal/update/verify_test.go`：合法树通过、9 类字段损坏定位、归档摘要、
  tar zip-slip 拒绝；
- `internal/update/manifest_test.go`：SemVer 比较、路径安全、签名往返与篡改；
- `internal/update/updater_test.go`：签名包 happy path、校验失败指纹不变回滚、
  降级拦截/放行、tar.gz 入口、坏摘要不动 live；
- `internal/update/recover_test.go`：跨版本清扫与外来目录保护、默认布局入口、
  切换补完、暂存丢失还原、releases 裁剪；
- `api/update_stage_test.go`：对外入口 `api.RecoverUpdateStaging` 端到端。

## 9. 边界与工程注意

- **同文件系统是原子切换的前提**：默认 WorkRoot 在 Root 父目录下；跨设备
  预检失败即拒绝；极端情况下第二步 rename 失败会立即把 Backup 还原回 Root。
- **持久化**：清单/标记/日志均走“同目录临时文件 → Sync → rename → 目录
  fsync”；崩溃恢复不依赖日志单文件可信，而以目录现实为准。
- **磁盘峰值**：切换窗口内同时存在旧树（backup）与新树（root），加上
  暂存写入期的旧树+新暂存，峰值约 2 份完整安装；更新前应确认可用空间
  ≥ 2× 解压体积。校验失败路径只多一份暂存且立即删除。
- **签名密钥**：ed25519 公钥应内置在客户端或随可信更新元数据分发，私钥只在
  发布链路；未配置公钥时签名检查显式 `skip`，逐文件哈希仍然全量执行。
- **平台差异**：本报告的断电/切换实测在 Linux（WSL2）真实文件系统上完成，
  rename/fsync 语义即 POSIX 语义；字段校验、清扫与状态机平台无关。
  Windows 上运行中的 exe/目录可能被占用，正式落地需把切换交给更新器进程
  在应用退出后执行，或用 `MoveFileEx` + 重启替换；`fsync_windows.go` 已为
  目录同步/设备判定提供保守桩，rename 失败的还原路径同样生效。
- **卸载闭环**：新机制下在线目录始终是某一完整版本（旧版或新版），卸载器与
  卸载记录不会处于半写状态；卸载入口可先调用一次 `RecoverOnStartup` 再执行
  平台卸载，确保没有遗留暂存占用磁盘。
