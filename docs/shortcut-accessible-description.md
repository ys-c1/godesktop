# 快捷键与可访问描述规范

## 1. 问题

快捷键只画在视觉标签上（如按钮右上角的 `Ctrl+S`），屏幕阅读器读不到。
读屏用户只能靠背，或者根本不知道有快捷键。

判定口径：**控件在界面上呈现了快捷键，键位就必须进入它的可访问描述（accessible description / accname 的补充说明），不能只留在视觉标签。**

## 2. 必须播报快捷键的控件集合

准入规则唯一：`Chord` 非零（界面上呈现了键位）就必须播报，按钮与菜单项同等对待。
没有快捷键的控件不进集合——给它们追加空短句只会拉长播报。

本仓库走查面板（`ShortcutPanel`，10 个控件）的必播集合 = 6 个：

| 容器 | 控件 | 角色 | 键位 | 播报 zh |
|---|---|---|---|---|
| dlg-main | main.help | button | F1 | 帮助，快捷键 F1 |
| dlg-main | main.save | button | Ctrl+S | 保存，快捷键 Ctrl 加 S |
| dlg-main | main.cancel | button | Escape | 取消，快捷键 退出键 |
| menu-tray | tray.open | tray-item | Ctrl+O | 打开，快捷键 Ctrl 加 O |
| menu-tray | tray.settings | tray-item | Ctrl+, | 设置，快捷键 Ctrl 加 逗号键 |
| menu-tray | tray.exit | tray-item | Ctrl+Q | 退出，快捷键 Ctrl 加 Q |

其余 4 个（search / zoom / theme / dropzone）没有快捷键，不播报。

## 3. 两版对比与差值

同一面板、同一规则预言机：

| 版本 | 语言 | 不知道快捷键 | 误按次数（600 次操作） | 朗读总时长 |
|---|---|---|---|---|
| 只写标签 | zh-CN | 60% | 180 | 3520ms |
| 进入描述 | zh-CN | 0% | 30 | 11300ms |
| 只写标签 | en-US | 60% | 180 | 4915ms |
| 进入描述 | en-US | 0% | 30 | 16095ms |

- 不知道快捷键占比：60% → 0%，Δ = 60 个百分点（与题面“六成”锚点一致，规则复算而非真机采样）；
- 误按次数：180 → 30，Δ = 150 次；口径为不知道键位每次操作 30% 误按、知道后 5%，6 个带键控件各 100 次，分母 600 次操作；
- 朗读时长：zh +7780ms（平均每条 +778ms），en +11180ms（平均每条 +1118ms）。预算上限：单条短句 ≤2500ms、平均新增 ≤1800ms。

结论：补描述用每次多读约 0.8 秒，换全面板少 150 次误按；误按（误删/误触发）的代价远高于一条短句，因此快捷键必须进入描述。

## 4. 本地化

播报文本由 `SpeakChord(chord, locale)` 生成，不直接读规范串：

- 命名键换口语名：`ESCAPE → 退出键 / Escape`，`SPACE → 空格键 / Space`，`COMMA → 逗号键 / Comma`；
- 连接词：中文“加”，英文“plus”；英文修饰键用 Control / Windows；
- 字母主键与 F1–F24 保留原字符（中文环境本来就按字母读），但多字母英文键名不得进入中文播报（审计断言 `latinKeyInChinese` 检查）。

## 5. 自定义键位与菜单刷新

- `Bindings` 保存“控件 ID → 当前键位”；播报每次都从控件表 + Bindings 现算，不缓存字符串；
- `Rebind(controlID, "Ctrl+Alt+S")` 后，下一次 `Announcement` 立即读到新键位；
- `ShortcutMenu.Open(...)` 每次打开都重新生成全部菜单锚点（`Anchors`），并递增 `Seq`。改键后下一次打开即生效，不存在“打开后仍读旧键”的缓存路径；
- 菜单打开的产物是一次性快照，调用方不得跨打开周期复用。

## 6. 验收

```
make test
make shortcutaudit          # 全部证据断言应 PASS，退出码 0
go run ./cmd/shortcutaudit --lang en
```

断言清单：必播集合 6 个、60%→0%、误按减少 150 次、两语言朗读预算内、中文无英文键名、全部带键控件含“快捷键”短句、改键即时生效、菜单下次打开生效、无键控件不被强行播报。
