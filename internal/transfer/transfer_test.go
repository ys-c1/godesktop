package transfer

import (
	"bytes"
	"errors"
	"math"
	"testing"
)

func mustEncode(t *testing.T, f *Frame) []byte {
	t.Helper()
	b, err := Encode(f)
	if err != nil {
		t.Fatalf("Encode 失败: %v", err)
	}
	return b
}

func TestHeaderCarriesChunkSizeAndRoundTrip(t *testing.T) {
	payload := bytes.Repeat([]byte("A"), 4096)
	b := mustEncode(t, &Frame{
		Type: FrameData, TransferID: 7, TotalBytes: 4096,
		ChunkSize: 4096, Index: 0, TotalChunks: 1, Payload: payload,
	})
	if len(b) != HeaderSize+len(payload) {
		t.Fatalf("帧长应为 %d，实为 %d", HeaderSize+len(payload), len(b))
	}
	if b[0] != 'G' || b[1] != 'C' || b[2] != 'H' || b[3] != '1' {
		t.Fatalf("魔数错误: %q", b[:4])
	}
	// 片大小固定写在头部偏移 24..27（小端）。
	if got := uint32(b[24]) | uint32(b[25])<<8 | uint32(b[26])<<16 | uint32(b[27])<<24; got != 4096 {
		t.Fatalf("头部片大小字段应为 4096，实为 %d", got)
	}
	f, err := Decode(b)
	if err != nil {
		t.Fatalf("Decode 失败: %v", err)
	}
	if f.ChunkSize != 4096 || f.Index != 0 || f.TotalChunks != 1 || f.TransferID != 7 {
		t.Fatalf("头部字段往返不一致: %+v", f)
	}
	if !bytes.Equal(f.Payload, payload) {
		t.Fatal("载荷往返不一致")
	}
}

func TestDecodeRejectsBadMagicLengthAndCRC(t *testing.T) {
	b := mustEncode(t, &Frame{
		Type: FrameData, TransferID: 1, TotalBytes: 10, ChunkSize: 10,
		Index: 0, TotalChunks: 1, Payload: []byte("0123456789"),
	})
	if _, err := Decode(b[:HeaderSize-1]); !errors.Is(err, ErrBadFrame) {
		t.Fatalf("过短帧应报 ErrBadFrame，实为 %v", err)
	}
	badMagic := append([]byte(nil), b...)
	badMagic[0] = 'X'
	if _, err := Decode(badMagic); !errors.Is(err, ErrBadFrame) {
		t.Fatalf("坏魔数应报 ErrBadFrame，实为 %v", err)
	}
	corrupt := append([]byte(nil), b...)
	corrupt[HeaderSize+3] ^= 0xFF
	if _, err := Decode(corrupt); !errors.Is(err, ErrChecksum) {
		t.Fatalf("载荷翻转应报 ErrChecksum，实为 %v", err)
	}
	hdrCorrupt := append([]byte(nil), b...)
	hdrCorrupt[24] ^= 0xFF // 篡改头部 ChunkSize 字段
	if _, err := Decode(hdrCorrupt); !errors.Is(err, ErrChecksum) {
		t.Fatalf("头部翻转应被头部 CRC 拦截报 ErrChecksum，实为 %v", err)
	}
}

func TestChunkCountsAndLastPiece(t *testing.T) {
	S := PayloadBytes
	cases := []struct {
		c    uint32
		want uint32
	}{
		{64 << 10, 160},
		{256 << 10, 40},
		{512 << 10, 20},
		{1 << 20, 10},
	}
	for _, tc := range cases {
		if got := ChunkCount(S, tc.c); got != tc.want {
			t.Fatalf("C=%d 片数应为 %d，实为 %d", tc.c, tc.want, got)
		}
	}
	// 非整除：10MiB+1，C=1MiB → 11 片，末片 1 字节。
	if got := ChunkCount(S+1, 1<<20); got != 11 {
		t.Fatalf("非整除片数应为 11，实为 %d", got)
	}
	if n := ChunkLength(S+1, 1<<20, 10); n != 1 {
		t.Fatalf("末片长度应为 1，实为 %d", n)
	}
	if n := ChunkLength(S, 64<<10, 159); n != 64<<10 {
		t.Fatalf("整除时末片应满长，实为 %d", n)
	}
}

