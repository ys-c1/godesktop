// Package scale 判定缩放级别的像素精确性，并给出按缩放级别分桶的位图缓存。
//
// 模型：窗口按逻辑像素创建，位图按物理像素渲染，物理坐标 = 逻辑坐标 × Num/Den。
// 化简后 Den==1 时，任意整数逻辑坐标都落在整数物理像素上，误差为零；
// Den>1 时第 r 个采样点落在 r/Den 个像素处，与相邻物理像素混合。
package scale

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

var (
	// ErrBadLevel 表示缩放级别不是正有理数。
	ErrBadLevel = errors.New("缩放级别非法")
	// ErrBadSize 表示缓存条目缺少窗口标识或尺寸。
	ErrBadSize = errors.New("位图尺寸非法")
)

// Level 是化简后的精确缩放比 Num/Den。
type Level struct {
	Num, Den int
}

func gcd(a, b int) int {
	for b != 0 {
		a, b = b, a%b
	}
	return a
}

// New 建缩放级别并约分，num 与 den 都必须为正。
func New(num, den int) (Level, error) {
	if num <= 0 || den <= 0 {
		return Level{}, ErrBadLevel
	}
	g := gcd(num, den)
	return Level{Num: num / g, Den: den / g}, nil
}

// Percent 把百分数转成级别，例如 125 -> 5/4。
func Percent(p int) (Level, error) { return New(p, 100) }

// Parse 接受 "125%"、"1.25"、"1.5x" 三种写法。
// 十进制按字符串精确解析，不经过浮点，避免 0.1 之类的表示误差。
func Parse(s string) (Level, error) {
	s = strings.ToLower(strings.TrimSpace(s))
	s = strings.TrimSpace(strings.TrimSuffix(s, "x"))
	if s == "" {
		return Level{}, ErrBadLevel
	}
	if strings.HasSuffix(s, "%") {
		n, err := strconv.Atoi(strings.TrimSpace(strings.TrimSuffix(s, "%")))
		if err != nil {
			return Level{}, ErrBadLevel
		}
		return Percent(n)
	}
	return parseDecimal(s)
}

func parseDecimal(s string) (Level, error) {
	intPart, fracPart := s, ""
	if i := strings.IndexByte(s, '.'); i >= 0 {
		intPart, fracPart = s[:i], s[i+1:]
		if intPart == "" || fracPart == "" {
			return Level{}, ErrBadLevel
		}
	}
	if intPart == "-" || fracPart == "-" || strings.ContainsAny(intPart, "+-") {
		return Level{}, ErrBadLevel
	}
	n, err := strconv.Atoi(intPart + fracPart)
	if err != nil {
		return Level{}, ErrBadLevel
	}
	den := 1
	for range fracPart {
		den *= 10
	}
	return New(n, den)
}

// Integer 报告是否为整数比，即 Den==1。
func (l Level) Integer() bool { return l.Den == 1 }

// Safe 报告该级别能否保证整数逻辑坐标精度无损；等价于整数比。
func (l Level) Safe() bool { return l.Integer() }

// Exact 报告逻辑长度 logical 是否落在整数物理坐标上。
func (l Level) Exact(logical int) bool { return logical*l.Num%l.Den == 0 }

// Physical 返回逻辑长度对应的物理像素长度（向零截断）。
func (l Level) Physical(logical int) int { return logical * l.Num / l.Den }

// Residue 返回物理坐标的小数部分，分母为 Den，取值恒在 0..Den-1。
func (l Level) Residue(logical int) int {
	r := logical * l.Num % l.Den
	if r < 0 {
		r += l.Den
	}
	return r
}

// String 返回百分数形式；不能整除 100 的级别返回分数。
func (l Level) String() string {
	if l.Den == 1 {
		return fmt.Sprintf("%d%%", l.Num*100)
	}
	if 100%l.Den == 0 {
		return fmt.Sprintf("%d%%", l.Num*100/l.Den)
	}
	return fmt.Sprintf("%d/%d", l.Num, l.Den)
}

// Stats 是一个级别在一个 Den 周期内的采样统计。
type Stats struct {
	Period     int // 化简后的分母
	OffGrid    int // 落在非整数物理坐标的采样点数
	HalfMix    int // 恰为 50/50 混合的采样点数
	ForeignSum int // 各采样点外来像素权重之和（以 Period 为分母）
}

