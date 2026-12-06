package transfer

import (
	"fmt"
	"math"
)

// 题设与工程预算常量。前三个是题目给定的标定事实，其余是本方案显式
// 选定、可按部署环境调整的预算（全部集中在 Budget，不散落在逻辑里）。
const (
	// PayloadBytes 是插件单次上传的数据量：10 MiB。
	PayloadBytes uint64 = 10 << 20

	// WholePeakBytes 是旧通道整包读入时接收进程的峰值：1 GiB（事故实测口径）。
	WholePeakBytes uint64 = 1 << 30

	// ObservedSpeedup 是整包版与分片版并排测得的内存峰值倍数：20。
	ObservedSpeedup = 20.0

	// DefaultBaselineBytes 是接收进程基线（Go runtime + 桌面骨架）的预算取值。
	DefaultBaselineBytes uint64 = 16 << 20

	// MapEntryOverheadBytes 是按片号缓存时每个 map 条目的保守开销。
	MapEntryOverheadBytes uint64 = 256

	// DefaultCopyFactor 是单片接收路径上共存的“片大小级”缓冲数：
	// 入站帧缓冲 + 入重组表的拷贝，故 a=2。
	DefaultCopyFactor uint64 = 2

	// DefaultHeaderOverheadMax 限制单帧头部占帧长比例不超过 2%。
	DefaultHeaderOverheadMax = 0.02

	// DefaultRTTBudget 是一次 10 MiB 传输可接受的逐片请求-往返上限。
	// 它恰好让下限端点 64 KiB 取满 160 次往返。
	DefaultRTTBudget uint64 = 160

	// DefaultMemIncrementBudget 是“单次可承受的内存增量” M：
	// 处理一个分片帧允许引入的存活字节增量上限（4 MiB）。
	// 对照事故中单个整包事件把进程推到 1 GiB，这里把单事件增量压到
	// 其 1/256，为头部/拷贝/分配器余量留足空间。
	DefaultMemIncrementBudget uint64 = 4 << 20

	// LowEndpoint / HighEndpoint 是划出来的推荐区间两端（二进制整值）。
	LowEndpoint  uint64 = 64 << 10 // 64 KiB
	HighEndpoint uint64 = 1 << 20  // 1 MiB
	// DefaultChunkSize 是带内推荐默认片大小（区间几何中点附近）。
	DefaultChunkSize = 256 << 10 // 256 KiB
)

// Budget 是推导分片阈值区间的全部输入。
type Budget struct {
	PayloadBytes       uint64
	WholePeakBytes     uint64
	ObservedSpeedup    float64
	BaselineBytes      uint64
	MapEntryBytes      uint64
	HeaderBytes        uint64
	CopyFactor         uint64
	HeaderOverheadMax  float64
	RTTBudget          uint64
	MemIncrementBudget uint64
}

// DefaultBudget 返回题目场景下的标准预算。
func DefaultBudget() Budget {
	return Budget{
		PayloadBytes:       PayloadBytes,
		WholePeakBytes:     WholePeakBytes,
		ObservedSpeedup:    ObservedSpeedup,
		BaselineBytes:      DefaultBaselineBytes,
		MapEntryBytes:      MapEntryOverheadBytes,
		HeaderBytes:        HeaderSize,
		CopyFactor:         DefaultCopyFactor,
		HeaderOverheadMax:  DefaultHeaderOverheadMax,
		RTTBudget:          DefaultRTTBudget,
		MemIncrementBudget: DefaultMemIncrementBudget,
	}
}

func ceilDiv(a, b uint64) uint64 {
	if b == 0 {
		return 0
	}
	return (a + b - 1) / b
}

// ceilPow2 返回不小于 x 的最小 2 的幂（x>=1）。
func ceilPow2(x uint64) uint64 {
	if x == 0 {
		return 1
	}
	p := uint64(1)
	for p < x {
		p <<= 1
	}
	return p
}

// floorPow2 返回不大于 x 的最大 2 的幂。
func floorPow2(x uint64) uint64 {
	p := ceilPow2(x)
	if p == x {
		return p
	}
	return p >> 1
}

