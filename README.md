# godesktop

桌面端骨架：窗口栈与布局恢复、IPC 请求响应配对、托盘菜单规则、生命周期与单实例、灰度更新。

- `internal/window/` Z 序、夹屏、快照恢复
- `internal/ipc/` 通道注册、同步调用超时、异步配对
- `internal/tray/` 启用规则与勾选状态
- `internal/lifecycle/` 单实例锁、退出排空、状态保留
- `internal/update/` 按用户哈希放量、失败率回滚
- `internal/pathdecode/` 路径字节解码的唯一实现（系统编码无损解码，失败保留原字节）
- `internal/dropzone/` 拖放入口（`ParseRaw`）与 `internal/openmenu/` 打开菜单入口共用上面的解码
- `cmd/pathaudit/` 编码处理点核对（产出 `artifacts/encoding_audit.md` / `.json`）
- `cmd/godesktop/` 命令行演示

```
make test
make audit
go run ./cmd/godesktop demo
```

## 路径编码约定

- 入口拿到的是平台原始字节：Linux/macOS 是 UTF-8，Windows ANSI 入口（`WM_DROPFILES`、旧式菜单命令）按当前代码页出字节。
- 字节→文本只在 `internal/pathdecode` 一处发生；拖拽与打开菜单入口只做适配调用，进程内不保留第二份解码。
- 解码优先用系统默认编码（`pathdecode.SetDefaultCodePage`），要求可逆且无替换字符；解不出来时保留原始字节，**不**逐字节写成 `?`。
- 核对数据见 `artifacts/encoding_audit.md`：旧解码在 40% 非 ASCII 路径上全部乱码、纯 ASCII 路径恒为 0；改动后两处入口的乱码占比均为 0。

