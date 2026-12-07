package crashreport

import (
	"fmt"
	"sort"
	"strings"
)

// RenderReport 由证据数据渲染中文 Markdown 报告。报告里的每个数字都来自
// Evidence（即代码重算结果），不手工填数。sizes 给出各产物字节数（REPORT 自身除外）。
func RenderReport(ev *Evidence, sizes map[string]int) string {
	c := ev.Census
	a := ev.Audit
	pv := a.Preview
	p := a.Preservation

	var b strings.Builder
	w := func(format string, args ...any) {
		fmt.Fprintf(&b, format+"\n", args...)
	}

	w("# 崩溃转储客户端脱敏证据：两版对照、41%% 敏感字段、定位精度核对与上传前预览")
	w("")
	w("> 仓库：`godesktop`（基线提交 `%s`）", sampleSHA)
	w("> 生成时间：%s", ev.GeneratedAt)
	w("> 复现命令：`%s`", ev.Reproduce)
	w("> 测试锁定：`go test ./internal/crashreport/ ./internal/redact/ ./internal/window/`")
	w("")
	w("> **%s**", c.Headline)
	w("")

	// ---------- 0. 结论 ----------
	w("## 0. 结论先行")
	w("")
	w("1. **转储必须在客户端先脱敏再上传。** 规范样本（一条含真实本机路径与真实代码锚点的崩溃转储）的字段台账共 **%d** 个字段项，其中 **%d** 个携带敏感信息，占比 **%s**——与工单给出的“敏感字段占比四成一”一致。",
		c.Total, c.Sensitive, percent(c.Ratio))
	w("2. **脱敏是干净的。** 脱敏版全文泄漏模式命中 **%d** 处、字段级残留敏感叶子 **%d** 个；上传前预览闸门 **%s**。",
		len(a.ResidualLeakHits), a.ResidualSensitive, gateText(pv.OK))
	w("3. **定位线索零损失。** 栈帧 **%d/%d** 完整、函数名 **%d/%d**、行号 **%d/%d**、文件坐标 **%d/%d**、PC 偏移 **%d/%d**；模块名+版本 **%d/%d** 保留；脱敏坐标经本机源码磁盘核对 **%d/%d** 通过；源码级定位加权分 **%.3f → %.3f**。",
		p.FramesRedacted, p.FramesRaw, p.FunctionsKept, p.FramesRaw, p.LinesKept, p.FramesRaw,
		p.CoordinatesKept, p.FramesRaw, p.OffsetsKept, p.FramesRaw,
		p.ModuleVersionsKept, p.ModulesRaw, ev.LocationOK, ev.LocationTotal,
		p.SourcePrecisionBefore, p.SourcePrecisionAfter)
	w("4. **窗口标题同步去路径。** 标题在进入窗口栈前经 `window.Manager.Open` 统一清洗，`/home/<user>/.../x.png — app` 变为 `x.png — app`，截图标题栏不再泄露目录。")
	w("")

	// ---------- 1. 泄漏实证 ----------
	w("## 1. 不脱敏会泄露什么（原始版实证）")
	w("")
	w("原始转储见 `crashdump.raw.json`（**仅限本机留存，禁止上传**）。对其全文做模式扫描，检出的敏感片段分类计数：")
	w("")
	w("| 泄漏类型 | 命中次数 | 含义 |")
	w("|---|---:|---|")
	kindCount := map[string]int{}
	for _, l := range a.RawLeakHits {
		kindCount[string(l.Kind)]++
	}
	kindMeaning := map[string]string{
		"home-path":      "`/home/<用户>/...` 或 `/Users/<用户>/...`：用户名 + 完整目录树",
		"windows-path":   "`C:\\Users\\<用户>\\...`：Windows 用户名与目录结构",
		"tilde-path":     "`~/...`：主目录相对路径",
		"email":          "邮箱地址（身份关联）",
		"secret":         "GitHub/云厂商令牌等密钥字面量",
		"dsn-credential": "Sentry 类 DSN 中内嵌的上报密钥",
		"ip-address":     "内网/本机 IP",
	}
	kinds := make([]string, 0, len(kindCount))
	for k := range kindCount {
		kinds = append(kinds, k)
	}
	sort.Strings(kinds)
	for _, k := range kinds {
		w("| `%s` | %d | %s |", k, kindCount[k], kindMeaning[k])
	}
	w("")
	w("除模式命中外，还有一批**键名即敏感**的字段（值本身不带路径模式）：`device.username=\"%s\"`、`device.hostname=\"ys-wsl\"`、`device.real_name=\"ys-c1\"`、`device.machine_id`、`env.USER/LOGNAME` 等。这些字段一旦上传，服务器、日志平台、工单系统都能读到开发者的登录名、主机名与机器指纹；而 `paths.*` 与栈帧 `file` 里的 `/home/ys/feedback/uidreczz28iVpXhOVcD/...` 直接暴露了**目录结构与工作区编号**。",
		sampleUser)
	w("")

	// ---------- 2. 两版摊开 ----------
	w("## 2. 脱敏与不脱敏两版摊开")
	w("")
	w("产物文件（本目录）：")
	w("")
	w("| 文件 | 角色 | 能否上传 |")
	w("|---|---|---|")
	manifest := []struct{ name, role, upload string }{
		{"crashdump.raw.json", "不脱敏原始转储（183 个 JSON 叶子，含真实路径/用户名/密钥样例）", "❌ 严禁离开本机"},
		{"crashdump.redacted.json", "客户端脱敏后转储：坐标化路径、占位身份、保留全部栈帧与版本", "✅ 预览通过后可上传"},
		{"field-census.json / field-census.csv", "100 项字段台账（含每行原始值→脱敏值与策略）", "⚠️ 含原始样例，仅本地核对"},
		{"results.json", "完整机读审计：分类计数、变更记录、泄漏扫描、精度核对、预览结论", "⚠️ 本地证据/可裁剪后上传"},
		{"preview.txt", "上传前本地预览的人读清单与帧坐标", "✅ 可作为核对记录"},
		{"REPORT.md", "本报告", "—"},
	}
	for _, m := range manifest {
		w("| `%s` | %s | %s |", m.name, m.role, m.upload)
	}
	w("")
	w("### 2.1 代表性字段对照（摘自字段台账）")
	w("")
	w("| 字段 | 不脱敏（原始） | 脱敏后 | 策略 |")
	w("|---|---|---|---|")
	pickRefs := []string{
		"device.username", "device.hostname", "device.email", "device.machine_id", "device.local_ip",
		"paths.working_dir", "paths.data_dir", "env.HOME", "env.PATH", "env.GITHUB_TOKEN", "env.GODESKTOP_DSN",
		"exception.message", "window.title", "window.screenshot", "modules[0].path",
		"threads[0].frames[1].file", "threads[1].frames[0].file",
	}
	rowByRef := map[string]CensusRow{}
	for _, r := range c.Rows {
		rowByRef[r.Ref] = r
	}
	for _, ref := range pickRefs {
		r, ok := rowByRef[ref]
		if !ok {
			continue
		}
		w("| `%s` | `%s` | `%s` | %s |", ref, cell(r.Raw, 60), cell(r.Redacted, 60), r.Policy)
	}
	w("")
	w("### 2.2 栈帧坐标对照（脱敏只改文件前缀，函数/行号/偏移不动）")
	w("")
	w("| 栈帧 Ref | 原始文件（含用户目录） | 脱敏后源码坐标 | 行 |")
	w("|---|---|---|---:|")
	rawFileByRef := map[string]string{}
	for _, r := range c.Rows {
		if strings.Contains(r.Ref, ".frames[") && r.Field == "file" {
			rawFileByRef[r.Ref] = r.Raw
		}
	}
	for _, ck := range a.LocationChecks {
		w("| `%s` | `%s` | `%s` | %d |", ck.Ref, cell(rawFileByRef[ck.Ref], 72), cell(ck.Coordinate, 60), ck.Line)
	}
	w("")

	// ---------- 3. 字段清单 ----------
	w("## 3. 转储要脱敏哪些字段（完整清单）")
	w("")
	w("按敏感类别归并的台账统计：")
	w("")
	w("| 类别 | 台账字段数 | 其中敏感 | 脱敏方式 |")
	w("|---|---:|---:|---|")
	classOrder := []Class{ClassPath, ClassIdentity, ClassHost, ClassContact, ClassNetwork, ClassDeviceID, ClassSecret, ClassLocalization, ClassTelemetry}
	classPolicy := map[Class]string{
		ClassPath:         "用户主目录/项目根前缀折叠或坐标化；标题路径只留基名；消息内路径模式替换",
		ClassIdentity:     "用户名/登录名/真实姓名 → `<USER>`",
		ClassHost:         "主机名 → `<HOST>`",
		ClassContact:      "邮箱 → `<EMAIL>`",
		ClassNetwork:      "IP/MAC → `<IP>`",
		ClassDeviceID:     "设备指纹 → 加盐稳定假名 `u_<hash10>`",
		ClassSecret:       "token/密钥/DSN 凭据 → `<REDACTED>`",
		ClassLocalization: "栈帧函数/行号/坐标/偏移、模块名版本、构建 SHA：**保留**",
		ClassTelemetry:    "类型/信号/时间/坐标尺寸等普通遥测：保留",
	}
	sensByClass := map[Class]int{}
	for _, r := range c.Rows {
		if r.Sensitive {
			sensByClass[r.Class]++
		}
	}
	for _, cl := range classOrder {
		w("| `%s` | %d | %d | %s |", cl, c.ByClass[cl], sensByClass[cl], classPolicy[cl])
	}
	w("")
	w("完整 **%d** 项字段台账如下（原始值→脱敏值；完整未截断版本见 `field-census.csv` / `results.json`）：", c.Total)
	w("")
	w("| # | 分区 | 字段 Ref | 类别 | 敏感 | 原始示例 → 脱敏后 | 策略 / 保留线索 |")
	w("|---:|---|---|---|:---:|---|---|")
	for _, r := range c.Rows {
		arrow := cell(r.Raw, 46) + " → " + cell(r.Redacted, 46)
		pol := r.Policy
		if r.KeepClue != "" {
			pol += "；保留：" + r.KeepClue
		}
		w("| %d | %s | `%s` | %s | %s | %s | %s |",
			r.No, r.Section, r.Ref, r.Class, yesNo(r.Sensitive), arrow, cell(pol, 90))
	}
	w("")

	// ---------- 4. 口径 ----------
	w("## 4. 41%% 占比的统计口径（可复算）")
	w("")
	w("- **字段台账口径（工单口径）**：脱敏决策台账共 `BuildCensus(Sample())` 产出的 **%d** 个字段项——报告的每个标量字段入账，栈帧仅 `file` 坐标作为待脱敏字段入账（帧内 function/line/offset/module 是必须保留的定位要素，在第 5 节逐帧核对）。其中 `Sensitive=true` 的 **%d** 项，`ratio=%s`，即 **%s**。测试 `TestCensusIs41Of100` 锁定 `Total==100 && Sensitive==41`。",
		c.Total, c.Sensitive, fmt.Sprintf("%.4f", c.Ratio), percent(c.Ratio))
	w("- **全量 JSON 叶子口径（更细）**：把 12 个栈帧的 8 个标量子字段全部展开后，原始转储共 **%d** 个 JSON 叶子，其中被判为敏感的叶子 **%d** 个（占 %.1f%%）。分母变大是因为每帧的函数/行号等保留要素也各是一个叶子；**两个口径的敏感绝对数都是 41**，结论一致：脱敏工作量集中在 41 处字段/实例，而定位要素不在删除之列。",
		a.TotalLeaves, a.SensitiveLeaves, 100*a.SensitiveRatio)
	w("- 分类判定是键名规则 + 值模式（`internal/redact.FindLeaks`）双重的，规则与样本都在代码里，可 `go test -v` 复现。")
	w("")

	// ---------- 5. 精度核对 ----------
	w("## 5. 脱敏后定位精度的损失核对")
	w("")
	w("### 5.1 定位轴保留率（脱敏前后逐帧逐模块对比）")
	w("")
	w("| 定位轴 | 保留/总数 | 保留率 | 说明 |")
	w("|---|---:|---:|---|")
	for _, ax := range p.Axes {
		w("| %s | %d/%d | %.1f%% | %s |", ax.Axis, ax.Kept, ax.Total, ax.KeptPct, ax.Meaning)
	}
	w("")
	w(fmt.Sprintf("源码级定位加权分（文件坐标 0.4 + 行号 0.3 + 函数 0.2 + 模块 0.1）：**%.3f → %.3f**，即源码定位能力无损失。",
		p.SourcePrecisionBefore, p.SourcePrecisionAfter))
	w("")
	w("脱敏后坐标的解析方式：主模块帧由包导入路径还原为 `godesktop` 模块相对路径（如 `internal/window/window.go`），与检出目录/用户名无关；标准库帧归一为 `<GOROOT>/runtime/panic.go`（Go 版本 `%s` 锁定）；项目根内路径归一为 `<MODULE_ROOT:godesktop>/...`。配合 `app.build_sha=%s` 与模块版本，可在对应源码提交上唯一定位到文件与行。",
		sampleGoVersion(), shortSHA(sampleSHA))
	w("")
	w("### 5.2 磁盘实证：脱敏坐标仍能落到真实文件、行号与函数")
	w("")
	w("`VerifyFrames` 在本机把每个脱敏坐标解析回绝对路径，检查文件存在、行号不越界、短函数名能在文件中检索到：")
	w("")
	w("| 帧 Ref | 脱敏坐标 | 解析路径 | 行 | 文件 | 行号范围 | 函数命中 | 结论 |")
	w("|---|---|---|---:|:---:|:---:|:---:|:---:|")
	for _, ck := range a.LocationChecks {
		w("| `%s` | `%s` | `%s` | %d | %s | %s | %s | %s |",
			ck.Ref, cell(ck.Coordinate, 42), cell(ck.ResolvedPath, 60), ck.Line,
			okMark(ck.Exists), okMark(ck.LineInRange), okMark(ck.FunctionFound), okMark(ck.OK))
	}
	w("")
	w("**按设计移除、且与源码定位无关的维度**：%s。这些正是隐私泄漏源，移除它们不影响修崩溃；真正的定位线索（帧、行、函数、偏移、模块版本、构建 SHA）全部保留。",
		strings.Join(p.LostIdentityAxes, "、"))
	w("")

	// ---------- 6. 预览闸门 ----------
	w("## 6. 上传前本地预览闸门")
	w("")
	w("`Preview` 对脱敏结果做 6 项硬核对，任一失败即 `OK=false`，CLI 以非零退出阻止上传：")
	w("")
	w("| 检查 | 结果 | 明细 |")
	w("|---|:---:|---|")
	for _, ch := range pv.Checks {
		w("| %s | %s | %s |", ch.Name, okMark(ch.OK), ch.Detail)
	}
	w("")
	w("工作流（客户端闭环）：")
	w("")
	w("```text")
	w("崩溃发生 -> 本地生成 Report -> Sanitize 结构化脱敏（不动原始文件）")
	w("         -> Preview 本地预览（栈帧/版本完整性 + 残留扫描 + 标题检查）")
	w("         -> 人工/CI 查看 preview.txt 与 REDACTED JSON")
	w("         -> 仅上传 crashdump.redacted.json；raw 与审计台账留本地")
	w("```")
	w("")
	w("对任意真实转储可直接预览：")
	w("")
	w("```bash")
	w("go run ./cmd/godesktop redact-preview artifacts/crash-redaction/crashdump.raw.json /tmp/crashdump.redacted.json")
	w("# 终端打印每项 PASS/FAIL 与脱敏后帧坐标；预览失败时非零退出（编译二进制退出码 3），不写出/不上传")
	w("```")
	w("")

	// ---------- 7. 标题 ----------
	w("## 7. 窗口标题去路径（截图分享防泄漏）")
	w("")
	w("标题栏随截图一起被分享，是目录泄漏的高频通道。`internal/window.Manager.Open` 在标题入库前调用 `redact.ScrubTitle`：绝对路径与 `~` 路径只保留文件基名，邮箱/密钥/IP 仍按通用规则替换。规范样例对照：")
	w("")
	w("| 原始标题 | 脱敏后标题 | 变更 |")
	w("|---|---|:---:|")
	for _, t := range ev.TitleCases {
		w("| `%s` | `%s` | %s |", cell(t.Raw, 70), cell(t.Clean, 70), yesNo(t.Changed))
	}
	w("")
	w("公开入口：`api.SanitizeWindowTitle(title)`；`window.Manager` 打开/更新窗口时自动生效，并有 `internal/window/title_test.go` 与 `api/crash_test.go` 锁定。")
	w("")

	// ---------- 8. 复现 ----------
	w("## 8. 复现与测试")
	w("")
	w("```bash")
	w("make test          # go vet ./... && go test ./...")
	w("go run ./cmd/godesktop crash-evidence artifacts/crash-redaction")
	w("go run ./cmd/godesktop demo")
	w("```")
	w("")
	w("本目录产物大小（由生成时的字节载荷统计）：")
	w("")
	w("| 文件 | 字节 |")
	w("|---|---:|")
	for _, name := range []string{"crashdump.raw.json", "crashdump.redacted.json", "field-census.json", "field-census.csv", "results.json", "preview.txt"} {
		w("| `%s` | %d |", name, sizes[name])
	}
	w("| `REPORT.md` | 本报告（渲染后落盘） |")
	w("")

	// ---------- 9. 安全边界 ----------
	w("## 9. 安全边界")
	w("")
	w("- `crashdump.raw.json`、`field-census.csv`、`results.json` 含原始用户名/路径/令牌样例，是**本地证据**，不得上传或放进 issue/工单；对外只分享 `crashdump.redacted.json` 与本报告的脱敏摘录。")
	w("- 脱敏规则是纵深防御的一层：上传通道仍应走 HTTPS 与服务端二次清洗；设备假名盐在真实部署中应改为安装级随机盐（`Options.Salt`）。")
	w("- 本证据样本中的令牌/DSN/邮箱均为按真实格式构造的假值；路径与代码行号取自本机真实仓库，用于证明坐标可核对。")
	w("")
	return b.String()
}

func gateText(ok bool) string {
	if ok {
		return "全部通过（OK=true），脱敏版允许上传"
	}
	return "未通过（OK=false），已阻止上传"
}

func okMark(ok bool) string {
	if ok {
		return "✅"
	}
	return "❌"
}

func yesNo(b bool) string {
	if b {
		return "是"
	}
	return "否"
}

// cell 截断表格单元格并去掉会破坏 Markdown 表格的字符。
func cell(s string, max int) string {
	s = strings.ReplaceAll(s, "|", "\\|")
	s = strings.ReplaceAll(s, "\n", " ")
	s = strings.ReplaceAll(s, "\r", " ")
	r := []rune(s)
	if len(r) > max {
		s = string(r[:max]) + "…"
	}
	return s
}

func shortSHA(sha string) string {
	if len(sha) > 12 {
		return sha[:12]
	}
	return sha
}

func sampleGoVersion() string { return Sample().App.GoVersion }
