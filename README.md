# godesktop

桌面端骨架：窗口栈与布局恢复、IPC 请求响应配对、托盘菜单规则、生命周期与单实例、灰度更新；
以及文件投放（扩展名/文件头双判定、悬停节流、目录深度）、无障碍标签检查，
和**托盘图标投放目标注册**（与主窗口共用同一套规则与管线、图标变色反馈、多选整批处理）。

- `internal/window/` Z 序、夹屏、快照恢复
- `internal/ipc/` 通道注册、同步调用超时、异步配对
- `internal/tray/` 菜单启用规则与勾选状态；`drop.go` 托盘投放目标注册、图标变色反馈、注册端口
- `internal/dropzone/` 投放判定（扩展名白名单、文件头魔数、目录深度、悬停状态机）；`rules.go` 主窗口/托盘共用规则与管线
- `internal/accessibility/` 屏幕阅读器标签与焦点顺序
- `internal/lifecycle/` 单实例锁、退出排空、状态保留
- `internal/update/` 按用户哈希放量、失败率回滚
- `cmd/godesktop/` 命令行演示
- `cmd/traydropcheck/` 托盘投放两版并排核对（注册清单、无响应/误投放计数）

```
make test
go run ./cmd/godesktop demo
go run ./cmd/traydropcheck            # 文本核对报告
go run ./cmd/traydropcheck --json     # 结构化统计
```

托盘投放核对结论（固定配对语料 20 个事件：主窗口 10 + 托盘 10）：

| 版本 | 托盘注册 | 规则对齐 | 无响应 | 误投放 |
|---|---|---|---:|---:|
| 不注册（修复前现状） | 否 | — | **10 次（50%）** | 0 |
| 注册且与主窗口同规则同管线（本修复） | 是 | 指纹一致 | **0 次** | **0 个文件 / 0 事件** |
| 注册但规则分叉（反面对照） | 是 | 指纹分叉 | 0 次 | 12 个文件 / 7 事件 |

详见 `docs/tray-drop-target.md` 与 `artifacts/tray-drop-analysis.md`；
原始输出 `artifacts/tray-drop-check-output.txt`、结构化数据 `artifacts/tray-drop-stats.json`。
