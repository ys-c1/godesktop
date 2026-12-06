# godesktop

桌面端骨架：窗口栈与布局恢复、IPC 请求响应配对、托盘菜单规则、生命周期与单实例、灰度更新；
另含多语言菜单刷新（按语言分包、键控菜单树、刷新点集合与遗漏证明）。

- `internal/window/` Z 序、夹屏、快照恢复、窗口标题按 key 重取
- `internal/ipc/` 通道注册、同步调用超时、异步配对
- `internal/tray/` 启用规则与勾选状态、`Relabel` 语言刷新点
- `internal/lifecycle/` 单实例锁、退出排空、状态保留
- `internal/update/` 按用户哈希放量、失败率回滚
- `internal/i18n/` 按语言分包资源（`packs/<lang>.json` embed）、按需拉取计量、文案解析与回退
- `internal/menu/` 键控层级菜单树、递归/浅层/跳子树刷新、陈旧普查（Census）与标准目录
- `api/` 对外入口；`LangSwitcher` 编排必须触发的刷新点集合（主菜单树/窗口标题/窗口菜单/托盘）
- `cmd/godesktop/` 命令行演示与 `langcensus` 取证命令

```
make test
go run ./cmd/godesktop demo          # 骨架演示 + zh-CN→en-US 菜单刷新走查
go run ./cmd/godesktop langcensus   # 缓存/刷新对照、60% 普查、刷新点遗漏矩阵（带断言）
make langcensus                      # 同上
make bench                           # 按窗口重建 vs 进程内全量切换 vs 全量重启
```

## 语言切换与菜单刷新

故障口径与证明见 `docs/i18n-menu-refresh.md`。要点：菜单文案若在启动时被解析成
字符串缓存，切语言后不会自动更新；必须由协调器触发完整刷新点集合——

| 刷新点 ID | 界面面 | 漏掉后的停旧类别（实测条数） |
|---|---|---|
| `menu.main` | 主菜单树（递归全部层级） | 整棵主菜单 40/40 旧 |
| `window.title` | 窗口标题（`TitleKey` 重新取词） | 3 个带 key 窗口标题旧 |
| `window.menu` | 各窗口自有菜单/右键菜单 | 5 条窗口菜单文案旧 |
| `menu.tray` | 托盘菜单（`Key` 重取 `Label`） | 4 个托盘项旧 |

树内每个二级子树容器还是一个递归刷新单元，漏一个单元整棵子树（7 节点）停旧。
`langcensus` 与 `api/i18n_test.go`、`internal/menu/menu_test.go` 把上述结论
全部固化为可执行断言。