// RangePlan 是阈值区间的推导结果。
//
// 设片大小为 C：
//
//	下界（效率约束）：
//	  往返约束  N=ceil(S/C) <= R_max  =>  C >= ceil(S/R_max)      = CFromRTT
//	  开销约束  H/(C+H) <= eta         =>  C >= ceil(H(1-eta)/eta) = CFromHeader
//	上界（内存证明）：
//	  题述必要条件：C < M（单片净荷本身就是一次内存增量）=> CHardUpper=M 为严格界
//	  计入副本：a*C + H <= M          =>  C <= floor((M-H)/a)    = CEngUpper
//
// 再落到 2 的幂调参网格，得到推荐带 [GridLow, GridHigh]，
// 即核对用的两个端点 LowEndpoint=64KiB、HighEndpoint=1MiB。
type RangePlan struct {
	Budget Budget

	// 标定锚点：分片版并排峰值 = 整包峰值 / 20。
	ChunkedRefPeak uint64

	CFromRTT    uint64 // 往返约束给出的连续下界
	CFromHeader uint64 // 头部开销约束给出的连续下界
	CLower      uint64 // max(CFromRTT, CFromHeader)
	CHardUpper  uint64 // M：题述严格上界 C < M
	CEngUpper   uint64 // 计入拷贝系数的工程上界
	GridLow     uint64 // 不小于 CLower 的最小 2 的幂
	GridHigh    uint64 // 不大于 CEngUpper 的最大 2 的幂
	Low         EndpointStat
	High        EndpointStat
	Compare     EndpointComparison
}

// EndpointStat 是某个片大小下的峰值与往返核算。
type EndpointStat struct {
	ChunkSize uint64
	Chunks    uint64 // ceil(S/C)

	// LosslessRTT 是无损有序通道上、逐片请求-响应配对的往返次数，等于 Chunks。
	LosslessRTT uint64

	// EventIncrement 是单片到达引入的内存增量估算 a*C + H。
	EventIncrement uint64

	// ProtocolPeak 是协议侧确定性存活峰值：重组缓存 S 与拼包输出 S 共存 = 2S。
	ProtocolPeak uint64

	// AccountedPeak 是含进程基线与 map 条目开销的核算峰值 B + 2S + o*N。
	AccountedPeak uint64

	// HeaderWireBytes 是所有帧头的总线上字节 N*H。
	HeaderWireBytes uint64
	// WireTotal 是净荷加帧头的总线上字节 S + N*H。
	WireTotal uint64
	// HeaderShare 是帧头占总线上字节的比例。
	HeaderShare float64
}

// EndpointComparison 是区间两端的差值核对。
type EndpointComparison struct {
	RTTDelta           uint64 // Low.LosslessRTT - High.LosslessRTT（低端多出来的往返）
	RTTFactor          float64
	EventDeltaBytes    int64 // High.EventIncrement - Low.EventIncrement（高端单事件增量多出）
	EventFactor        float64
	PeakDeltaBytes     int64 // Low.AccountedPeak - High.AccountedPeak（低端因条目多而略高）
	LowSpeedupVsWhole  float64
	HighSpeedupVsWhole float64
	AnchorSpeedup      float64 // WholePeak / ChunkedRefPeak，应等于标定的 20
}

// DeriveRange 按预算推导区间并计算两端点统计。
func DeriveRange(b Budget) *RangePlan {
	if b.PayloadBytes == 0 {
		b.PayloadBytes = PayloadBytes
	}
	if b.WholePeakBytes == 0 {
		b.WholePeakBytes = WholePeakBytes
	}
	if b.ObservedSpeedup == 0 {
		b.ObservedSpeedup = ObservedSpeedup
	}
	if b.BaselineBytes == 0 {
		b.BaselineBytes = DefaultBaselineBytes
	}
	if b.MapEntryBytes == 0 {
		b.MapEntryBytes = MapEntryOverheadBytes
	}
	if b.HeaderBytes == 0 {
		b.HeaderBytes = HeaderSize
	}
	if b.CopyFactor == 0 {
		b.CopyFactor = DefaultCopyFactor
	}
	if b.HeaderOverheadMax <= 0 {
		b.HeaderOverheadMax = DefaultHeaderOverheadMax
	}
	if b.RTTBudget == 0 {
		b.RTTBudget = DefaultRTTBudget
	}
	if b.MemIncrementBudget == 0 {
		b.MemIncrementBudget = DefaultMemIncrementBudget
	}

	refPeak := uint64(math.Round(float64(b.WholePeakBytes) / b.ObservedSpeedup))

	cFromRTT := ceilDiv(b.PayloadBytes, b.RTTBudget)
	// H/(C+H) <= eta  =>  C >= H*(1-eta)/eta
	cFromHeader := uint64(math.Ceil(float64(b.HeaderBytes) * (1 - b.HeaderOverheadMax) / b.HeaderOverheadMax))
	cLower := cFromRTT
	if cFromHeader > cLower {
		cLower = cFromHeader
	}
	cHardUpper := b.MemIncrementBudget // 严格 C < M
	cEngUpper := (b.MemIncrementBudget - b.HeaderBytes) / b.CopyFactor

	gridLow := ceilPow2(cLower)
	gridHigh := floorPow2(cEngUpper)
	if gridHigh < gridLow {
		gridHigh = gridLow
	}

	p := &RangePlan{
		Budget:         b,
		ChunkedRefPeak: refPeak,
		CFromRTT:       cFromRTT,
		CFromHeader:    cFromHeader,
		CLower:         cLower,
		CHardUpper:     cHardUpper,
		CEngUpper:      cEngUpper,
		GridLow:        gridLow,
		GridHigh:       gridHigh,
		Low:            StatAt(b, gridLow),
		High:           StatAt(b, gridHigh),
	}
	p.Compare = EndpointComparison{
		RTTDelta:           p.Low.LosslessRTT - p.High.LosslessRTT,
		RTTFactor:          float64(p.Low.LosslessRTT) / float64(p.High.LosslessRTT),
		EventDeltaBytes:    int64(p.High.EventIncrement) - int64(p.Low.EventIncrement),
		EventFactor:        float64(p.High.EventIncrement) / float64(p.Low.EventIncrement),
		PeakDeltaBytes:     int64(p.Low.AccountedPeak) - int64(p.High.AccountedPeak),
		LowSpeedupVsWhole:  float64(b.WholePeakBytes) / float64(p.Low.AccountedPeak),
		HighSpeedupVsWhole: float64(b.WholePeakBytes) / float64(p.High.AccountedPeak),
		AnchorSpeedup:      float64(b.WholePeakBytes) / float64(refPeak),
	}
	return p
}