func TestReassembleOutOfOrderAndDuplicate(t *testing.T) {
	payload := bytes.Repeat([]byte{0xAB}, 100000)
	const C = 4096
	sender, err := NewSender(99, payload, C)
	if err != nil {
		t.Fatal(err)
	}
	meter := &Meter{}
	recv, err := NewReassembler(99, uint64(len(payload)), sender.ChunkSize(), sender.TotalChunks(), meter)
	if err != nil {
		t.Fatal(err)
	}
	n := int(sender.TotalChunks())
	// 确定性乱序：逆序投喂，再把 0 号片重复投一次。
	var frames [][]byte
	for i := n - 1; i >= 0; i-- {
		fr, err := sender.Frame(uint32(i), false)
		if err != nil {
			t.Fatal(err)
		}
		frames = append(frames, fr)
	}
	for _, b := range frames {
		f, err := Decode(b)
		if err != nil {
			t.Fatal(err)
		}
		if err := recv.Add(f); err != nil {
			t.Fatalf("乱序 Add 失败: %v", err)
		}
	}
	dup, _ := sender.Frame(0, false)
	df, _ := Decode(dup)
	if err := recv.Add(df); err != nil {
		t.Fatalf("重复片应幂等: %v", err)
	}
	if recv.ReceivedCount() != n {
		t.Fatalf("去重后应缓存 %d 片，实为 %d", n, recv.ReceivedCount())
	}
	if miss := recv.Missing(); len(miss) != 0 {
		t.Fatalf("不应有缺片，缺 %v", miss)
	}
	out, err := recv.Assemble()
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(out, payload) {
		t.Fatal("乱序重组结果与原载荷不一致")
	}
	// 缓存 S + 拼包输出 S 共存，记账高水位应为 2S。
	if peak := meter.Peak(); peak != 2*uint64(len(payload)) {
		t.Fatalf("记账峰值应为 %d，实为 %d", 2*len(payload), peak)
	}
}

func TestReassemblerValidatesHeaderAndIndex(t *testing.T) {
	payload := make([]byte, 1000)
	sender, err := NewSender(1, payload, 256)
	if err != nil {
		t.Fatal(err)
	}
	recv, err := NewReassembler(1, 1000, sender.ChunkSize(), sender.TotalChunks(), nil)
	if err != nil {
		t.Fatal(err)
	}
	// 用不同片大小的发送方帧喂入 → 头部不一致。
	other, err := NewSender(1, payload, 512)
	if err != nil {
		t.Fatal(err)
	}
	ob, _ := other.Frame(0, false)
	of, _ := Decode(ob)
	if err := recv.Add(of); !errors.Is(err, ErrHeaderMismatch) {
		t.Fatalf("片大小不一致应报 ErrHeaderMismatch，实为 %v", err)
	}
	// 越界片号：直接构造内存帧（线上 Encode 本身也会拦越界）。
	bad := &Frame{
		Type: FrameData, TransferID: 1, TotalBytes: 1000, ChunkSize: 256,
		Index: 99, TotalChunks: sender.TotalChunks(), Payload: make([]byte, 256),
	}
	if err := recv.Add(bad); !errors.Is(err, ErrIndexRange) {
		t.Fatalf("越界片号应报 ErrIndexRange，实为 %v", err)
	}
	// 未齐拼接。
	if _, err := recv.Assemble(); !errors.Is(err, ErrIncomplete) {
		t.Fatalf("未齐应报 ErrIncomplete，实为 %v", err)
	}
}

