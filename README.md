# godesktop

桌面端骨架：窗口栈与布局恢复、IPC 请求响应配对、托盘菜单规则、生命周期与单实例、灰度更新、拖放判定与无障碍。

- `internal/window/` Z 序、夹屏、快照恢复
- `internal/ipc/` 通道注册、同步调用超时、异步配对（进程内）
- `internal/handoff/` **跨进程单实例转交**：flock 锁选举 + Unix socket 请求/回执 + 超时退出 + 启动参数契约
- `internal/tray/` 启用规则与勾选状态
- `internal/lifecycle/` 单实例、退出排空、状态保留
- `internal/update/` 按用户哈希放量、失败率回滚
- `internal/dropzone/` 投放扩展名/文件头双判定、悬停节流、目录深度
- `internal/accessibility/` 可读名称缺失、重复、焦点顺序
- `cmd/godesktop/` 命令行入口（demo / serve / 带参启动即主实例或转交）
- `cmd/handoffstats/` 20 条启动记录逐条统计（带/不带转交，60% 口径）
- `cmd/channelproof/` 共享文件 vs socket 并发对照实验

```
make test          # go vet + go test ./...
make stats         # 生成 artifacts/handoff-stats.md / .json
make proof         # 生成 artifacts/channel-proof.md / .json
make e2e           # 真实双进程端到端验证（42 条检查全部 PASS）
go run ./cmd/godesktop demo
```

## 单实例与命令行转交

第二次启动带文件参数、主实例已开着时，旧行为只有进程内计数的“锁”拒绝启动，
参数既不序列化也没有通道，第二个进程静默退出，用户以为文件已打开。

现在的流程（`cmd/godesktop/main.go` + `internal/handoff`）：

1. 每个启动先解析全局开关（`--json`、`--handoff-timeout-ms`）与本地子命令
   （`demo`/`version`/`help`），本地命令不经过单实例。
2. 尝试 `flock(~/.cache/godesktop/singleton.lock)` 并绑定
   `~/.cache/godesktop/handoff.sock`（`GODESKTOP_HOME` 可覆盖）：
   - 成功 → 本进程是**主实例**：启动转交服务；若本次自带参数则直接派发打开；
   - 锁被占用 → 本进程是**第二实例**：把 `handoff.Request` 经 socket 发出，
     同步等待 `Receipt`。
3. 主实例对每条连接独立处理并回执：逐条文件/目录/URI 的
   `opened / rejected / missing / error`、承载窗口 ID、整体 `ok`、请求 ID
   幂等缓存；handler panic 也会变成回执而不是断连。
4. 第二实例按结果退出：`0` 已送达并处理（业务级拒绝在回执明细中可见）；
   `3` 通道失败或回执 `ok=false`；`4` 等待回执超时（主实例卡住），
   stderr 打印请求 ID 与未送达参数。默认超时 2500ms，可用
   `--handoff-timeout-ms` 或 `GODESKTOP_HANDOFF_TIMEOUT_MS` 调整。

### 转交必须携带的参数集合（契约）

| 字段 | 含义 | 缺失后失效的打开方式（可执行证明） |
|---|---|---|
| `ID` | 请求关联 / 超时重试幂等键 | 同 ID 重试被服务端去重为一次派发（`TestServerIdempotentDedupeByID`） |
| `CWD` | 第二实例工作目录 | 终端相对路径 `report.pdf` 被解析到主实例目录而 missing（`TestWitnessCWDRequired`） |
| `Action` | `open` / `new-window` / `activate` | `--new-window` 退化为复用 main 窗口；`--activate` 无法置顶（`TestWitnessActionRequired`） |
| `Paths` | 位置参数中的文件/目录（原样保留） | 文件关联双击、命令行带文件无目标可开（`TestWitnessPathsRequired`） |
| `URIs` | `godesktop://` 深链 | 深链被当普通路径 stat 失败（`TestWitnessURIsRequired`） |
| `Argv` | 完整原始命令行（顺序、`--`、未知标志保真） | 未来标志/特殊文件名无法保真（`TestParseArgsClassification`） |

统计与对照证据见 `artifacts/handoff-report.md`、`artifacts/handoff-stats.md`、
`artifacts/channel-proof.md`、`artifacts/e2e-handoff.log` 与
`artifacts/manual-repro.txt`。
