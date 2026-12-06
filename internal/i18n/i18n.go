// Package i18n 管按语言分包的资源包与当前语言文案解析。
//
// 资源包按语言切成独立文件（packs/<lang>.json，编译期 embed）：
// 启动只加载当前语言包，切换语言时只拉取目标语言那一包，
// 已加载的包走缓存，不重复请求、不整体重拉。
package i18n

import (
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
)

// Lang 是语言标识，与资源包文件名一致。
type Lang string

const (
	// LangZH 简体中文（启动默认语言，也是本次故障里的“旧语言”）。
	LangZH Lang = "zh-CN"
	// LangEN 美式英语（切换目标语言，即“新语言”）。
	LangEN Lang = "en-US"
)

// ErrUnknownLang 表示没有对应语言的资源包。
var ErrUnknownLang = errors.New("i18n: 未知语言资源包")

// Pack 是一个语言包：key 到文案的映射，Bytes 是原始包字节数（拉取计量用）。
type Pack struct {
	Lang    Lang
	Entries map[string]string
	Bytes   int
}

// Fetcher 按语言拉取资源包原始字节。
//
// 生产实现可以换成 HTTP/CDN（GET /packs/<lang>.json，支持 ETag 增量），
// 测试与演示用 EmbeddedFetcher 或内存假实现。
type Fetcher interface {
	Fetch(lang Lang) ([]byte, error)
}

//go:embed packs/*.json
var packFS embed.FS

// EmbeddedFetcher 从编译进二进制的 packs 目录读语言包。
type EmbeddedFetcher struct{}

// Fetch 实现 Fetcher。
func (EmbeddedFetcher) Fetch(lang Lang) ([]byte, error) {
	b, err := packFS.ReadFile("packs/" + string(lang) + ".json")
	if err != nil {
		return nil, fmt.Errorf("%w: %s", ErrUnknownLang, lang)
	}
	return b, nil
}

// FakeFetcher 是测试用拉取器：记录每次请求的语言与字节数，可注入失败。
type FakeFetcher struct {
	mu       sync.Mutex
	Packs    map[Lang][]byte
	Requests []Lang
	Fail     map[Lang]bool
}

// NewFakeFetcher 用给定包字节建假拉取器。
func NewFakeFetcher(packs map[Lang][]byte) *FakeFetcher {
	return &FakeFetcher{Packs: packs, Fail: map[Lang]bool{}}
}

// Fetch 实现 Fetcher。
func (f *FakeFetcher) Fetch(lang Lang) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Requests = append(f.Requests, lang)
	if f.Fail[lang] {
		return nil, fmt.Errorf("fake fetch failed: %s", lang)
	}
	b, ok := f.Packs[lang]
	if !ok {
		return nil, fmt.Errorf("%w: %s", ErrUnknownLang, lang)
	}
	return b, nil
}

// RequestLog 返回拉取语言记录的副本。
func (f *FakeFetcher) RequestLog() []Lang {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]Lang(nil), f.Requests...)
}

// PackStore 按语言分包加载并缓存；同一语言包只拉一次。
type PackStore struct {
	fetcher Fetcher

	mu           sync.Mutex
	packs        map[Lang]*Pack
	fetchLog     []Lang
	bytesFetched int
}

// NewPackStore 建包仓库。
func NewPackStore(fetcher Fetcher) *PackStore {
	if fetcher == nil {
		fetcher = EmbeddedFetcher{}
	}
	return &PackStore{fetcher: fetcher, packs: map[Lang]*Pack{}}
}

// Load 确保目标语言包已加载：命中缓存直接返回，否则只拉这一包并解析。
func (s *PackStore) Load(lang Lang) (*Pack, error) {
	s.mu.Lock()
	if p, ok := s.packs[lang]; ok {
		s.mu.Unlock()
		return p, nil
	}
	f := s.fetcher
	s.mu.Unlock()

	raw, err := f.Fetch(lang)
	if err != nil {
		return nil, err
	}
	var entries map[string]string
	if err := json.Unmarshal(raw, &entries); err != nil {
		return nil, fmt.Errorf("i18n: 解析语言包 %s 失败: %w", lang, err)
	}
	p := &Pack{Lang: lang, Entries: entries, Bytes: len(raw)}

	s.mu.Lock()
	// 并发加载同一语言时以先到者为准，后到的丢弃重复结果。
	if old, ok := s.packs[lang]; ok {
		s.mu.Unlock()
		return old, nil
	}
	s.packs[lang] = p
	s.fetchLog = append(s.fetchLog, lang)
	s.bytesFetched += len(raw)
	s.mu.Unlock()
	return p, nil
}

// Loaded 报告某语言包是否已在进程内。
func (s *PackStore) Loaded(lang Lang) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.packs[lang]
	return ok
}

// Pack 返回已加载的语言包（未加载返回 false）。包发布后 Entries 只读。
func (s *PackStore) Pack(lang Lang) (*Pack, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.packs[lang]
	return p, ok
}

// FetchLog 返回实际发起拉取的语言序列（缓存命中不计）。
func (s *PackStore) FetchLog() []Lang {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Lang(nil), s.fetchLog...)
}

// BytesFetched 返回累计拉取字节数。
func (s *PackStore) BytesFetched() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.bytesFetched
}

// Manager 是进程内的多语言入口：持有当前语言与包仓库，
// 切语言只触发目标语言包的按需加载，不重启进程。
type Manager struct {
	store *PackStore

	mu   sync.RWMutex
	lang Lang
}

// NewManager 建管理器并立即加载初始语言包（启动时的那一份）。
func NewManager(fetcher Fetcher, initial Lang) (*Manager, error) {
	s := NewPackStore(fetcher)
	if _, err := s.Load(initial); err != nil {
		return nil, err
	}
	return &Manager{store: s, lang: initial}, nil
}

// Store 暴露包仓库（测试与计量用）。
func (m *Manager) Store() *PackStore { return m.store }

// Lang 返回当前语言。
func (m *Manager) Lang() Lang {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.lang
}

// Switch 切换当前语言：按需加载目标语言包，成功后才切换当前语言。
// 加载失败时保持原语言不变，返回错误。
func (m *Manager) Switch(lang Lang) error {
	if _, err := m.store.Load(lang); err != nil {
		return err
	}
	m.mu.Lock()
	m.lang = lang
	m.mu.Unlock()
	return nil
}

// T 解析 key 的当前语言文案；key 缺失时回退到 key 本身，
// 保证漏翻不会变成空串或 panic。
func (m *Manager) T(key string) string {
	m.mu.RLock()
	lang := m.lang
	m.mu.RUnlock()

	if p, ok := m.store.Pack(lang); ok {
		if v, ok := p.Entries[key]; ok && v != "" {
			return v
		}
	}
	// 回退链：当前包缺 key → 中文包 → key 本身。
	if lang != LangZH {
		if p, ok := m.store.Pack(LangZH); ok {
			if v, ok := p.Entries[key]; ok && v != "" {
				return v
			}
		}
	}
	return key
}

// PackKeys 返回某语言包的全部 key（测试核对分包完整性用）。
func (m *Manager) PackKeys(lang Lang) []string {
	p, ok := m.store.Pack(lang)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(p.Entries))
	for k := range p.Entries {
		out = append(out, k)
	}
	return out
}
