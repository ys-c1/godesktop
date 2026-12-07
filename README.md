# godesktop

桌面端骨架：窗口栈与布局恢复、IPC 请求响应配对、托盘菜单规则、生命周期与单实例、灰度更新；
以及拖放判定与屏幕阅读器无障碍（标签/焦点顺序、表格表头关联与朗读核对）。

- `internal/window/` Z 序、夹屏、快照恢复
- `internal/ipc/` 通道注册、同步调用超时、异步配对
- `internal/tray/` 启用规则与勾选状态
- `internal/lifecycle/` 单实例锁、退出排空、状态保留
- `internal/update/` 按用户哈希放量、失败率回滚
- `internal/dropzone/` 扩展名+文件头双判定、悬停节流、目录深度
- `internal/accessibility/` 可读名称缺失/重名、焦点顺序、自绘焦点框判定
- `internal/table/` 表格读屏语义：表头-单元格关联与必关联集合、行列播报契约、
  跨页重复表头、按列跳转导航、键盘/焦点/朗读一致性，以及 48% 锚点的两版核对台
- `cmd/godesktop/` 命令行演示（含表格无障碍端到端片段）
- `cmd/tablesim/` 表格两版对照核对台（`go run ./cmd/tablesim`）

```
make test
go run ./cmd/godesktop demo
go run ./cmd/tablesim
go run ./cmd/tablesim -out artifacts/table-audit
```

表格无障碍的结论、必关联单元格集合（标准样例 60 个数据格）与核对数字
（不关联 780/1625 = 48.0%，全量关联后 0 次）见
[`docs/table-accessibility.md`](docs/table-accessibility.md) 与
[`artifacts/table-audit/REPORT.md`](artifacts/table-audit/REPORT.md)。