// Stats 统计 0..Den-1 上所有可能的采样相位；Den==1 时全部为零。
func (l Level) Stats() Stats {
	q := l.Den
	if q <= 0 {
		return Stats{}
	}
	s := Stats{Period: q}
	for r := 0; r < q; r++ {
		if r != 0 {
			s.OffGrid++
		}
		if r*2 == q {
			s.HalfMix++
		}
		m := r
		if q-r < m {
			m = q - r
		}
		s.ForeignSum += m
	}
	return s
}

// OffGridShare 返回非整数物理坐标的采样点占比，即 (Period-1)/Period。
func (s Stats) OffGridShare() float64 {
	if s.Period <= 0 {
		return 0
	}
	return float64(s.OffGrid) / float64(s.Period)
}

// HalfMixShare 返回 50/50 混合的采样点占比；Period>2 时远低于一半。
func (s Stats) HalfMixShare() float64 {
	if s.Period <= 0 {
		return 0
	}
	return float64(s.HalfMix) / float64(s.Period)
}

// MeanMix 返回平均外来像素权重，非整数级别都约为 0.25。
func (s Stats) MeanMix() float64 {
	if s.Period <= 0 {
		return 0
	}
	return float64(s.ForeignSum) / float64(s.Period*s.Period)
}

// MaxMix 返回最大外来像素权重：偶数分母为 0.5，奇数分母略低于 0.5。
func (s Stats) MaxMix() float64 {
	if s.Period <= 0 {
		return 0
	}
	if s.Period%2 == 0 {
		return 0.5
	}
	return float64(s.Period-1) / float64(2*s.Period)
}

// FullBlendMajority 报告是否有至少一半采样点处于 50/50 混合。
// 只有分母为 2 的级别（1.5×、2.5× 等）满足；它们也是模糊反馈最集中的档位。
func (s Stats) FullBlendMajority() bool { return s.HalfMix*2 >= s.Period }