func TestNACKEncodeDecode(t *testing.T) {
	b, err := EncodeNACK(5, 100, 32, 4, []uint32{3, 0, 2})
	if err != nil {
		t.Fatal(err)
	}
	id, missing, err := DecodeNACK(b)
	if err != nil {
		t.Fatal(err)
	}
	if id != 5 || len(missing) != 3 || missing[0] != 3 || missing[1] != 0 || missing[2] != 2 {
		t.Fatalf("NACK 往返错误: id=%d missing=%v", id, missing)
	}
	empty, err := EncodeNACK(5, 100, 32, 4, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, m, err := DecodeNACK(empty); err != nil || len(m) != 0 {
		t.Fatalf("空 NACK 应解析为空列表: m=%v err=%v", m, err)
	}
	bad := append([]byte(nil), b...)
	bad[HeaderSize+1] = 0x01 // 破坏 4 字节对齐长度
	if _, _, err := DecodeNACK(bad); err == nil {
		t.Fatal("非 4 倍数 NACK 载荷应报错")
	}
}

func TestRunLoopbackLosslessAtBothEndpoints(t *testing.T) {
	payload := bytes.Repeat([]byte("plugindata"), int(PayloadBytes/10)) // 10 字节 × 1048576 = 正好 10 MiB
	if uint64(len(payload)) != PayloadBytes {
		t.Fatalf("测试载荷长度 %d != 10MiB", len(payload))
	}
	for _, c := range []int{int(LowEndpoint), int(HighEndpoint)} {
		out, st, recv, err := RunLoopback(100, payload, c, nil, 8)
		if err != nil {
			t.Fatalf("C=%d 传输失败: %v", c, err)
		}
		if !st.Complete {
			t.Fatalf("C=%d 应完成", c)
		}
		if !bytes.Equal(out, payload) {
			t.Fatalf("C=%d 重组内容不一致", c)
		}
		wantN := int(ChunkCount(PayloadBytes, uint32(c)))
		if st.FirstSweepFrames != wantN || st.DataFramesSent != wantN {
			t.Fatalf("C=%d 首发/发送帧数应为 %d，实为 first=%d sent=%d", c, wantN, st.FirstSweepFrames, st.DataFramesSent)
		}
		if st.RetransmitFrames != 0 || st.NACKRounds != 0 {
			t.Fatalf("无损路径不应重发/NACK: retrans=%d nackRounds=%d", st.RetransmitFrames, st.NACKRounds)
		}
		if st.MeterPeak != 2*PayloadBytes {
			t.Fatalf("C=%d 记账峰值应为 2S=%d，实为 %d", c, 2*PayloadBytes, st.MeterPeak)
		}
		if recv.ReceivedCount() != wantN {
			t.Fatalf("C=%d 缓存片数 %d != %d", c, recv.ReceivedCount(), wantN)
		}
	}
}

func TestRunLoopbackNACKRecovery(t *testing.T) {
	payload := bytes.Repeat([]byte{0x7F}, 4*(256<<10)) // 1 MiB，C=256KiB → 4 片
	// 首轮丢 1、3 号各一次，重发时脚本额度已耗尽。
	script := NewDropScript(map[uint32]int{1: 1, 3: 1})
	out, st, _, err := RunLoopback(200, payload, 256<<10, script, 8)
	if err != nil {
		t.Fatalf("NACK 恢复失败: %v", err)
	}
	if !bytes.Equal(out, payload) {
		t.Fatal("恢复后内容不一致")
	}
	if st.DroppedFrames != 2 {
		t.Fatalf("应注入丢弃 2 帧，实为 %d", st.DroppedFrames)
	}
	if st.NACKRounds != 1 {
		t.Fatalf("应只有 1 个 NACK 收敛轮，实为 %d", st.NACKRounds)
	}
	if st.RetransmitFrames != 2 {
		t.Fatalf("应重发 2 片，实为 %d", st.RetransmitFrames)
	}
	if st.DataFramesSent != 6 {
		t.Fatalf("累计数据帧应为 4+2=6，实为 %d", st.DataFramesSent)
	}
}

func TestRunLoopbackMultiRoundNACK(t *testing.T) {
	payload := make([]byte, 3*(256<<10)) // 3 片
	// 2 号片连续丢两次：需要两轮 NACK 才收敛。
	script := NewDropScript(map[uint32]int{2: 2})
	out, st, _, err := RunLoopback(201, payload, 256<<10, script, 8)
	if err != nil {
		t.Fatalf("多轮 NACK 恢复失败: %v", err)
	}
	if !bytes.Equal(out, payload) {
		t.Fatal("多轮恢复后内容不一致")
	}
	if st.NACKRounds != 2 || st.RetransmitFrames != 2 || st.DroppedFrames != 2 {
		t.Fatalf("计数错误: nack=%d retrans=%d dropped=%d", st.NACKRounds, st.RetransmitFrames, st.DroppedFrames)
	}
}

func TestRunLoopbackExhaustedRounds(t *testing.T) {
	payload := make([]byte, 2*(256<<10))
	script := NewDropScript(map[uint32]int{1: 99}) // 1 号永远丢
	_, st, _, err := RunLoopback(202, payload, 256<<10, script, 2)
	if !errors.Is(err, ErrIncomplete) {
		t.Fatalf("超轮数应报 ErrIncomplete，实为 %v", err)
	}
	if st.Complete {
		t.Fatal("不应标记完成")
	}
}

func TestDefaultRangeEndpointNumbers(t *testing.T) {
	p := DefaultRange()
	if err := p.Verify(); err != nil {
		t.Fatalf("区间不满足约束: %v", err)
	}
	if p.GridLow != LowEndpoint || p.GridHigh != HighEndpoint {
		t.Fatalf("推荐端点应为 %d/%d，实为 %d/%d", LowEndpoint, HighEndpoint, p.GridLow, p.GridHigh)
	}
	// 连续推导量。
	if p.CFromRTT != 64<<10 {
		t.Fatalf("往返下界 CFromRTT 应为 64KiB，实为 %d", p.CFromRTT)
	}
	if p.CHardUpper != DefaultMemIncrementBudget {
		t.Fatalf("严格内存上界应为 M=%d", p.CHardUpper)
	}
	// 两端点片数与往返。
	if p.Low.Chunks != 160 || p.Low.LosslessRTT != 160 {
		t.Fatalf("低端点应为 160 片/160 往返，实为 %+v", p.Low)
	}
	if p.High.Chunks != 10 || p.High.LosslessRTT != 10 {
		t.Fatalf("高端点应为 10 片/10 往返，实为 %+v", p.High)
	}
	c := p.Compare
	if c.RTTDelta != 150 {
		t.Fatalf("往返差值应为 150，实为 %d", c.RTTDelta)
	}
	if c.RTTFactor != 16 {
		t.Fatalf("往返倍数应为 16，实为 %v", c.RTTFactor)
	}
	// 单事件内存增量 a*C+H。
	if p.Low.EventIncrement != 2*64<<10+HeaderSize {
		t.Fatalf("低端事件增量应为 %d，实为 %d", 2*64<<10+HeaderSize, p.Low.EventIncrement)
	}
	if p.High.EventIncrement != 2*1<<20+HeaderSize {
		t.Fatalf("高端事件增量应为 %d，实为 %d", 2*1<<20+HeaderSize, p.High.EventIncrement)
	}
	if c.EventDeltaBytes != int64(2*(1<<20-64<<10)) {
		t.Fatalf("事件增量差应为 %d，实为 %d", 2*(1<<20-64<<10), c.EventDeltaBytes)
	}
	if math.Abs(c.EventFactor-16) > 0.01 {
		t.Fatalf("事件增量倍数应≈16，实为 %v", c.EventFactor)
	}
	// 总核算峰值的差值只来自 map 条目数 o*(160-10)。
	if c.PeakDeltaBytes != int64(MapEntryOverheadBytes*150) {
		t.Fatalf("总峰值差应为 %d，实为 %d", MapEntryOverheadBytes*150, c.PeakDeltaBytes)
	}
	// 题给 20 倍标定锚点。
	if math.Abs(c.AnchorSpeedup-ObservedSpeedup) > 1e-6 {
		t.Fatalf("锚点倍数应为 20，实为 %v", c.AnchorSpeedup)
	}
	if p.ChunkedRefPeak != uint64(math.Round(float64(WholePeakBytes)/20)) {
		t.Fatalf("分片参考峰值计算错误: %d", p.ChunkedRefPeak)
	}
	// 严格证明：两个端点的 C 都必须小于单次可承受增量 M。
	if !(p.Low.ChunkSize < p.CHardUpper && p.High.ChunkSize < p.CHardUpper) {
		t.Fatal("端点不满足 C < M 的严格证明")
	}
}

func TestSensitivityToMemoryBudget(t *testing.T) {
	rows := Sensitivity(DefaultBudget(), 1<<20, 2<<20, 4<<20, 8<<20)
	want := []struct {
		top uint64
		rtt uint64
	}{
		{256 << 10, 40}, // M=1MiB
		{512 << 10, 20}, // M=2MiB
		{1 << 20, 10},   // M=4MiB
		{2 << 20, 5},    // M=8MiB
	}
	if len(rows) != len(want) {
		t.Fatalf("敏感性行数 %d != %d", len(rows), len(want))
	}
	for i, w := range want {
		if rows[i].GridHigh != w.top || rows[i].HighRTT != w.rtt {
			t.Fatalf("M=%d 应得顶端 %d/往返 %d，实为 %d/%d", rows[i].MemBudget, w.top, w.rtt, rows[i].GridHigh, rows[i].HighRTT)
		}
	}
}

func TestConfigValidation(t *testing.T) {
	if err := ValidateConfig(Config{ChunkSize: 0, MaxRounds: 3}); err == nil {
		t.Fatal("ChunkSize=0 应报错")
	}
	if err := ValidateConfig(Config{ChunkSize: 1024, MaxRounds: 0}); err == nil {
		t.Fatal("MaxRounds=0 应报错")
	}
	if err := ValidateConfig(DefaultConfig()); err != nil {
		t.Fatalf("默认配置应合法: %v", err)
	}
}

// fakeCall 把 CallFunc 直接接到 IPCServer.Handle，模拟同形请求-响应通道，
// 并统计调用次数（即往返次数）。
func TestRunOverIPCWithServerAndCountedCalls(t *testing.T) {
	srv := NewIPCServer()
	calls := 0
	call := func(channel, payload string) (string, error) {
		if channel != "plugin.chunk" {
			t.Fatalf("通道名错误: %s", channel)
		}
		calls++
		return srv.Handle(payload)
	}
	for _, c := range []int{int(LowEndpoint), int(HighEndpoint)} {
		calls = 0
		srv.Release(777)
		p := bytes.Repeat([]byte("ipc-chunk-"), int(PayloadBytes/10)) // 前缀 10 字节 × 1048576 = 正好 10 MiB
		res, err := RunOverIPC(call, "plugin.chunk", 777, p, Config{ChunkSize: c, MaxRounds: 8})
		if err != nil {
			t.Fatalf("C=%d IPC 传输失败: %v", c, err)
		}
		if !res.Complete {
			t.Fatalf("C=%d 应完成", c)
		}
		wantCalls := int(ChunkCount(PayloadBytes, uint32(c)))
		if calls != wantCalls || res.Calls != wantCalls || res.DataCalls != wantCalls {
			t.Fatalf("C=%d 往返次数应为 %d，实为 calls=%d res=%+v", c, wantCalls, calls, res)
		}
		if res.Polls != 0 || res.RetransCalls != 0 {
			t.Fatalf("无损有序 IPC 不应有对账/重发: %+v", res)
		}
		out, ok := srv.Result(777)
		if !ok || !bytes.Equal(out, p) {
			t.Fatalf("C=%d 服务端结果不一致 ok=%v", c, ok)
		}
		if peak := srv.Meter(777).Peak(); peak != 2*PayloadBytes {
			t.Fatalf("C=%d 服务端记账峰值应为 2S，实为 %d", c, peak)
		}
		srv.Release(777)
	}
}

func BenchmarkRunLoopback64K(b *testing.B) {
	payload := make([]byte, PayloadBytes)
	b.SetBytes(int64(len(payload)))
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		out, _, _, err := RunLoopback(1, payload, int(LowEndpoint), nil, 8)
		if err != nil || len(out) != int(PayloadBytes) {
			b.Fatalf("bench 失败: %v", err)
		}
	}
}

func BenchmarkRunLoopback1M(b *testing.B) {
	payload := make([]byte, PayloadBytes)
	b.SetBytes(int64(len(payload)))
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		out, _, _, err := RunLoopback(1, payload, int(HighEndpoint), nil, 8)
		if err != nil || len(out) != int(PayloadBytes) {
			b.Fatalf("bench 失败: %v", err)
		}
	}
}
