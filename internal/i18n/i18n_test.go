package i18n

import (
	"encoding/json"
	"testing"
)

// TestEmbeddedPacksParity 核对两个语言分包 key 集合一致，且都是合法 JSON。
func TestEmbeddedPacksParity(t *testing.T) {
	zh, err := EmbeddedFetcher{}.Fetch(LangZH)
	if err != nil {
		t.Fatalf("读中文包失败: %v", err)
	}
	en, err := EmbeddedFetcher{}.Fetch(LangEN)
	if err != nil {
		t.Fatalf("读英文包失败: %v", err)
	}
	var zhMap, enMap map[string]string
	if err := json.Unmarshal(zh, &zhMap); err != nil {
		t.Fatalf("中文包不是合法 JSON: %v", err)
	}
	if err := json.Unmarshal(en, &enMap); err != nil {
		t.Fatalf("英文包不是合法 JSON: %v", err)
	}
	if len(zhMap) != 52 {
		t.Fatalf("中文包应有 52 个 key，实为 %d", len(zhMap))
	}
	if len(enMap) != len(zhMap) {
		t.Fatalf("两语言包 key 数不一致：zh=%d en=%d", len(zhMap), len(enMap))
	}
	for k := range zhMap {
		if _, ok := enMap[k]; !ok {
			t.Errorf("英文包缺 key: %s", k)
		}
		if zhMap[k] == enMap[k] {
			t.Errorf("key %s 的两语言文案相同，无法体现切换: %q", k, zhMap[k])
		}
	}
}

// TestPackStoreLoadsTargetOnly 证明资源包按语言分包、按需只拉目标那一包，
// 已加载包走缓存，不重复请求。
func TestPackStoreLoadsTargetOnly(t *testing.T) {
	zhRaw := []byte(`{"a":"中文"}`)
	enRaw := []byte(`{"a":"English"}`)
	fake := NewFakeFetcher(map[Lang][]byte{LangZH: zhRaw, LangEN: enRaw})
	store := NewPackStore(fake)

	// 启动只加载当前语言包。
	if _, err := store.Load(LangZH); err != nil {
		t.Fatal(err)
	}
	if got := fake.RequestLog(); len(got) != 1 || got[0] != LangZH {
		t.Fatalf("启动应只拉 zh 包，记录=%v", got)
	}

	// 切到英文：只拉 en 这一包。
	p, err := store.Load(LangEN)
	if err != nil {
		t.Fatal(err)
	}
	if p.Bytes != len(enRaw) {
		t.Fatalf("包字节计量应为 %d，实为 %d", len(enRaw), p.Bytes)
	}
	if got := fake.RequestLog(); len(got) != 2 || got[1] != LangEN {
		t.Fatalf("切语言应只增量拉 en 包，记录=%v", got)
	}

	// 再次加载两包都命中缓存，零请求。
	if _, err := store.Load(LangEN); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Load(LangZH); err != nil {
		t.Fatal(err)
	}
	if got := fake.RequestLog(); len(got) != 2 {
		t.Fatalf("已加载包不应重复拉取，记录=%v", got)
	}
	if store.BytesFetched() != len(zhRaw)+len(enRaw) {
		t.Fatalf("累计拉取字节不对: %d", store.BytesFetched())
	}
}

// TestManagerSwitchFetchDelta 从 Manager 视角断言一次切换的拉取增量恰好是目标语言包。
func TestManagerSwitchFetchDelta(t *testing.T) {
	zhRaw := []byte(`{"menu.file":"文件"}`)
	enRaw := []byte(`{"menu.file":"File"}`)
	fake := NewFakeFetcher(map[Lang][]byte{LangZH: zhRaw, LangEN: enRaw})
	mgr, err := NewManager(fake, LangZH)
	if err != nil {
		t.Fatal(err)
	}
	if mgr.T("menu.file") != "文件" {
		t.Fatalf("初始应为中文，实为 %q", mgr.T("menu.file"))
	}

	logBefore := len(mgr.Store().FetchLog())
	if err := mgr.Switch(LangEN); err != nil {
		t.Fatal(err)
	}
	log := mgr.Store().FetchLog()
	delta := log[logBefore:]
	if len(delta) != 1 || delta[0] != LangEN {
		t.Fatalf("切换应只拉增量的 en 包，delta=%v full=%v", delta, log)
	}
	if mgr.Lang() != LangEN {
		t.Fatal("当前语言应已切到 en")
	}
	if got := mgr.T("menu.file"); got != "File" {
		t.Fatalf("切换后应取英文，实为 %q", got)
	}

	// 切回中文：zh 包已缓存，零拉取。
	logBefore = len(mgr.Store().FetchLog())
	if err := mgr.Switch(LangZH); err != nil {
		t.Fatal(err)
	}
	if got := mgr.Store().FetchLog()[logBefore:]; len(got) != 0 {
		t.Fatalf("切回已缓存语言不应拉包，delta=%v", got)
	}
	if mgr.T("menu.file") != "文件" {
		t.Fatal("切回后应恢复中文")
	}
}

// TestSwitchUnknownLangKeepsCurrent 拉取失败时语言保持不变，不产生半切换状态。
func TestSwitchUnknownLangKeepsCurrent(t *testing.T) {
	mgr, err := NewManager(EmbeddedFetcher{}, LangZH)
	if err != nil {
		t.Fatal(err)
	}
	if err := mgr.Switch(Lang("fr-FR")); err == nil {
		t.Fatal("不存在的法语包应报错")
	}
	if mgr.Lang() != LangZH {
		t.Fatalf("失败后语言应保持 zh，实为 %s", mgr.Lang())
	}
	if mgr.T("menu.file") != "文件" {
		t.Fatal("失败后文案应仍是中文")
	}
}

// TestT_Fallback 缺 key 时回退中文包，再缺则返回 key 本身。
func TestT_Fallback(t *testing.T) {
	fake := NewFakeFetcher(map[Lang][]byte{
		LangZH: []byte(`{"only.zh":"中文专属"}`),
		LangEN: []byte(`{"only.en":"English only"}`),
	})
	mgr, err := NewManager(fake, LangZH)
	if err != nil {
		t.Fatal(err)
	}
	if err := mgr.Switch(LangEN); err != nil {
		t.Fatal(err)
	}
	if got := mgr.T("only.zh"); got != "中文专属" {
		t.Fatalf("en 包缺 key 应回退 zh 包，实为 %q", got)
	}
	if got := mgr.T("missing.key"); got != "missing.key" {
		t.Fatalf("两包都缺应返回 key 本身，实为 %q", got)
	}
	if got := mgr.T("only.en"); got != "English only" {
		t.Fatalf("en 自有 key 应正常解析，实为 %q", got)
	}
}
