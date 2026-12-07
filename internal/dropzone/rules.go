package dropzone

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sort"
	"strings"
	"sync"
)

// Source 标识一次投放来自哪个投放面。主窗口与托盘共用同一条处理管线，
// Source 只用于审计留痕，不允许两个面各自维护判定规则或交付链路。
type Source string

const (
	// SourceMainWindow 主窗口投放区（既有基准目标）。
	SourceMainWindow Source = "main-window"
	// SourceTrayIcon 托盘图标（本次补齐的注册目标）。
	SourceTrayIcon Source = "tray-icon"
)

// DefaultAllowExt 是产品默认的文件扩展名白名单（与主窗口投放区一致，
// 托盘必须复用同一份，不得另立清单）。扩展名一律小写、带点。
var DefaultAllowExt = []string{".png", ".jpg", ".jpeg", ".gif", ".webp", ".pdf"}

// DefaultMagic 是图片类扩展名的文件头魔数，用于扩展名之外的双判定。
var DefaultMagic = map[string][]byte{
	".png":  {0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A},
	".jpg":  {0xFF, 0xD8, 0xFF},
	".jpeg": {0xFF, 0xD8, 0xFF},
	".gif":  []byte("GIF8"),
}

// Rules 是一个投放面必须遵守的同一套规则：扩展名白名单（用 filepath.Ext
// 取最后一段扩展名，可挡掉 photo.png.exe 这类双扩展名伪装）、可选文件头
// 魔数、目录递归深度与单批数量上限。
type Rules struct {
	// AllowExt 已归一化（小写、去空白），含点，如 ".png"；
	// 含 "*" 表示全接收，仅用于"规则分叉"对照实验，生产默认规则不含它。
	AllowExt []string
	// Magic 扩展名（小写带点）-> 文件头前缀魔数。
	Magic map[string][]byte
	// MaxDepth 目录递归最大深度，语义同 DepthOK；<0 表示禁止目录。
	MaxDepth int
	// MaxFiles 单批文件数上限；0 表示不限（十文件多选必须走得通）。
	MaxFiles int
}

// RulesOption 调整 Rules。
type RulesOption func(*Rules)

// WithMagic 挂文件头魔数表。
func WithMagic(magic map[string][]byte) RulesOption {
	return func(r *Rules) { r.Magic = magic }
}

// WithMaxDepth 设置目录深度上限。
func WithMaxDepth(n int) RulesOption {
	return func(r *Rules) { r.MaxDepth = n }
}

// WithMaxFiles 设置单批数量上限。
func WithMaxFiles(n int) RulesOption {
	return func(r *Rules) { r.MaxFiles = n }
}

// NewRules 构造规则集并归一化白名单。
func NewRules(allow []string, opts ...RulesOption) *Rules {
	r := &Rules{MaxDepth: 8}
	for _, a := range allow {
		a = strings.ToLower(strings.TrimSpace(a))
		if a != "" {
			r.AllowExt = append(r.AllowExt, a)
		}
	}
	sort.Strings(r.AllowExt)
	for _, opt := range opts {
		opt(r)
	}
	return r
}

// DefaultRules 返回主窗口与托盘共同使用的默认规则（唯一事实来源）。
func DefaultRules() *Rules {
	magic := make(map[string][]byte, len(DefaultMagic))
	for k, v := range DefaultMagic {
		magic[k] = append([]byte(nil), v...)
	}
	return NewRules(DefaultAllowExt, WithMagic(magic), WithMaxDepth(8))
}

// AllowExtCopy 返回白名单副本，供注册记录展示，避免外部改写规则。
func (r *Rules) AllowExtCopy() []string {
	return append([]string(nil), r.AllowExt...)
}

// AllowsExt 报告单个扩展名是否在白名单内（ext 可不归一小写）。
func (r *Rules) AllowsExt(ext string) bool {
	ext = strings.ToLower(strings.TrimSpace(ext))
	for _, a := range r.AllowExt {
		if a == "*" || a == ext {
			return true
		}
	}
	return false
}

// Parse 用本规则判定一批路径，等价于包级 Parse(paths, r.AllowExt)，
// 保证主窗口旧调用与托盘新调用走同一个判定函数。
func (r *Rules) Parse(paths []string) *Verdict {
	return Parse(paths, r.AllowExt)
}

// HeadOK 对指定扩展名做文件头双判定；未配置魔数的扩展名视为不做头判定。
func (r *Rules) HeadOK(ext string, data []byte) bool {
	magic, ok := r.Magic[strings.ToLower(strings.TrimSpace(ext))]
	if !ok {
		return true
	}
	return HeadAllowed(data, magic)
}

