// Package ipc 做请求-响应配对与通道路由。
package ipc

import (
	"fmt"
	"sync"
	"time"

	"godesktop/internal/model"
)

// Handler 处理一条请求。
type Handler func(string) (string, error)

// Router 按通道注册处理器。
type Router struct {
	mu       sync.Mutex
	handlers map[string]Handler
	pending  map[string]chan model.Response
	timeout  time.Duration
	seq      int
}

// New 建路由器。
func New(timeout time.Duration) *Router {
	return &Router{handlers: map[string]Handler{}, pending: map[string]chan model.Response{}, timeout: timeout}
}

// Register 注册通道处理器，重复注册报错。
func (r *Router) Register(channel string, h Handler) error {
	if channel == "" || h == nil {
		return fmt.Errorf("%w: 通道或处理器为空", model.ErrBadOption)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.handlers[channel]; ok {
		return fmt.Errorf("%w: 通道重复 %s", model.ErrBadOption, channel)
	}
	r.handlers[channel] = h
	return nil
}

// Call 同步调用一个通道，超时返回错误。
func (r *Router) Call(channel, payload string) (string, error) {
	r.mu.Lock()
	h, ok := r.handlers[channel]
	r.mu.Unlock()
	if !ok {
		return "", fmt.Errorf("%w: 未注册 %s", model.ErrNotFound, channel)
	}
	type res struct {
		out string
		err error
	}
	done := make(chan res, 1)
	go func() {
		out, err := h(payload)
		done <- res{out, err}
	}()
	select {
	case v := <-done:
		return v.out, v.err
	case <-time.After(r.timeout):
		return "", model.ErrTimeout
	}
}

// Begin 登记一条异步请求并返回编号与回包通道。
func (r *Router) Begin() (string, chan model.Response) {
	r.mu.Lock()
	r.seq++
	id := fmt.Sprintf("r%d", r.seq)
	ch := make(chan model.Response, 1)
	r.pending[id] = ch
	r.mu.Unlock()
	return id, ch
}

// Deliver 投递回包，找不到编号返回 false。
func (r *Router) Deliver(resp model.Response) bool {
	r.mu.Lock()
	ch, ok := r.pending[resp.ID]
	if ok {
		delete(r.pending, resp.ID)
	}
	r.mu.Unlock()
	if !ok {
		return false
	}
	ch <- resp
	return true
}

// Wait 等回包。
func (r *Router) Wait(id string, ch chan model.Response) (model.Response, error) {
	select {
	case resp := <-ch:
		return resp, resp.Err
	case <-time.After(r.timeout):
		r.mu.Lock()
		delete(r.pending, id)
		r.mu.Unlock()
		return model.Response{ID: id}, model.ErrTimeout
	}
}

// Inflight 返回在途请求数。
func (r *Router) Inflight() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.pending)
}
