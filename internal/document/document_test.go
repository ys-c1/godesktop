package document

import (
	"errors"
	"testing"

	"godesktop/internal/model"
)

// TestSelfWatchReproduces35Percent 复现旧方案：挂起窗口收不到文件事件，
// 残留全部落在挂起组，整体旧内容残留占比 35%。
func TestSelfWatchReproduces35Percent(t *testing.T) {
	fleet := DemoFleet()
	if len(fleet) != 20 {
		t.Fatalf("样本窗口数应为 20，实为 %d", len(fleet))
	}
	st := SelfWatch(fleet, DemoSaves())
	if st.VisibleTotal != 13 || st.SuspendedTotal != 7 {
		t.Fatalf("分组不对：%+v", st)
	}
	if st.VisibleStale != 0 {
		t.Fatalf("可见窗口各自监听应全部刷新，残留 %d", st.VisibleStale)
	}
	if st.SuspendedStale != 7 {
		t.Fatalf("挂起窗口应全部残留旧内容，实为 %d", st.SuspendedStale)
	}
	if got := st.Percent(); got != 35.0 {
		t.Fatalf("旧方案残留占比应为 35%%，实为 %v", got)
	}
}

// TestBroadcastMidStateSuspendedQueued 广播已发、挂起窗口未恢复的时点：
// 可见组零残留，挂起组 7 个全部残留（但事件已在队列里），占比 35%。
func TestBroadcastMidStateSuspendedQueued(t *testing.T) {
	h := BroadcastBeforeResume(DemoFleet(), DemoSaves())
	mid := h.Stats("")
	if mid.VisibleTotal != 13 || mid.VisibleStale != 0 {
		t.Fatalf("可见组应零残留：%+v", mid)
	}
	if mid.SuspendedTotal != 7 || mid.SuspendedStale != 7 {
		t.Fatalf("挂起组应 7 个全部停在旧版本：%+v", mid)
	}
	if mid.Percent() != 35.0 {
		t.Fatalf("挂起期间表面残留占比应为 35%%，实为 %v", mid.Percent())
	}
	// 与旧方案的本质区别：挂起窗口的广播没丢，队列里都存着。
	for _, s := range DemoFleet() {
		if !s.Suspended {
			continue
		}
		v, err := h.Window(s.WindowID)
		if err != nil {
			t.Fatal(err)
		}
		if v.Queued != 1 || v.Applied != 0 {
			t.Fatalf("挂起窗口应排队 1 条、未生效：%+v", v)
		}
	}
}

// TestBroadcastClearsAllStale 新方案：广播覆盖含挂起窗口的完整集合，
// 恢复可见后队列追平，组内组外残留都应为 0。
func TestBroadcastClearsAllStale(t *testing.T) {
	h, st := RunBroadcast(DemoFleet(), DemoSaves())
	if st.Stale() != 0 {
		t.Fatalf("广播方案不应有旧内容残留：%+v", st)
	}
	if st.Percent() != 0 {
		t.Fatalf("残留占比应为 0，实为 %v", st.Percent())
	}
	// 每个文档的最终版本都应追平到 1。
	for _, docID := range DemoSaves() {
		v, err := h.DocVersion(docID)
		if err != nil || v != 1 {
			t.Fatalf("文档 %s 版本不对：v=%d err=%v", docID, v, err)
		}
	}
}

// TestRecipientsIncludesSuspended 必须接收广播的集合 = 该文档频道上的
// 全部窗口，挂起窗口一个都不能少；集合外只含订阅其他文档的窗口。
func TestRecipientsIncludesSuspended(t *testing.T) {
	h, _ := RunBroadcast(DemoFleet(), DemoSaves())
	got := h.Recipients("doc-a")
	want := []string{"doc-a-w1", "doc-a-w2", "doc-a-w3", "doc-a-w4", "doc-a-w5", "doc-a-w6", "doc-a-w7", "doc-a-w8"}
	if len(got) != len(want) {
		t.Fatalf("doc-a 接收集合大小不对：%v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("接收集合不对，得到 %v 想要 %v", got, want)
		}
	}
	outside := h.Outside("doc-a")
	if len(outside) != 12 {
		t.Fatalf("集合外应为另外 12 个窗口，实为 %d", len(outside))
	}
	for _, id := range outside {
		v, err := h.Window(id)
		if err != nil || v.DocID == "doc-a" {
			t.Fatalf("集合外混入了 doc-a 的窗口：%s", id)
		}
	}
}