// Fingerprint 返回规则集的稳定指纹，写入投放目标注册记录；
// 主窗口与托盘指纹一致即可机器核对"两个目标注册的是同一套规则"。
func (r *Rules) Fingerprint() string {
	h := sha256.New()
	fmt.Fprintf(h, "allow=%s|", strings.Join(r.AllowExt, ","))
	keys := make([]string, 0, len(r.Magic))
	for k := range r.Magic {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		fmt.Fprintf(h, "%s=%s;", k, hex.EncodeToString(r.Magic[k]))
	}
	fmt.Fprintf(h, "depth=%d|maxfiles=%d", r.MaxDepth, r.MaxFiles)
	return "dz-" + hex.EncodeToString(h.Sum(nil))[:12]
}

// Sink 接收判定通过的文件。主窗口导入管线与托盘汇入同一个 Sink，
// 托盘投放不会产生第二条交付链路，也就不存在"投到托盘却进了别处"。
type Sink interface {
	Deliver(source Source, accepted []string)
}

// SinkFunc 把函数适配成 Sink。
type SinkFunc func(source Source, accepted []string)

// Deliver 实现 Sink。
func (f SinkFunc) Deliver(source Source, accepted []string) { f(source, accepted) }

// Delivery 是一次 Sink 接收记录。
type Delivery struct {
	Source Source
	Paths  []string
}

// RecordingSink 是内存接收端：记录每次交付，供演示、测试与"误投放"审计
// （把实际交付路径回查权威规则，凡规则拒绝的路径都算误投放）。
type RecordingSink struct {
	mu         sync.Mutex
	deliveries []Delivery
}

// NewRecordingSink 建内存接收端。
func NewRecordingSink() *RecordingSink { return &RecordingSink{} }

// Deliver 记录一次交付（拷贝路径，防止调用方后续改写）。
func (s *RecordingSink) Deliver(source Source, paths []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.deliveries = append(s.deliveries, Delivery{Source: source, Paths: append([]string(nil), paths...)})
}

// Deliveries 返回交付记录副本。
func (s *RecordingSink) Deliveries() []Delivery {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Delivery, len(s.deliveries))
	for i, d := range s.deliveries {
		out[i] = Delivery{Source: d.Source, Paths: append([]string(nil), d.Paths...)}
	}
	return out
}

// Paths 扁平化返回所有已交付路径（按交付顺序）。
func (s *RecordingSink) Paths() []string {
	ds := s.Deliveries()
	n := 0
	for _, d := range ds {
		n += len(d.Paths)
	}
	out := make([]string, 0, n)
	for _, d := range ds {
		out = append(out, d.Paths...)
	}
	return out
}

// Count 返回已交付文件实例数。
func (s *RecordingSink) Count() int {
	n := 0
	for _, d := range s.Deliveries() {
		n += len(d.Paths)
	}
	return n
}

// Record 是一次投放经过 Pipeline 后的完整记录。
type Record struct {
	Seq       int
	Source    Source
	Paths     []string
	Verdict   *Verdict
	Delivered []string
}

// Pipeline 是所有投放面共用的唯一处理入口：同一 Rules、同一 Sink、
// 同一批判定函数。主窗口直接 Handle(SourceMainWindow, ...)，
// 托盘由 tray.DropController 调 Handle(SourceTrayIcon, ...)。
type Pipeline struct {
	mu      sync.Mutex
	rules   *Rules
	sink    Sink
	records []Record
	seq     int
}

// NewPipeline 建共用管线；rules 为 nil 时用默认规则，sink 为 nil 时只判定不交付。
func NewPipeline(rules *Rules, sink Sink) *Pipeline {
	if rules == nil {
		rules = DefaultRules()
	}
	return &Pipeline{rules: rules, sink: sink}
}

// Rules 返回管线使用的规则集。
func (p *Pipeline) Rules() *Rules { return p.rules }

// Handle 处理一整批路径：统一判定 → 只把 Accepted 交付给 Sink → 落记录。
// 一次调用对应一次投放（多选十文件也是一次调用、一批判定）。
func (p *Pipeline) Handle(source Source, paths []string) *Record {
	p.mu.Lock()
	defer p.mu.Unlock()

	v := p.rules.Parse(paths)
	var delivered []string
	if p.sink != nil && len(v.Accepted) > 0 {
		accepted := append([]string(nil), v.Accepted...)
		p.sink.Deliver(source, accepted)
		delivered = append(delivered, accepted...)
	}
	p.seq++
	rec := Record{
		Seq:       p.seq,
		Source:    source,
		Paths:     append([]string(nil), paths...),
		Verdict:   v,
		Delivered: delivered,
	}
	p.records = append(p.records, rec)
	return &rec
}

// Records 返回全部处理记录副本。
func (p *Pipeline) Records() []Record {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make([]Record, len(p.records))
	copy(out, p.records)
	return out
}
