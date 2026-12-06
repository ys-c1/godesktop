# 插件大载荷分片：阈值区间推导与两端点核对

日期：2026-12-07　模块：`internal/transfer`　核对命令：`go run ./cmd/chunkcheck`（输出存于 `artifacts/chunk-check-output.txt`）

## 1. 结论：阈值该划在什么范围

题设场景：插件单次上传 **S = 10 MiB**；旧通道整包读入，接收进程峰值 **P_all ≈ 1 GiB**；整包版与分片版并排实测内存峰值相差 **20 倍**（分片参考峰值 P_ref ≈ 51.2 MiB）。

分片阈值 `C`（每片净荷字节数）必须同时满足两条约束：

- **内存上界（硬证明）**：一次收片引入的内存增量必须小于接收端单次可承受增量 `M`，即 `C < M`；计入本实现“入站帧缓冲 + 入重组表拷贝”两份片大小级共存缓冲（系数 `a=2`）与 48 B 帧头后，工程条件为 `a·C + H ≤ M`。
- **效率下界**：逐片请求-往返次数 `N = ceil(S/C)` 不得超过往返预算 `R_max`；帧头开销占比不得超过 `η`。

取标准预算 `M = 4 MiB`、`R_max = 160`、`η = 2%`、`a = 2`、`H = 48 B`，推导得到：

```
C_from_RTT    = ceil(S / R_max)      = ceil(10485760 / 160)      = 65536 B = 64 KiB
C_from_header = ceil(H(1-η)/η)       = ceil(48 × 49)             = 2352 B  ≈ 2.3 KiB
CLower        = max(两者)             = 64 KiB
C_hard_upper  = M                     = 4 MiB（严格 C < M）
C_eng_upper   = floor((M-H)/a)        = 2097128 B ≈ 2048 KiB
```

落到 2 的幂调参网格，**划出的推荐区间为 `C ∈ [64 KiB, 1 MiB]`**，默认值取带内的 **256 KiB**（`transfer.DefaultConfig()`）。区间两端就是本次核对的两个端点：

```
  64KiB ─────────── 128KiB ── 256KiB(默认) ── 512KiB ────── 1MiB │ <4MiB 严格界 C<M
  ▲ 低端：往返最密、单事件增量最小                              ▲ 高端：往返最疏、单事件增量最大
```

预算收紧时上界随 `M` 下移（`chunkcheck` 的扫描实测）：

| 单次增量预算 M | 网格顶端 C_hi | 顶端片数/往返 N | 顶端单事件增量 aC+H |
|---|---|---|---|
| 1 MiB | 256 KiB | 40 | 512.05 KiB |
| 2 MiB | 512 KiB | 20 | 1024.05 KiB |
| **4 MiB（标准）** | **1 MiB** | **10** | **2048.05 KiB** |
| 8 MiB | 2 MiB | 5 | 4096.05 KiB |

这张表直接说明：**区间顶端是被内存约束钉住的，底端是被往返/开销约束钉住的**；`M` 越小，可用区间越窄、往返越多。

## 2. 取范围两端时的差值（已由代码与命令核对）

数值由 `transfer.DeriveRange(transfer.DefaultBudget())` 计算，并有测试 `TestDefaultRangeEndpointNumbers` 逐条断言；`cmd/chunkcheck` 打印同一张表。

| 指标 | 低端 C = 64 KiB | 高端 C = 1 MiB | 两端差值 |
|---|---:|---:|---:|
| 片数 `N = ceil(S/C)` | **160** | **10** | 低端多 **150** 片 |
| 无损逐片往返 `RTT = N`（IPC 一次 Call 一片） | **160** | **10** | **ΔRTT = 150 次**，低端是高端的 **16×** |
| 单事件内存增量 `Δ_event = aC+H` | 131 120 B（128.05 KiB） | 2 097 200 B（2048.05 KiB） | **Δ = 1 966 080 B = 1.875 MiB**，高端约为低端 **16×**（随 C 线性，H 在差值中抵消） |
| 协议侧确定性峰值（记账器 Meter） | 2S = 20.000 MiB | 2S = 20.000 MiB | **0** |
| 核算进程峰值 `B + 2S + o·N`（B=16 MiB 基线，o=256 B/条目） | 37 789 696 B（36.039 MiB） | 37 751 296 B（36.002 MiB） | 低端反而高 **38 400 B = 37.5 KiB**（160−10=150 个 map 条目 × 256 B） |
| 帧头总线上开销 `N·H` | 7 680 B（占总线 0.073%） | 480 B（0.005%） | 7 200 B |

**读法（重要）**：