// Ladder 生成 from..to（百分数，含端点）步长为 step 的档位表。
func Ladder(from, to, step int) ([]Level, error) {
	if from <= 0 || to < from || step <= 0 || (to-from)%step != 0 {
		return nil, ErrBadLevel
	}
	out := make([]Level, 0, (to-from)/step+1)
	for p := from; p <= to; p += step {
		l, err := Percent(p)
		if err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, nil
}

// DisplayLadder 返回 100%..250%、步长 25% 的 7 档显示缩放表，其中含 150%。
func DisplayLadder() []Level {
	out, _ := Ladder(100, 250, 25)
	return out
}

// Report 是一次级别分类的结果。
type Report struct {
	Levels  []Level
	Safe    []Level
	Outside []Level
}

// Classify 按整数比分出可用与不可用两类。
func Classify(levels []Level) Report {
	r := Report{Levels: append([]Level(nil), levels...)}
	for _, l := range r.Levels {
		if l.Safe() {
			r.Safe = append(r.Safe, l)
			continue
		}
		r.Outside = append(r.Outside, l)
	}
	return r
}

// SafeShare 返回可用级别在档位表中的占比。
func (r Report) SafeShare() float64 {
	if len(r.Levels) == 0 {
		return 0
	}
	return float64(len(r.Safe)) / float64(len(r.Levels))
}

// OutsideShare 返回不可用级别在档位表中的占比。
func (r Report) OutsideShare() float64 {
	if len(r.Levels) == 0 {
		return 0
	}
	return float64(len(r.Outside)) / float64(len(r.Levels))
}

func meanShare(levels []Level, f func(Stats) float64) float64 {
	if len(levels) == 0 {
		return 0
	}
	var sum float64
	for _, l := range levels {
		sum += f(l.Stats())
	}
	return sum / float64(len(levels))
}

// OutsideMeanOffGrid 返回不可用级别上非整数物理坐标的平均占比，口径为元素。
func (r Report) OutsideMeanOffGrid() float64 {
	return meanShare(r.Outside, Stats.OffGridShare)
}

// OutsideMeanMix 返回不可用级别上平均外来像素权重。
func (r Report) OutsideMeanMix() float64 { return meanShare(r.Outside, Stats.MeanMix) }

// OutsideRange 返回集合外级别按元素计模糊占比的最小值与最大值；集合为空时返回 (0,0)。
func (r Report) OutsideRange() (lo, hi float64) {
	if len(r.Outside) == 0 {
		return 0, 0
	}
	lo, hi = 1, 0
	for _, l := range r.Outside {
		v := l.Stats().OffGridShare()
		if v < lo {
			lo = v
		}
		if v > hi {
			hi = v
		}
	}
	return lo, hi
}

// BlurOf 返回单个级别按元素计的模糊占比；整数比为零。
func BlurOf(l Level) float64 { return l.Stats().OffGridShare() }

// UniformOffGrid 返回各档位等权使用时非整数物理坐标的平均占比，口径为元素。
func (r Report) UniformOffGrid() float64 {
	return meanShare(r.Levels, Stats.OffGridShare)
}

// WorstHalfMix 返回 50/50 混合占比最高的级别；并列时取档位表中靠前者。
func (r Report) WorstHalfMix() Level {
	var worst Level
	best := -1.0
	for _, l := range r.Levels {
		if s := l.Stats().HalfMixShare(); s > best {
			worst, best = l, s
		}
	}
	return worst
}

// Basis 是“算作模糊”的判定口径。
type Basis int

const (
	// AnyOffGrid 按会话计：该级别只要存在非整数物理坐标就算模糊。
	AnyOffGrid Basis = iota
	// FullBlendMajority 按会话计：至少一半采样点为 50/50 混合才算模糊，
	// 只命中分母为 2 的级别，对应“模糊集中在一倍五”的观测。
	FullBlendMajority
	// ElementWise 按元素计：返回非整数物理坐标的元素占比。
	ElementWise
)

// BlurShare 返回各档位等权使用时的模糊占比。
func (r Report) BlurShare(b Basis) float64 {
	switch b {
	case ElementWise:
		return r.UniformOffGrid()
	case FullBlendMajority:
		n := 0
		for _, l := range r.Levels {
			if l.Stats().FullBlendMajority() {
				n++
			}
		}
		if len(r.Levels) == 0 {
			return 0
		}
		return float64(n) / float64(len(r.Levels))
	default:
		return r.OutsideShare()
	}
}

// Compatible 报告两个级别之间的相对比例是否为整数（任一方向）。
// 多显示器跨屏拼合时只有整数相对比例不会引入插值。
func Compatible(a, b Level) bool {
	n := b.Num * a.Den
	d := b.Den * a.Num
	if n <= 0 || d <= 0 {
		return false
	}
	return n%d == 0 || d%n == 0
}

// Entry 是某个缩放级别下的一张位图；W、H 为逻辑像素。
type Entry struct {
	Level  Level
	ID     string
	W, H   int
	Bitmap string
}

// PhysicalW 返回位图的物理宽度（向零截断）。
func (e Entry) PhysicalW() int { return e.Level.Physical(e.W) }

// PhysicalH 返回位图的物理高度（向零截断）。
func (e Entry) PhysicalH() int { return e.Level.Physical(e.H) }

type cacheKey struct {
	level Level
	id    string
	w, h  int
}

// Cache 是位图缓存，按缩放级别分桶：键包含级别与逻辑尺寸。
// 不同级别即使算出同一个物理尺寸也不会命中，避免跨级别复用再次插值。
type Cache struct {
	m map[cacheKey]Entry
}

// NewCache 建空缓存。
func NewCache() *Cache { return &Cache{m: map[cacheKey]Entry{}} }

// Store 写入一条位图。级别必须为正，尺寸必须为正，窗口标识不能为空。
func (c *Cache) Store(e Entry) error {
	if e.Level.Num <= 0 || e.Level.Den <= 0 || e.W <= 0 || e.H <= 0 || e.ID == "" {
		return ErrBadSize
	}
	if c.m == nil {
		c.m = map[cacheKey]Entry{}
	}
	c.m[cacheKey{level: e.Level, id: e.ID, w: e.W, h: e.H}] = e
	return nil
}

// Get 只查当前级别的桶；跨级别一律未命中。
func (c *Cache) Get(level Level, id string, w, h int) (Entry, bool) {
	e, ok := c.m[cacheKey{level: level, id: id, w: w, h: h}]
	return e, ok
}

// Len 返回缓存条目数。
func (c *Cache) Len() int { return len(c.m) }
