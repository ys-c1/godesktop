package handoff

import (
	"bytes"
	"testing"
)

func TestFrameRoundTrip(t *testing.T) {
	req := Request{ID: "r1", CWD: "/tmp", Action: ActionNewWindow, Paths: []string{"/a.pdf"}, URIs: []string{}, Argv: []string{"--new-window", "/a.pdf"}}
	var buf bytes.Buffer
	if err := writeFrame(&buf, req); err != nil {
		t.Fatal(err)
	}
	var got Request
	if err := readFrame(&buf, &got); err != nil {
		t.Fatal(err)
	}
	if got.ID != req.ID || got.CWD != req.CWD || got.Action != req.Action ||
		len(got.Paths) != 1 || got.Paths[0] != "/a.pdf" || len(got.Argv) != 2 {
		t.Fatalf("帧往返不一致: %+v", got)
	}
}

func TestFrameRejectsBadLength(t *testing.T) {
	// 声称长度 100 但只给 2 字节 -> 读取应报错而不是挂死。
	var buf bytes.Buffer
	buf.Write([]byte{0, 0, 0, 100})
	buf.Write([]byte{1, 2})
	var rec Receipt
	if err := readFrame(&buf, &rec); err == nil {
		t.Fatal("截断帧应报错")
	}

	// 长度 0 非法。
	buf.Reset()
	buf.Write([]byte{0, 0, 0, 0})
	if err := readFrame(&buf, &rec); err == nil || !bytes.Contains([]byte(err.Error()), []byte("帧长度")) {
		t.Fatalf("零长度帧应报协议错，实为 %v", err)
	}
}
