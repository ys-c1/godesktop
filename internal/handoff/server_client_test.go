package handoff

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"godesktop/internal/model"
)

// startTestServer 在临时 socket 上起服务，返回路径与关闭函数。
func startTestServer(t *testing.T, h Handler) (string, *Server) {
	t.Helper()
	sock := filepath.Join(t.TempDir(), SocketName)
	srv, err := Listen(sock, h)
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	go func() { _ = srv.Serve() }()
	t.Cleanup(func() { _ = srv.Close() })
	return sock, srv
}

func TestSendReceiveReceipt(t *testing.T) {
	sock, _ := startTestServer(t, func(req Request) Receipt {
		return Receipt{ID: req.ID, OK: true, Action: req.Action, Items: []ItemResult{{Status: "opened", Window: "main"}}}
	})
	req := ParseArgs([]string{"--new-window", "/data/a.pdf"}, "/home/ys")
	rec, err := Send(context.Background(), sock, req, time.Second)
	if err != nil {
		t.Fatalf("Send: %v", err)
	}
	if !rec.OK || rec.ID != req.ID || rec.Action != ActionNewWindow || len(rec.Items) != 1 {
		t.Fatalf("回执不对: %+v", rec)
	}
}

func TestConcurrentClientsEachGetReceipt(t *testing.T) {
	var handled int64
	sock, _ := startTestServer(t, func(req Request) Receipt {
		atomic.AddInt64(&handled, 1)
		return Receipt{ID: req.ID, OK: true, Items: []ItemResult{{Status: "opened"}}}
	})
	const n = 20
	var wg sync.WaitGroup
	errs := make(chan error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			req := Request{ID: fmt.Sprintf("c%d", i), Action: ActionOpen, Paths: []string{fmt.Sprintf("/f%d.pdf", i)}}
			rec, err := Send(context.Background(), sock, req, 3*time.Second)
			if err != nil {
				errs <- err
				return
			}
			if rec.ID != req.ID || !rec.OK {
				errs <- fmt.Errorf("回执错配: id=%s rec=%+v", req.ID, rec)
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("并发转交失败: %v", err)
	}
	if got := atomic.LoadInt64(&handled); got != n {
		t.Fatalf("主实例应处理 %d 条，实为 %d（共享文件式覆盖会在此丢参）", n, got)
	}
}

func TestClientTimeoutWhenPrimaryStuck(t *testing.T) {
	// 主实例处理器卡住（模拟主线程/派发死锁），客户端超时必须报错退出路径。
	sock, _ := startTestServer(t, func(Request) Receipt {
		time.Sleep(400 * time.Millisecond)
		return Receipt{OK: true}
	})
	start := time.Now()
	_, err := Send(context.Background(), sock, Request{ID: "stuck", Action: ActionActivate}, 120*time.Millisecond)
	elapsed := time.Since(start)
	if !errors.Is(err, model.ErrTimeout) {
		t.Fatalf("应返回包装 model.ErrTimeout 的错误，实为 %v", err)
	}
	if elapsed > 300*time.Millisecond {
		t.Fatalf("超时应在 ~120ms 触发，实际 %v", elapsed)
	}
}

func TestSendToMissingPrimary(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "no-sock.sock")
	_, err := Send(context.Background(), missing, Request{ID: "x"}, 200*time.Millisecond)
	if err == nil {
		t.Fatal("无主实例应报连接失败")
	}
	if !errors.Is(err, ErrNoPrimary) {
		t.Fatalf("通道不存在应包装 ErrNoPrimary，实为 %v", err)
	}
	if errors.Is(err, model.ErrTimeout) {
		t.Fatalf("拨号阶段失败不应归类为回执超时: %v", err)
	}
}

func TestServerIdempotentDedupeByID(t *testing.T) {
	var calls int64
	sock, _ := startTestServer(t, func(req Request) Receipt {
		atomic.AddInt64(&calls, 1)
		return Receipt{ID: req.ID, OK: true, Items: []ItemResult{{Status: "opened"}}}
	})
	req := Request{ID: "dup-id-1", Action: ActionOpen, Paths: []string{"/a.pdf"}}
	for i := 0; i < 2; i++ {
		rec, err := Send(context.Background(), sock, req, time.Second)
		if err != nil {
			t.Fatal(err)
		}
		if i == 1 && !rec.Cached {
			t.Fatal("同一 ID 的第二次投递应命中幂等缓存并标记 Cached")
		}
	}
	if got := atomic.LoadInt64(&calls); got != 1 {
		t.Fatalf("相同 ID 重试应只派发一次，处理器调用 %d 次", got)
	}
}

func TestServerRecoversHandlerPanic(t *testing.T) {
	sock, _ := startTestServer(t, func(Request) Receipt {
		panic("boom")
	})
	rec, err := Send(context.Background(), sock, Request{ID: "panic-1"}, time.Second)
	if err != nil {
		t.Fatalf("panic 不应断连: %v", err)
	}
	if rec.OK || !strings.Contains(rec.Err, "panic") {
		t.Fatalf("panic 应变成 OK=false 回执，实为 %+v", rec)
	}
}
