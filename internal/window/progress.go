package window

import (
	"fmt"
	"sync"
)

// Progress 是窗口侧的进度条状态。它允许 Rewind 回退：
// 某个文件半途失败、准备重试时，先把它已计入的字节退掉，
// 进度条不会停在失败点原地不动；最终失败时还会留下可见提示。
type Progress struct {
	mu      sync.Mutex
	total   int64
	done    int64
	failed  int
	message string
}

// NewProgress 建进度条，total 是本次入库的预计总字节数。
func NewProgress(total int64) *Progress {
	if total < 0 {
		total = 0
	}
	return &Progress{total: total}
}

// Advance 推进已处理字节数。
func (p *Progress) Advance(n int64) {
	if n <= 0 {
		return
	}
	p.mu.Lock()
	p.done += n
	p.mu.Unlock()
}

// Rewind 回退已处理字节数，最低回到零。
func (p *Progress) Rewind(n int64) {
	if n <= 0 {
		return
	}
	p.mu.Lock()
	p.done -= n
	if p.done < 0 {
		p.done = 0
	}
	p.mu.Unlock()
}

// Failure 记录一次最终失败，并把原因留在进度条上，避免窗口半途无提示。
func (p *Progress) Failure(path string, err error, attempts int) {
	p.mu.Lock()
	p.failed++
	if attempts < 1 {
		p.message = fmt.Sprintf("%s：%v", path, err)
	} else {
		p.message = fmt.Sprintf("%s：%v（已尝试 %d 次）", path, err, attempts)
	}
	p.mu.Unlock()
}

// Percent 返回 0..100 的整数进度。
func (p *Progress) Percent() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.total <= 0 {
		return 0
	}
	pct := int(float64(p.done) / float64(p.total) * 100)
	if pct < 0 {
		pct = 0
	}
	if pct > 100 {
		pct = 100
	}
	return pct
}

// Done 返回已计入的字节数。
func (p *Progress) Done() int64 {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.done
}

// Total 返回预计总字节数。
func (p *Progress) Total() int64 {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.total
}

// Failed 返回最终失败的文件数。
func (p *Progress) Failed() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.failed
}

// Message 返回最近一次失败提示。
func (p *Progress) Message() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.message
}
