package api

import (
	"bytes"
	"testing"
	"time"

	"godesktop/internal/ipc"
	"godesktop/internal/transfer"
)

// TestChunkedPluginTransferOverRouter 把分片协议挂到真实的 internal/ipc.Router
// 字符串通道上：每个分片一帧、一次 Call 一个往返，接收端按片号重组。
func TestChunkedPluginTransferOverRouter(t *testing.T) {
	r := ipc.New(60 * time.Second)
	srv := transfer.NewIPCServer()
	if err := r.Register("plugin.chunk", srv.Handle); err != nil {
		t.Fatalf("注册分片通道失败: %v", err)
	}

	// 正好 10 MiB 的插件载荷（10 字节前缀重复 1048576 次）。
	payload := bytes.Repeat([]byte("plugindata"), int(transfer.PayloadBytes/10))

	for _, c := range []int{int(transfer.LowEndpoint), int(transfer.HighEndpoint)} {
		id := uint64(300 + c) // 两端点用不同会话，避免互相干扰
		srv.Release(id)

		res, err := transfer.RunOverIPC(r.Call, "plugin.chunk", id, payload,
			transfer.Config{ChunkSize: c, MaxRounds: 8})
		if err != nil {
			t.Fatalf("C=%d 经 Router 传输失败: %v", c, err)
		}
		if !res.Complete {
			t.Fatalf("C=%d 传输未完成: %+v", c, res)
		}

		wantCalls := int(transfer.ChunkCount(transfer.PayloadBytes, uint32(c)))
		if res.Calls != wantCalls {
			t.Fatalf("C=%d 往返次数应为 %d（=片数），实为 %d（%+v）", c, wantCalls, res.Calls, res)
		}
		if res.Polls != 0 || res.RetransCalls != 0 {
			t.Fatalf("有序无损 Router 上不应触发对账/重发: %+v", res)
		}

		out, ok := srv.Result(id)
		if !ok {
			t.Fatalf("C=%d 服务端没有拼接结果", c)
		}
		if !bytes.Equal(out, payload) {
			t.Fatalf("C=%d 经 Router 重组的内容与原载荷不一致", c)
		}
		if peak := srv.Meter(id).Peak(); peak != 2*transfer.PayloadBytes {
			t.Fatalf("C=%d 接收端记账峰值应为 2S=%d，实为 %d", c, 2*transfer.PayloadBytes, peak)
		}
		srv.Release(id)
	}
}

// TestChunkedRouterRejectsOversizedHeaderless? 这里确认非法帧在通道上返回错误，
// 而不是被当作普通字符串吞掉。
func TestChunkedRouterBadFrameReturnsError(t *testing.T) {
	r := ipc.New(time.Second)
	srv := transfer.NewIPCServer()
	if err := r.Register("plugin.chunk", srv.Handle); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Call("plugin.chunk", "not-a-chunk-frame"); err == nil {
		t.Fatal("非法分片帧应让通道调用返回错误")
	}
}
