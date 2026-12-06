package document

// Slot 是观测场景中的一个窗口样本：绑定哪个文档、是否挂起到托盘。
type Slot struct {
	WindowID  string
	DocID     string
	Suspended bool
}

// DemoFleet 复现问题观测样本：20 个窗口分订 3 个文档频道，其中挂起窗口
// 7 个、可见窗口 13 个，挂起占比正好 35%——即旧方案的旧内容残留占比。
func DemoFleet() []Slot {
	fleet := make([]Slot, 0, 20)
	add := func(docID string, visible, suspended int) {
		n := 0
		for i := 0; i < visible; i++ {
			n++
			fleet = append(fleet, Slot{WindowID: docID + "-w" + itoa(n), DocID: docID})
		}
		for i := 0; i < suspended; i++ {
			n++
			fleet = append(fleet, Slot{WindowID: docID + "-w" + itoa(n), DocID: docID, Suspended: true})
		}
	}
	add("doc-a", 5, 3) // 8 个窗口，挂起 3
	add("doc-b", 4, 2) // 6 个窗口，挂起 2
	add("doc-c", 4, 2) // 6 个窗口，挂起 2
	return fleet
}

// DemoSaves 是样本期内每个文档各保存一次，顺序固定以保证可复现。
func DemoSaves() []string { return []string{"doc-a", "doc-b", "doc-c"} }

// selfWindow 是旧方案里一个自己监听文件变更的窗口。
type selfWindow struct {
	docID     string
	suspended bool
	applied   int
}

// SelfWatch 模拟旧方案：刷新靠各窗口自己监听文件变更，挂起到托盘的窗口
// 收不到文件事件；恢复可见时错过的事件也不会补发，旧内容永久残留。
// savedDocs 是期间发生保存的文档（按保存顺序，重复保存也逐次计入）。
func SelfWatch(fleet []Slot, savedDocs []string) Stats {
	versions := map[string]int{}
	ws := map[string]*selfWindow{}
	for _, s := range fleet {
		versions[s.DocID] = 0
		ws[s.WindowID] = &selfWindow{docID: s.DocID, suspended: s.Suspended}
	}
	for _, docID := range savedDocs {
		if _, ok := versions[docID]; !ok {
			continue
		}
		versions[docID]++
		v := versions[docID]
		for _, w := range ws {
			// 只有可见窗口在监听；挂起窗口的事件直接丢失。
			if w.docID == docID && !w.suspended {
				w.applied = v
			}
		}
	}
	var st Stats
	for _, w := range ws {
		stale := w.applied < versions[w.docID]
		if w.suspended {
			st.SuspendedTotal++
			if stale {
				st.SuspendedStale++
			}
			continue
		}
		st.VisibleTotal++
		if stale {
			st.VisibleStale++
		}
	}
	return st
}

// RunBroadcast 在同一舰队上跑文档层广播方案：保存后由 Hub 按文档频道向
// 全部窗口（含挂起窗口）广播，挂起窗口恢复可见时按序追平。
// 返回建好的 Hub 以便核对集合外窗口与投递计数，以及最终残留统计。
func RunBroadcast(fleet []Slot, savedDocs []string) (*Hub, Stats) {
	h := BroadcastBeforeResume(fleet, savedDocs)
	// 挂起窗口全部恢复可见，触发排队广播追平。
	for _, s := range fleet {
		if s.Suspended {
			_ = h.SetState(s.WindowID, Visible)
		}
	}
	return h, h.Stats("")
}

// BroadcastBeforeResume 跑到「广播已发、挂起窗口尚未恢复」的时点：
// 可见窗口已即时刷新，挂起窗口已收到并排队、但视图仍是旧内容。
// 用于把挂起期间的分组残留统计单独固定下来。
func BroadcastBeforeResume(fleet []Slot, savedDocs []string) *Hub {
	h := NewHub()
	seen := map[string]bool{}
	for _, s := range fleet {
		if !seen[s.DocID] {
			_ = h.OpenDoc(s.DocID)
			seen[s.DocID] = true
		}
	}
	for _, s := range fleet {
		_ = h.Bind(s.WindowID, s.DocID)
		if s.Suspended {
			_ = h.SetState(s.WindowID, Suspended)
		}
	}
	for _, docID := range savedDocs {
		if _, err := h.DocVersion(docID); err != nil {
			continue
		}
		_, _ = h.Save(docID, "content@"+docID)
	}
	return h
}

// itoa 是小整数的无依赖转字符串，窗口编号不超过两位。
func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [12]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}
