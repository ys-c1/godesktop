package hotkey

import "sync"

// MemNotifier 是 Notifier 的内存实现：记录全部弹窗与提示条，
// 生产环境可作为降级兜底，测试用它断言“失败必有提示、没有静默路径”。
type MemNotifier struct {
	mu       sync.Mutex
	modals   []Alert
	banners  map[string]Alert
	modalAns bool // Modal 的统一返回值：用户是否点“立即换绑”
	seq      int
}

// NewMemNotifier 建内存提示器，默认弹窗返回“立即换绑”。
func NewMemNotifier() *MemNotifier {
	return &MemNotifier{banners: map[string]Alert{}, modalAns: true}
}

// SetModalAnswer 设置后续弹窗的用户选择。
func (n *MemNotifier) SetModalAnswer(rebind bool) {
	n.mu.Lock()
	n.modalAns = rebind
	n.mu.Unlock()
}

// Modal 记录阻断弹窗。
func (n *MemNotifier) Modal(a Alert) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.modals = append(n.modals, a)
	return n.modalAns
}

// Banner 升起提示条并返回 ID。
func (n *MemNotifier) Banner(a Alert) string {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.seq++
	id := bannerID(n.seq)
	n.banners[id] = a
	return id
}

// DismissBanner 收起提示条。
func (n *MemNotifier) DismissBanner(id string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	delete(n.banners, id)
}

// Modals 返回弹窗记录副本。
func (n *MemNotifier) Modals() []Alert {
	n.mu.Lock()
	defer n.mu.Unlock()
	return append([]Alert(nil), n.modals...)
}

// OpenBanners 返回当前未收起的提示条副本。
func (n *MemNotifier) OpenBanners() map[string]Alert {
	n.mu.Lock()
	defer n.mu.Unlock()
	out := make(map[string]Alert, len(n.banners))
	for k, v := range n.banners {
		out[k] = v
	}
	return out
}

func bannerID(seq int) string {
	return "banner-" + itoa(seq)
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}
