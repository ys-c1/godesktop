# godesktop

桌面端骨架：窗口栈与布局恢复、IPC 请求响应配对、托盘菜单规则、生命周期与单实例、灰度更新。

- `internal/window/` Z 序、夹屏、快照恢复
- `internal/ipc/` 通道注册、同步调用超时、异步配对
- `internal/tray/` 启用规则与勾选状态
- `internal/lifecycle/` 单实例锁、退出排空、状态保留
- `internal/update/` 按用户哈希放量、失败率回滚
- `internal/installer/` 动态库占用判定、只读映射热替换、读写占用延后重启续装
- `cmd/godesktop/` 命令行演示

```
make test
go run ./cmd/godesktop demo
```

## 安装期文件占用处置

替换正在使用的动态库时，读写占用会让替换失败并整单回滚（实测失败占比约两成）。
`internal/installer/` 按占用形态分流：

| 占用形态 | 判定来源（Linux /proc） | 处置 |
| --- | --- | --- |
| 空闲 | 无持有者 | rename 直接替换 |
| 只读打开 | fd flags 为 O_RDONLY | rename 热替换，旧句柄指向旧 inode |
| 只读映射 | maps 行权限 `r--`（已加载的 .so） | rename 热替换，零重启 |
| 读写占用 | 可写 fd 或 `rw-` 映射 | 提示关进程，仍占用则延后重启续装 |

关键约束：

- `MustDefer` 圈定的延后集合只含读写占用文件；只读映射不进集合，当场热替换。
- 安装分两阶段：先探测分类、提示关闭、延后清单落盘，再动刀热替换，
  因此不会出现替换到一半失败回滚。
- 延后清单（`Pending` JSON）同目录临时文件 + rename 原子写，重启后
  `ApplyPending` 据清单续装，全部完成即删除；顽固占用则重写清单等下一次重启。
- 替换前经 `Notifier` 提示用户关闭相关进程，用户关闭后复测，能不重启就不重启。
- Windows 生产实现应对接 Restart Manager 与 `MoveFileEx(MOVEFILE_DELAY_UNTIL_REBOOT)`，
  JSON 清单作为应用层兜底；`ProcProbe` 在非 Linux 平台直接报错，调用方退回全延后的保守策略。

`go run ./cmd/godesktop demo` 末尾的双版演练（同批 2000 单、20% 占用率）可核对：
不检测版成功率约 80%、零重启；检测+延后版成功率 100%，差值约 20 个百分点，
代价是每单延后触发一次重启；只读映射场景两版重启差为 0。