// TestVersionGateDropsStale 收到旧版本号直接丢弃，旧内容不能覆盖新内容。
func TestVersionGateDropsStale(t *testing.T) {
	h := NewHub()
	if err := h.OpenDoc("d1"); err != nil {
		t.Fatal(err)
	}
	if err := h.Bind("win1", "d1"); err != nil {
		t.Fatal(err)
	}
	ev1, err := h.Save("d1", "v1")
	if err != nil {
		t.Fatal(err)
	}
	ev2, err := h.Save("d1", "v2")
	if err != nil {
		t.Fatal(err)
	}
	before, _ := h.Window("win1")
	if before.Applied != 2 {
		t.Fatalf("窗口应已生效到版本 2，实为 %d", before.Applied)
	}
	// 乱序迟到的旧版本（v1）和同版本（v2）都必须被丢弃。
	if h.Replay("win1", ev1) {
		t.Fatal("旧版本号事件应被丢弃")
	}
	if h.Replay("win1", ev2) {
		t.Fatal("相同版本号事件应被丢弃")
	}
	after, _ := h.Window("win1")
	if after.Applied != 2 {
		t.Fatalf("被丢弃的事件不得改变已生效版本，实为 %d", after.Applied)
	}
	if h.Dropped() != 2 {
		t.Fatalf("丢弃计数应为 2，实为 %d", h.Dropped())
	}
}

// TestChannelIsolation 按文档分频道：一个文档的变更不惊动其他文档的窗口。
func TestChannelIsolation(t *testing.T) {
	h := NewHub()
	_ = h.OpenDoc("d1")
	_ = h.OpenDoc("d2")
	_ = h.Bind("w1", "d1")
	_ = h.Bind("w2", "d2")
	_, _ = h.Save("d1", "d1-content")
	v1, _ := h.Window("w1")
	v2, _ := h.Window("w2")
	if v1.Applied != 1 {
		t.Fatalf("d1 窗口应收到本频道广播到版本 1，实为 %d", v1.Applied)
	}
	if v2.Applied != 0 {
		t.Fatalf("d2 窗口不应被 d1 的变更惊动，版本应为 0，实为 %d", v2.Applied)
	}
	// 直接向 d2 窗口投 d1 频道的事件，频道不符被丢弃。
	if h.Replay("w2", Event{DocID: "d1", Version: 1, Content: "x"}) {
		t.Fatal("跨频道事件应被丢弃")
	}
	if h.Dropped() != 1 {
		t.Fatalf("跨频道丢弃计数应为 1，实为 %d", h.Dropped())
	}
}

// TestSuspendedQueuesThenCatchesUp 挂起窗口排队不生效，恢复可见按序追平，
// 恢复后无残留；队列中的过期事件同样过版本闸口。
func TestSuspendedQueuesThenCatchesUp(t *testing.T) {
	h := NewHub()
	_ = h.OpenDoc("d1")
	_ = h.Bind("w1", "d1")
	_ = h.Bind("w2", "d1")
	_ = h.SetState("w2", Suspended)
	_, _ = h.Save("d1", "a")
	_, _ = h.Save("d1", "b")
	queued, _ := h.Window("w2")
	if queued.Applied != 0 || queued.Queued != 2 {
		t.Fatalf("挂起窗口应排队 2 条且不生效，实为 %+v", queued)
	}
	if st := h.Stats("d1"); st.SuspendedStale != 1 {
		t.Fatalf("挂起期间应统计为 1 个残留，实为 %+v", st)
	}
	if err := h.SetState("w2", Visible); err != nil {
		t.Fatal(err)
	}
	caught, _ := h.Window("w2")
	if caught.Applied != 2 || caught.Queued != 0 {
		t.Fatalf("恢复后应追平到版本 2 且清空队列，实为 %+v", caught)
	}
	if st := h.Stats("d1"); st.Stale() != 0 {
		t.Fatalf("追平后不应有残留：%+v", st)
	}
}

// TestErrors 入参与对象存在性校验。
func TestErrors(t *testing.T) {
	h := NewHub()
	if err := h.OpenDoc(""); err == nil {
		t.Fatal("空文档标识应报错")
	}
	_ = h.OpenDoc("d1")
	if err := h.OpenDoc("d1"); err == nil {
		t.Fatal("重复登记文档应报错")
	}
	if err := h.Bind("w1", "missing"); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("绑定不存在的文档应返回 ErrNotFound，实为 %v", err)
	}
	_ = h.Bind("w1", "d1")
	if err := h.Bind("w1", "d1"); err == nil {
		t.Fatal("窗口重复绑定应报错")
	}
	if err := h.SetState("missing", Visible); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("切换不存在的窗口应返回 ErrNotFound，实为 %v", err)
	}
	if _, err := h.Save("missing", "x"); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("保存不存在的文档应返回 ErrNotFound，实为 %v", err)
	}
	if _, err := h.Window("missing"); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("查询不存在的窗口应返回 ErrNotFound，实为 %v", err)
	}
}