1. 分片阈值真正线性控制的是**单次收片的内存增量**（端点间差 16×、1.875 MiB）和**往返次数**（端点间差 150 次、16×）。这正是区间两端需要权衡的两个量。
2. 接收端要支持乱序重组，就必须按片号缓存全部已到分片（净荷合计 S），齐片拼接时缓存 S 与输出 S 共存（2S）。因此**进程总峰值在整个带内几乎不随 C 变化**（核算差仅 37.5 KiB）；20× 的整体收益来自“消灭了调用方无上限的整包单事件分配及其管线放大”，而不是来自把重组缓存变小。
3. 与题给标定对照：`P_all / 核算峰值 ≈ 28.4×`（纯结构记账，未计 runtime/分配器余量）；题给并排锚点 `P_all / P_ref = 20×`，其中 `P_ref = 51.2 MiB` 已包含 Go runtime、GC 与分配器保留等真实进程因素。

### 本机真实 RSS 探针（`/proc/self/status` VmHWM，子进程独立测量）

`chunkcheck` 以子进程分别跑基线、旧整包路径复刻、两端点完整分片引擎，多次采样：

| 探针 | VmHWM 范围（多次运行） | 说明 |
|---|---:|---|
| 空进程基线 | ≈ 3.3 MiB | Go runtime |
| 整包路径复刻（10 MiB 缓冲 + string 跨界 + 字节副本，3 份拷贝） | 稳定 ≈ 23.2–23.4 MiB | 只复刻了语言层拷贝；**不含**事故环境中把 10 MB 放大到 1 GiB 的完整宿主管线（序列化/JSON/日志/多段转发/GC 不归还等标定系数 A≈102.4） |
| 分片 C=64 KiB 完整引擎 | 45.4–53.1 MiB | 帧编码/队列拷贝/入表/拼接全流程，分配 churn 与堆保留使 HWM 有波动 |
| 分片 C=1 MiB 完整引擎 | 44.2–44.6 MiB | 分配次数少 11×，更稳定 |

分片完整路径的真实进程高水位（≈45–53 MiB）与题给分片参考峰值 **51.2 MiB** 同量级，独立印证了 20× 标定所对应的内存区间；基准测试（`go test -bench BenchmarkRunLoopback -benchmem`，10 MiB）显示两端点每次传输总分配量相近（64 KiB 端 ≈44.7 MB / 664 次分配；1 MiB 端 ≈42.2 MB / 61 次分配），差异主要在分配次数与帧管理开销，时间均约 7 ms（纯内存链路，不含网络/IPC 延迟）。

## 3. 协议设计（满足全部硬性要求）

### 3.1 帧头把片大小写进协议

定长 **48 字节小端头**，`ChunkSize` 位于偏移 24–27，每个数据帧都携带；接收端首帧据此 `NewReassembler(id, total, chunkSize, totalChunks)` 建立按片号索引的缓存，并逐帧校验头部会话参数一致：

| 偏移 | 字段 | 含义 |
|---|---|---|
| 0–3 | Magic `GCH1` | 魔数 |
| 4 / 5 / 6 / 7 | Version / Type / Flags / 保留 | 类型：1=Data，2=NACK，3=ACK，4=Status 对账；标志：重发、整包完成 |
| 8–15 | TransferID | 一次传输编号（会话隔离） |
| 16–23 | TotalBytes | 整包字节数 S |
| **24–27** | **ChunkSize** | **片大小 C——接收端按它与片号计算偏移、判定末片长度** |
| 28–31 | Index | 片号（0..N-1），缓存键 |
| 32–35 | TotalChunks | N = ceil(S/C) |
| 36–39 | PayloadLen | 载荷长度 |
| 40–43 | CRC32(载荷) | 单片载荷完整性 |
| 44–47 | CRC32(头部 0..43) | 头部完整性（篡改 ChunkSize/Index 会被拦） |

`Decode` 校验魔数、版本、长度自洽、双 CRC；任一失败返回 `ErrBadFrame`/`ErrChecksum`。

### 3.2 乱序重组

`Reassembler` 用 `map[uint32][]byte` 按片号缓存（存入时拷贝归会话所有），支持：

- **乱序到达**：任意顺序 `Add`，按 `Index` 落表；
- **重复片幂等**：同号同内容直接忽略（重发/重复投递安全），同号不同内容报 `ErrHeaderMismatch`；
- **一致性校验**：TransferID/TotalBytes/ChunkSize/TotalChunks 不符、片号越界、片长与 `ChunkLength` 不符均拒绝；
- `Missing()` 升序列出缺片；`Complete()` 判定齐片；`Assemble()` 按 `offset = Index*C` 拷贝进 `make([]byte, S)` 一次拼出整包（末片天然短）。
- `Meter` 精确记账存活字节高水位：缓存 S 与拼包输出 S 共存时记到 **2S**，测试断言为 `2×PayloadBytes`。

### 3.3 缺片请求重发（NACK）

