# godesktop

桌面端骨架：窗口栈与布局恢复、IPC 请求响应配对、托盘菜单规则、生命周期与单实例、灰度更新。

- `internal/window/` Z 序、夹屏、快照恢复
- `internal/ipc/` 通道注册、同步调用超时、异步配对
- `internal/tray/` 启用规则与勾选状态
- `internal/lifecycle/` 单实例锁、退出排空、状态保留
- `internal/update/` 按用户哈希放量、失败率回滚
- `internal/dropzone/` 投放预检：大小闸门、文件头窗口、一帧预算与信任扩展名跳过
- `cmd/godesktop/` 命令行演示

## 投放预检的字节区间契约

大文件拖入时不得整份读入内存，判定全部在读取全量之前完成：

| 判定 | 读取区间 | 内容字节数 | 依据 |
| --- | --- | --- | --- |
| 大小闸门 | 无（`stat` 元数据） | 0 | 空文件、超 `DefaultMaxSize`(2GiB) 直接拒绝 |
| 信任扩展名 | 无 | 0 | 只过大小闸门，跳过文件头 |
| 容器魔数 | `[0,32)` | 32 | MP4/Matroska/AVI/QuickTime/FLV/MPEG-PS/ASF |
| MPEG-TS 二次确认 | `[188,189)` | +1 | 首字节 0x47 为弱签名（随机碰撞 1/256），补读同步字节后 1/65536 |
| 未知大小流式 | 头部窗口 + 逐块累计 | 上限即止 | 越过 2GiB 立即中止 |

一帧预算默认 16ms（60Hz），超时返回 `StatusDeferred`，界面先切进度态、
由 `CheckAsync` 回收后台结论，窗口不假死。


```
make test
go run ./cmd/godesktop demo
```
