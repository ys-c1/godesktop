package tray

import (
	"sync"
	"testing"
)

func TestPublishAssignsUniqueBalloonIDs(t *testing.T) {
	c := NewBalloonCenter()
	b1 := c.Publish("标题1", "正文1")
	b2 := c.Publish("标题2", "正文2")
	if b1.ID == "" || b1.ID == b2.ID {
		t.Fatalf("气泡编号应非空且唯一：%q %q", b1.ID, b2.ID)
	}
	if b1.ID != "B-0001" || b2.ID != "B-0002" {
		t.Fatalf("编号应单调分配：%s %s", b1.ID, b2.ID)
	}
	if len(c.Active()) != 2 {
		t.Fatal("应有两条在栏气泡")
	}
}

func TestSameBalloonDoubleClickActivatesOnce(t *testing.T) {
	c := NewBalloonCenter()
	b := c.Publish("更新可用", "点击查看")

	ev1 := c.Click(b.ID)
	ev2 := c.Click(b.ID)

	if !ev1.First {
		t.Fatal("同一条气泡的首次点击应放行")
	}
	if ev2.First {
		t.Fatal("同一条气泡连点第二次必须被去重，不得再次放行")
	}
	if c.ClickCount(b.ID) != 2 {
		t.Fatalf("两次点击都应记录来源编号，计数实为 %d", c.ClickCount(b.ID))
	}
	if !c.Activated(b.ID) {
		t.Fatal("气泡应标记为已放行")
	}
	clicks := c.Clicks()
	if len(clicks) != 2 {
		t.Fatalf("点击日志应有 2 条，实为 %d", len(clicks))
	}
	for _, ev := range clicks {
		if ev.BalloonID != b.ID {
			t.Fatalf("日志必须携带来源气泡编号：%+v", ev)
		}
	}
}

func TestDifferentBalloonsEachActivate(t *testing.T) {
	c := NewBalloonCenter()
	b1 := c.Publish("a", "")
	b2 := c.Publish("b", "")

	if !c.Click(b1.ID).First {
		t.Fatal("气泡 1 首次点击应放行")
	}
	if !c.Click(b2.ID).First {
		t.Fatal("不同编号的气泡应各自放行一次")
	}
	if c.Click(b1.ID).First {
		t.Fatal("气泡 1 的第二次点击仍应去重")
	}
}

func TestUnknownBalloonClickLoggedAndRejected(t *testing.T) {
	c := NewBalloonCenter()
	ev := c.Click("B-9999")
	if ev.First {
		t.Fatal("未知气泡编号不得放行")
	}
	if len(c.Clicks()) != 1 || c.Clicks()[0].BalloonID != "B-9999" {
		t.Fatal("未知编号的点击也要记录来源")
	}
}

func TestDismissKeepsDedupeRecord(t *testing.T) {
	c := NewBalloonCenter()
	b := c.Publish("x", "")
	if !c.Click(b.ID).First {
		t.Fatal("首次点击应放行")
	}
	if c.Click(b.ID).First {
		t.Fatal("关闭前的连点应被去重")
	}
	c.Dismiss(b.ID)
	if len(c.Active()) != 0 {
		t.Fatal("关闭后不应在活跃列表")
	}
	// 关闭后同编号的迟到连点依然被吞。
	if c.Click(b.ID).First {
		t.Fatal("已关闭气泡的重复点击不得放行")
	}
	if c.ClickCount(b.ID) != 3 {
		t.Fatal("三次点击（首次+连点+迟到）都应留痕")
	}
}

func TestAddDuplicateIDRejected(t *testing.T) {
	c := NewBalloonCenter()
	if err := c.Add(Balloon{ID: "B-X", Title: "x"}); err != nil {
		t.Fatal(err)
	}
	if err := c.Add(Balloon{ID: "B-X", Title: "y"}); err == nil {
		t.Fatal("重复编号应报错")
	}
	if err := c.Add(Balloon{Title: "no-id"}); err == nil {
		t.Fatal("空编号应报错")
	}
}

func TestConcurrentSameBalloonOnlyOneFirst(t *testing.T) {
	c := NewBalloonCenter()
	b := c.Publish("并发气泡", "")

	var wg sync.WaitGroup
	var mu sync.Mutex
	firsts := 0
	for i := 0; i < 64; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if c.Click(b.ID).First {
				mu.Lock()
				firsts++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if firsts != 1 {
		t.Fatalf("64 个并发点击同一气泡，应只有 1 次放行，实为 %d", firsts)
	}
	if c.ClickCount(b.ID) != 64 {
		t.Fatalf("64 次点击都应记录，实为 %d", c.ClickCount(b.ID))
	}
}
