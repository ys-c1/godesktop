package dropzone

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// 审计日志事件类型。投放、撤销、重新投放、过期清理都必须留痕，
// 解决“投放操作没记日志、找不到撤销入口”的问题。
const (
	EventDrop       = "drop"        // 一批投放落盘完成
	EventDropFailed = "drop_failed" // 投放中途失败并已补偿回滚
	EventUndo       = "undo"        // 一批级联撤销成功
	EventUndoFailed = "undo_failed" // 撤销存在失败条目
	EventRedrop     = "redrop"      // 撤回后从暂存副本重新投放
	EventExpire     = "expire"      // 超过撤销窗口，批次保留物被清除
)

// Event 是 journal.jsonl 中的一行。
type Event struct {
	TS     time.Time      `json:"ts"`
	Seq    int64          `json:"seq"`
	Type   string         `json:"type"`
	Batch  string         `json:"batch"`
	Detail map[string]any `json:"detail,omitempty"`
}

// Journal 是只追加的 JSONL 审计日志，并发安全。
type Journal struct {
	mu   sync.Mutex
	path string
	seq  int64
}

// openJournal 打开（或创建）日志并把已有行数作为序号起点。
func openJournal(path string) (*Journal, error) {
	if err := ensureDir(filepath.Dir(path)); err != nil {
		return nil, err
	}
	j := &Journal{path: path}
	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return j, nil
		}
		return nil, err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	var last Event
	for sc.Scan() {
		line := sc.Bytes()
		if len(line) == 0 {
			continue
		}
		if err := json.Unmarshal(line, &last); err != nil {
			return nil, err
		}
		j.seq = last.Seq
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	return j, nil
}

// append 追加一条事件并落盘（每行一次 Write，O_APPEND）。
func (j *Journal) append(now time.Time, typ, batch string, detail map[string]any) (Event, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.seq++
	ev := Event{TS: now, Seq: j.seq, Type: typ, Batch: batch, Detail: detail}
	data, err := json.Marshal(ev)
	if err != nil {
		return Event{}, err
	}
	f, err := os.OpenFile(j.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return Event{}, err
	}
	defer f.Close()
	if _, err := f.Write(append(data, '\n')); err != nil {
		return Event{}, err
	}
	return ev, nil
}

// Read 读回全部事件（按写入顺序）。
func (j *Journal) Read() ([]Event, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	return readJournalFile(j.path)
}

// BatchBirthTime 返回批次诞生事件（drop 或 redrop）的时间，用于元数据
// 已被 TTL 清除后仍能判定撤销窗口是否已过。
func (j *Journal) BatchBirthTime(batchID string) (time.Time, bool) {
	evs, err := j.Read()
	if err != nil {
		return time.Time{}, false
	}
	var t time.Time
	found := false
	for _, ev := range evs {
		if ev.Batch != batchID {
			continue
		}
		if ev.Type == EventDrop || ev.Type == EventRedrop {
			if !found || ev.TS.Before(t) {
				t = ev.TS
				found = true
			}
		}
	}
	return t, found
}

func readJournalFile(path string) ([]Event, error) {
	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	defer f.Close()
	var out []Event
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for sc.Scan() {
		line := sc.Bytes()
		if len(line) == 0 {
			continue
		}
		var ev Event
		if err := json.Unmarshal(line, &ev); err != nil {
			return nil, err
		}
		out = append(out, ev)
	}
	return out, sc.Err()
}

// timeFromUnixNano 把记录的纳秒时间戳还原为 time.Time；0 表示未记录。
func timeFromUnixNano(v int64) time.Time {
	if v <= 0 {
		return time.Time{}
	}
	return time.Unix(0, v)
}
