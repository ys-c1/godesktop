# godesktop

桌面端骨架：窗口栈与布局恢复、IPC 请求响应配对、托盘菜单规则、生命周期与单实例、灰度更新。

- `internal/window/` Z 序、夹屏、快照恢复；窗口标题入库前自动剥离路径（截图分享防泄漏）
- `internal/ipc/` 通道注册、同步调用超时、异步配对
- `internal/tray/` 启用规则与勾选状态
- `internal/lifecycle/` 单实例锁、退出排空、状态保留
- `internal/update/` 按用户哈希放量、失败率回滚
- `internal/dropzone/` 拖放扩展名/文件头双判定、悬停节流、目录深度限制
- `internal/accessibility/` 屏幕阅读器标签与焦点顺序
- `internal/redact/` 客户端脱敏原语：用户路径/用户名/邮箱/密钥/IP、窗口标题去路径、泄漏检测
- `internal/crashreport/` 崩溃转储结构化脱敏、100 项字段台账（41 项敏感=41.0%）、
  栈帧/模块版本保留度核对、源码坐标磁盘验证、上传前预览闸门与证据生成
- `cmd/godesktop/` 命令行演示与脱敏证据工具

```
make test
go run ./cmd/godesktop demo

# 生成脱敏两版、字段台账、审计与报告到 artifacts/crash-redaction/
go run ./cmd/godesktop crash-evidence artifacts/crash-redaction

# 上传前对任意原始转储做本地预览（预览失败非零退出，不写出脱敏版之外的内容）
go run ./cmd/godesktop redact-preview <raw.json> [redacted.json]
```

脱敏证据（不脱敏版/脱敏版摊开、41% 字段占比、定位精度核对、预览清单、标题对照）见
`artifacts/crash-redaction/REPORT.md`；其中数字均由 `internal/crashreport` 代码重算，
并由 `go test ./internal/crashreport/` 锁定 `100 项台账 / 41 项敏感`。