- 批量驱动 `RunLoopback`（内存 `Queue` 链路 + 可注入丢片的 `DropScript`）：首轮按序刷出 N 帧 → 接收端排空收件箱并缓存 → 未齐则回**一个携带全部缺失片号的 NACK** → 发送端 `RetransmitFrames(missing)` 置 `FlagRetransmit` 重发 → 再排空，直到齐片或超过 `MaxRounds`。
- 实测（`chunkcheck` 实测 2）：脚本丢弃 1/4/9 号各一次，**两个端点都在 1 个 NACK 轮内收敛、各重发 3 片**（64 KiB 端累计发送 163=160+3；1 MiB 端 13=10+3）。
- 多轮丢片测试 `TestRunLoopbackMultiRoundNACK`：2 号片连续丢两次 → 2 个 NACK 轮、2 次重发后收敛；持续丢片在 `MaxRounds=2` 后返回 `ErrIncomplete`，不无限重试。

### 3.4 挂到现有 IPC 通道（真实 Router 端到端）

帧字节可直接放进 `ipc.Router` 的 `string` 载荷（Go string 保留任意字节）。`transfer.IPCServer.Handle` 签名与 `ipc.Handler` 同形，注册为 `plugin.chunk` 通道；`transfer.RunOverIPC(router.Call, "plugin.chunk", ...)` 逐片调用：

- 无损有序通道上**每片一次 `Call` = 一次往返**，最后一片的回包带 `FlagComplete`；`api/chunk_test.go` 用真实 `ipc.New` + `Router.Register` 跑 10 MiB，断言两端点 `Calls == 160 / 10`、重组内容逐字节一致、服务端记账峰值 2S。
- 防御性对账：首轮后若未见完成，发送方发 `FrameStatus`，接收端回 NACK 缺片列表或完成 ACK，再走重发收敛（与队列引擎同一套帧与重组器）。

## 4. 代码地图

| 文件 | 职责 |
|---|---|
| `internal/transfer/protocol.go` | 48 B 头、`Frame`、`Encode/Decode`、CRC、NACK/ACK/Status 构造解析、配置校验 |
| `internal/transfer/plan.go` | `Budget/RangePlan` 区间推导、`StatAt` 端点核算、`Verify` 约束复核、`Sensitivity` 预算扫描 |
| `internal/transfer/reassemble.go` | 按片号乱序缓存、缺片列表、拼接、`Meter` 高水位记账 |
| `internal/transfer/sender.go` | `Split`、`Sender`：首发帧与按 NACK 的重发帧 |
| `internal/transfer/engine.go` | `Link/Queue/NewPair`、`DropScript` 丢片注入、`RunLoopback` 批量+NACK 收敛与 `Stats` |
| `internal/transfer/ipc.go` | `IPCServer`（可直接注册 `ipc.Handler`）与 `RunOverIPC` 逐片往返驱动 |
| `internal/transfer/transfer_test.go` | 协议/CRC/乱序/重复/NACK 单轮多轮/超轮/区间数值/敏感性/IPC 假通道/基准 |
| `api/chunk_test.go` | 真实 `internal/ipc.Router` 端到端 10 MiB 两端点核对 |
| `cmd/chunkcheck/main.go` | 可运行核对器：区间表、端点差值、预算扫描、无损/丢片/乱序实测、RSS 子探针 |
| `artifacts/chunk-check-output.txt` | 最近一次 `go run ./cmd/chunkcheck` 完整输出 |

## 5. 复现与验证

```bash
make test                 # go vet ./... + go test ./...（全部通过；新增 16 个测试函数 + 2 个基准）
go test -race -count=1 ./internal/transfer/ ./api/   # 竞态检测通过
go run ./cmd/chunkcheck   # 打印本文第 1、2、3 节的全部核对数字并跑实测
go test ./internal/transfer/ -run='^$' -bench=BenchmarkRunLoopback -benchmem
```

当前结果：`make test` 全绿；`chunkcheck` 末尾输出 `CHECK_OK`；区间 `Verify()` 通过，端点数值与 `TestDefaultRangeEndpointNumbers` 的硬断言一致。

## 6. 落地建议

1. **默认片大小 256 KiB**（带内），并把 `ChunkSize`/`MaxRounds` 收进 `api.Options` 作为唯一可调入口；通道注册时设置单帧上限（建议与区间高端同源：任何 `ChunkSize > 1 MiB` 的请求直接 `ErrBadOption`，从协议层杜绝调用方再决定大小）。
2. 预算 `M`、`R_max` 应按目标机实测 RSS 与 IPC 延迟标定；本报告的 `M=4 MiB/R_max=160` 是与题给 10 MiB/1 GiB/20× 锚点自洽的工程取值，`Sensitivity` 表给出了随预算移动的区间。
3. 当前 NACK 是“首轮全量刷出 + 整表缺失请求”的选择性重传，已满足乱序与缺片重发；若未来链路延迟高，可加滑动窗口与位图 ACK、把逐片 `Call` 换成批量帧复用，届时往返模型从 `N` 变为 `ceil(N/window)+NACK 轮`，`plan.go` 的 `LosslessRTT` 口径需同步扩展。
4. 拼接完成后再把完整 payload 交给业务处理器（如 dropzone 文件判定）；消费点持有 S 是必要的，但通道接收路径的单事件峰值已被 C 封顶。会话需在 `Release(id)`/超时后清理，避免传输会话泄漏。