// DefaultRange 返回题目场景的标准区间计划。
func DefaultRange() *RangePlan { return DeriveRange(DefaultBudget()) }

// StatAt 核算指定片大小下的片数、往返与内存峰值。
func StatAt(b Budget, chunkSize uint64) EndpointStat {
	n := ChunkCount(b.PayloadBytes, uint32(chunkSize))
	headerWire := uint64(n) * b.HeaderBytes
	wireTotal := b.PayloadBytes + headerWire
	event := b.CopyFactor*chunkSize + b.HeaderBytes
	protocolPeak := 2 * b.PayloadBytes
	accounted := b.BaselineBytes + protocolPeak + uint64(n)*b.MapEntryBytes
	share := 0.0
	if wireTotal > 0 {
		share = float64(headerWire) / float64(wireTotal)
	}
	return EndpointStat{
		ChunkSize:       chunkSize,
		Chunks:          uint64(n),
		LosslessRTT:     uint64(n),
		EventIncrement:  event,
		ProtocolPeak:    protocolPeak,
		AccountedPeak:   accounted,
		HeaderWireBytes: headerWire,
		WireTotal:       wireTotal,
		HeaderShare:     share,
	}
}

// Verify 复核区间满足全部约束，供测试与核对命令调用。
func (p *RangePlan) Verify() error {
	if p.Low.ChunkSize < p.CLower {
		return fmt.Errorf("低端点 %d 低于效率下界 %d", p.Low.ChunkSize, p.CLower)
	}
	if p.High.ChunkSize >= p.CHardUpper {
		return fmt.Errorf("高端点 %d 不满足严格内存证明 C < M=%d", p.High.ChunkSize, p.CHardUpper)
	}
	if p.Budget.CopyFactor*p.High.ChunkSize+p.Budget.HeaderBytes > p.Budget.MemIncrementBudget {
		return fmt.Errorf("高端点计入副本后超出单次内存增量预算")
	}
	if p.Low.LosslessRTT > p.Budget.RTTBudget {
		return fmt.Errorf("低端点往返 %d 超过预算 %d", p.Low.LosslessRTT, p.Budget.RTTBudget)
	}
	if p.Low.ChunkSize > p.High.ChunkSize {
		return fmt.Errorf("区间端点倒置")
	}
	return nil
}

// SensitivityRow 是不同内存增量预算下的区间顶端变化，用于说明上界由内存约束决定。
type SensitivityRow struct {
	MemBudget uint64
	GridHigh  uint64
	HighRTT   uint64
	HighEvent uint64
}

// Sensitivity 扫描若干 M 预算，返回区间高端与对应往返/事件增量。
func Sensitivity(b Budget, budgets ...uint64) []SensitivityRow {
	rows := make([]SensitivityRow, 0, len(budgets))
	for _, m := range budgets {
		b2 := b
		b2.MemIncrementBudget = m
		r := DeriveRange(b2)
		rows = append(rows, SensitivityRow{
			MemBudget: m,
			GridHigh:  r.GridHigh,
			HighRTT:   r.High.LosslessRTT,
			HighEvent: r.High.EventIncrement,
		})
	}
	return rows
}
