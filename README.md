# godesktop

桌面端骨架：窗口栈与布局恢复、IPC 请求响应配对、托盘菜单规则、生命周期与单实例、灰度更新。

- `internal/window/` Z 序、夹屏、快照恢复、**多屏显示器归属、全屏往返状态集合、同屏还原、独立任务栏遮挡判定、两版对比基准**
- `internal/ipc/` 通道注册、同步调用超时、异步配对
- `internal/tray/` 启用规则与勾选状态
- `internal/lifecycle/` 单实例锁、退出排空、状态保留（含显示器拓扑与全屏记录）
- `internal/update/` 按用户哈希放量、失败率回滚
- `internal/accessibility/`、`internal/dropzone/` 无障碍与拖放
- `cmd/godesktop/` 命令行演示（`demo` 常规演示、`fsdemo` 全屏恢复事故重演）
- `cmd/winbench/` 全屏恢复 A/B 对比与状态缺失消融，输出 `artifacts/window-restore-stats.json` 与 `window-restore-cases.csv`

```
make test
go run ./cmd/godesktop demo
make fsdemo      # 全屏 -> 切换键回来：旧版甩屏 vs 修复版同屏还原
make bench       # 100 例规范语料：无编号版位置错误 28%，完整版 0%；任务栏遮挡独立计数
```

## 全屏恢复的状态集合（本次修复要点）

事故链路：全屏前只保存了窗口矩形 `Rect`，没保存显示器稳定编号；退出全屏时
按“恢复那一刻的当前屏”做单屏夹取，矩形坐标失去所属坐标系，窗口被甩到副屏，
夹取结果还可能压住任务栏带。

进入全屏前必须为每个窗口保存（`window.Placement` + `window.FullscreenRecord`）：

1. `WindowID`：窗口标识；
2. `MonitorID`：**全屏前窗口归属显示器的稳定编号**（平台 display id / EDID 派生，
   不是“第几块屏”的易变序号）——旧版缺失的关键字段；
3. `Bounds`：全屏前矩形（虚拟桌面坐标）；
4. `WinState`：全屏前布局状态（normal/maximized）；
5. `Z` / `Focused`：全屏前 Z 序与焦点，供切换键往返后恢复层级；
6. `MonitorBounds` / `MonitorWorkArea`：保存时刻所属屏的整屏与工作区几何；
7. `LayoutFingerprint`：当时多屏拓扑指纹，用于识别改分辨率/热插拔；
8. `FullscreenMonitor` + `FullscreenBounds` + `Mode`：**全屏实际落在第几块屏**、
   施加的全屏矩形与模式（exclusive 铺 `Bounds` 盖任务栏；borderless 铺 `WorkArea`）。

会话级还要保存 `[]model.Monitor` 拓扑（ID/Bounds/WorkArea/Taskbar/Primary），
随 `lifecycle.State` 一起落盘。

还原规则：按 `Before.MonitorID` 在当前拓扑中找**同一块屏**；屏在则把原矩形
还原到该屏工作区（矩形仍合法就逐值还原，越界才夹取并标记）；编号屏已消失时
走显式回退（主屏优先、否则几何中心最近屏）并标记 `FellBack`，这是唯一允许的
跨屏移动。任务栏遮挡由独立入口 `window.TaskbarOcclusion(r, monitor)` 判定
（判据：矩形与 `Monitor.Taskbar` 保留带有面积交），在还原出最终矩形后单独调用、
单独计数，不与归属/矩形判据混用。

核对结果与证明见 `artifacts/fullscreen-restore-report.md`。
