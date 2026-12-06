package window

import (
	"bytes"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"godesktop/internal/model"
)

func mustDecode(t *testing.T, data string) Snapshot {
	t.Helper()
	s, err := DecodeSnapshot([]byte(data))
	if err != nil {
		t.Fatalf("DecodeSnapshot 意外失败: %v\n数据: %s", err, data)
	}
	return s
}

// 第一项：无版本号的旧快照（裸数组 + 旧扁平字段）必须迁移出真实坐标，
// 不能被新字段解析成零值。
func TestLegacySnapshotMigrationCoordinates(t *testing.T) {
	cases := map[string]string{
		"flat-short":         `[{"id":"main","title":"主页","visible":true,"z":0,"x":120,"y":80,"w":800,"h":600}]`,
		"flat-long":          `[{"id":"main","title":"主页","visible":true,"z":0,"x":120,"y":80,"width":800,"height":600}]`,
		"nested-lower":       `[{"id":"main","title":"主页","visible":true,"z":0,"bounds":{"x":120,"y":80,"w":800,"h":600}}]`,
		"go-default-capital": `[{"ID":"main","Title":"主页","Kind":"","Visible":true,"Z":0,"Bounds":{"X":120,"Y":80,"W":800,"H":600}}]`,
	}
	for name, raw := range cases {
		t.Run(name, func(t *testing.T) {
			s := mustDecode(t, raw)
			if s.Version != SnapshotVersion {
				t.Fatalf("迁移后版本应为 %d，实为 %d", SnapshotVersion, s.Version)
			}
			if len(s.Records) != 1 {
				t.Fatalf("应迁移 1 条记录，实为 %d", len(s.Records))
			}
			b := s.Records[0].Window.Bounds
			if b != (model.Rect{X: 120, Y: 80, W: 800, H: 600}) {
				t.Fatalf("旧坐标迁移错误（读成零值？）：%+v", b)
			}
			if !s.Records[0].Window.Visible {
				t.Fatal("旧记录缺 visible 时应默认可见")
			}
		})
	}
}

// 旧格式没有 visible 字段时按可见处理（快照恢复只开可见窗口）。
func TestLegacyMissingVisibleDefaultsVisible(t *testing.T) {
	s := mustDecode(t, `[{"id":"old","x":1,"y":2,"w":100,"h":100}]`)
	if !s.Records[0].Window.Visible {
		t.Fatal("缺 visible 的旧记录应视为可见")
	}
}

// 第二项：损坏快照（版本越界、字段范围、重复 id、坏 JSON）必须整体拒绝，
// 且错误能被 errors.Is 识别；调用方据此回默认布局。
func TestInvalidSnapshotsRejected(t *testing.T) {
	cases := map[string]string{
		"zero-width":       `{"version":1,"windows":[{"id":"a","visible":true,"bounds":{"x":1,"y":1,"w":0,"h":100}}]}`,
		"negative-height":  `{"version":1,"windows":[{"id":"a","visible":true,"bounds":{"x":1,"y":1,"w":100,"h":-5}}]}`,
		"huge-dim":         `{"version":1,"windows":[{"id":"a","visible":true,"bounds":{"x":1,"y":1,"w":9999999,"h":100}}]}`,
		"far-coord":        `{"version":1,"windows":[{"id":"a","visible":true,"bounds":{"x":9000000,"y":1,"w":100,"h":100}}]}`,
		"empty-id":         `{"version":1,"windows":[{"id":"  ","visible":true,"bounds":{"x":1,"y":1,"w":100,"h":100}}]}`,
		"duplicate-id":     `{"version":1,"windows":[{"id":"a","visible":true,"bounds":{"x":1,"y":1,"w":100,"h":100}},{"id":"a","visible":true,"bounds":{"x":2,"y":2,"w":100,"h":100}}]}`,
		"negative-z":       `{"version":1,"windows":[{"id":"a","visible":true,"z":-1,"bounds":{"x":1,"y":1,"w":100,"h":100}}]}`,
		"too-many":         `{"version":1,"windows":[` + strings.Repeat(`{"id":"x","visible":true,"bounds":{"x":1,"y":1,"w":10,"h":10}},`, MaxSnapshotWins) + `{"id":"last","visible":true,"bounds":{"x":1,"y":1,"w":10,"h":10}}]}`,
		"future-version":   `{"version":99,"windows":[]}`,
		"negative-version": `{"version":-1,"windows":[]}`,
		"malformed-json":   `{"version":1,"windows":[`,
		"type-mismatch":    `{"version":1,"windows":[{"id":"a","bounds":{"x":"big","y":1,"w":100,"h":100}}]}`,
		"empty":            ``,
		"unknown-leading":  `not-json`,
	}
	for name, raw := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := DecodeSnapshot([]byte(raw))
			if err == nil {
				t.Fatalf("损坏快照应被拒绝: %s", name)
			}
			if !errors.Is(err, ErrSnapshotInvalid) && !errors.Is(err, ErrSnapshotVersion) && !errors.Is(err, ErrSnapshotCorruptJSON) {
				t.Fatalf("错误应归类为三种快照错误之一，实为 %v", err)
			}
		})
	}
}

// 版本与字段范围必须同时覆盖：版本过新直接报版本错误，不进入字段解析。
func TestVersionCheckedBeforeFields(t *testing.T) {
	_, err := DecodeSnapshot([]byte(`{"version":2,"windows":[{"id":"future","bounds":{"x":0,"y":0,"w":0,"h":0}}]}`))
	if !errors.Is(err, ErrSnapshotVersion) {
		t.Fatalf("未来版本应返回 ErrSnapshotVersion，实为 %v", err)
	}
}

// 合法 v1 快照编解码往返。
func TestSnapshotEncodeDecodeRoundTrip(t *testing.T) {
	at := time.Date(2026, 12, 6, 16, 0, 0, 0, time.UTC)
	s := Snapshot{
		Version: SnapshotVersion,
		SavedAt: at,
		Screen:  model.Rect{X: 0, Y: 0, W: 1920, H: 1080},
		Records: []Record{
			{Window: model.Window{ID: "main", Title: "主页", Visible: true, Z: 0, Bounds: model.Rect{X: 100, Y: 100, W: 800, H: 600}}, UpdatedAt: at},
			{Window: model.Window{ID: "prefs", Title: "设置", Visible: true, Z: 1, Bounds: model.Rect{X: 10, Y: 10, W: 400, H: 300}}, UpdatedAt: at},
		},
	}
	data, err := EncodeSnapshot(s)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(data, []byte(`"version": 1`)) {
		t.Fatalf("落盘必须带版本号: %s", data)
	}
	got, err := DecodeSnapshot(data)
	if err != nil {
		t.Fatal(err)
	}
	if got.Screen != s.Screen {
		t.Fatalf("屏幕拓扑往返不一致: %+v", got.Screen)
	}
	if len(got.Records) != 2 || got.Records[0].Window.Bounds != s.Records[0].Window.Bounds {
		t.Fatalf("记录往返不一致: %+v", got.Records)
	}
	if !got.Records[0].UpdatedAt.Equal(at) {
		t.Fatalf("时间戳往返不一致: %v", got.Records[0].UpdatedAt)
	}
}

// 第三项：保存时是双屏（外接屏在右侧），恢复时只剩单屏——恢复路径二次夹屏后
// 所有窗口必须完整落在当前屏幕内，不能再越界。
func TestRestoreClampsAgainstCurrentScreenAfterUnplug(t *testing.T) {
	big := New(model.Rect{X: 0, Y: 0, W: 3840, H: 1080})
	big.Open(model.Window{ID: "ext", Title: "外接屏窗口", Visible: true, Bounds: model.Rect{X: 2600, Y: 120, W: 800, H: 600}})
	big.Open(model.Window{ID: "body-off", Title: "主体越界", Visible: true, Bounds: model.Rect{X: 100, Y: 1000, W: 400, H: 300}})
	snap := NewSnapshot(big.Snapshot(), big.Screen(), time.Now())
	data, err := EncodeSnapshot(snap)
	if err != nil {
		t.Fatal(err)
	}
	loaded, err := DecodeSnapshot(data)
	if err != nil {
		t.Fatal(err)
	}

	small := New(model.Rect{X: 0, Y: 0, W: 1920, H: 1080})
	rep := RestoreSnapshot(small, loaded, time.Now(), 0)
	if rep.Restored != 2 {
		t.Fatalf("应恢复 2 个窗口，报告 %+v", rep)
	}
	for _, w := range small.Snapshot() {
		b := w.Bounds
		if b.W <= 0 || b.H <= 0 {
			t.Fatalf("窗口 %s 尺寸非法: %+v", w.ID, b)
		}
		if b.X < 0 || b.Y < 0 || b.X+b.W > 1920 || b.Y+b.H > 1080 {
			t.Fatalf("拔线恢复后窗口 %s 仍越界: %+v", w.ID, b)
		}
	}
	// 直接验证严格夹屏把“标题栏可见但主体超出底边”的窗口也完整收回。
	r := ClampRestore(model.Rect{X: 100, Y: 1000, W: 400, H: 300}, model.Rect{X: 0, Y: 0, W: 1920, H: 1080})
	if r.Y+r.H > 1080 {
		t.Fatalf("ClampRestore 未完整包含: %+v", r)
	}
}

// 运行时换屏（不重启）也应让后续恢复按新屏幕夹取。
func TestSetScreenChangesRestoreClamp(t *testing.T) {
	m := New(model.Rect{X: 0, Y: 0, W: 1920, H: 1080})
	m.SetScreen(model.Rect{X: 0, Y: 0, W: 1280, H: 720})
	n := m.Restore([]model.Window{{ID: "a", Visible: true, Bounds: model.Rect{X: 1800, Y: 900, W: 800, H: 600}}})
	if n != 1 {
		t.Fatalf("恢复数应为 1")
	}
	b := m.Snapshot()[0].Bounds
	if b.X+b.W > 1280 || b.Y+b.H > 720 {
		t.Fatalf("换屏后未按新屏幕夹取: %+v", b)
	}
}

// 第四项：历史记录有条数上限和年龄上限，三年前的窗口不会被恢复出来。
func TestHistoryStoreCapAndAge(t *testing.T) {
	now := time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC)
	h := NewHistoryStore(100, 365*24*time.Hour)
	// 200 条近一年记录 + 50 条三年前记录。
	for i := 0; i < 200; i++ {
		h.Upsert(model.Window{ID: "recent-" + strconv.Itoa(i), Visible: true, Bounds: model.Rect{X: i % 100, Y: 0, W: 10, H: 10}}, now.Add(-time.Duration(i)*24*time.Hour))
	}
	threeYears := 3 * 365 * 24 * time.Hour
	for i := 0; i < 50; i++ {
		h.Upsert(model.Window{ID: "old-" + strconv.Itoa(i), Visible: true, Bounds: model.Rect{X: 0, Y: 0, W: 10, H: 10}}, now.Add(-threeYears-time.Duration(i)*24*time.Hour))
	}
	if got := h.Prune(now); got != 100 {
		t.Fatalf("裁剪后应保留 100 条（年龄先删 50 旧记录，条数再裁到 100），实为 %d", got)
	}
	active := h.Active(now)
	if len(active) != 100 {
		t.Fatalf("Active 应返回 100 条未过期记录，实为 %d", len(active))
	}
	for _, w := range active {
		if strings.HasPrefix(w.ID, "old-") {
			t.Fatalf("三年前的历史窗口不应出现在恢复列表: %s", w.ID)
		}
	}
	m := New(model.Rect{X: 0, Y: 0, W: 1920, H: 1080})
	n := h.Restore(m, now)
	if n != 100 {
		t.Fatalf("历史恢复应开出 100 个窗口，实为 %d", n)
	}
}

// 按 ID upsert 只保留最新几何与时间。
func TestHistoryUpsertByID(t *testing.T) {
	now := time.Now()
	h := NewHistoryStore(10, time.Hour*24*365)
	h.Upsert(model.Window{ID: "a", Bounds: model.Rect{X: 1, Y: 1, W: 100, H: 100}}, now.Add(-2*time.Hour))
	h.Upsert(model.Window{ID: "a", Bounds: model.Rect{X: 2, Y: 2, W: 200, H: 200}}, now)
	if len(h.Records) != 1 {
		t.Fatalf("同 ID 应更新而非追加，记录数 %d", len(h.Records))
	}
	if h.Records[0].Window.Bounds.X != 2 {
		t.Fatalf("应保留最新几何: %+v", h.Records[0].Window.Bounds)
	}
}

// 快照级年龄过滤：快照里混有三年前的窗口记录时，恢复路径跳过它们。
func TestRestoreSnapshotAgeFilter(t *testing.T) {
	now := time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC)
	s := Snapshot{
		Version: SnapshotVersion,
		Records: []Record{
			{Window: model.Window{ID: "ancient", Visible: true, Bounds: model.Rect{X: 10, Y: 10, W: 100, H: 100}}, UpdatedAt: now.Add(-3 * 365 * 24 * time.Hour)},
			{Window: model.Window{ID: "fresh", Visible: true, Bounds: model.Rect{X: 20, Y: 20, W: 100, H: 100}}, UpdatedAt: now.Add(-10 * 24 * time.Hour)},
			{Window: model.Window{ID: "hidden", Visible: false, Bounds: model.Rect{X: 30, Y: 30, W: 100, H: 100}}, UpdatedAt: now},
		},
	}
	m := New(model.Rect{X: 0, Y: 0, W: 1920, H: 1080})
	rep := RestoreSnapshot(m, s, now, 365*24*time.Hour)
	if rep.StaleSkipped != 1 || rep.HiddenSkipped != 1 || rep.Restored != 1 {
		t.Fatalf("恢复报告不对: %+v", rep)
	}
	if m.Top() != "fresh" {
		t.Fatalf("应只恢复 fresh，栈顶 %s", m.Top())
	}
}

// 坏快照回默认布局：DefaultLayout 自身必须完整落在屏幕内。
func TestDefaultLayoutSafe(t *testing.T) {
	for _, screen := range []model.Rect{{X: 0, Y: 0, W: 1920, H: 1080}, {X: 0, Y: 0, W: 1280, H: 720}} {
		for _, w := range DefaultLayout(screen) {
			b := w.Bounds
			if b.X < screen.X || b.Y < screen.Y || b.X+b.W > screen.X+screen.W || b.Y+b.H > screen.Y+screen.H {
				t.Fatalf("默认布局超出屏幕 %+v: %+v", screen, b)
			}
		}
	}
}

// 文件往返：保存到临时目录再读回。
func TestSnapshotFileRoundTrip(t *testing.T) {
	dir := t.TempDir()
	path := dir + "/layout.json"
	s := NewSnapshot([]model.Window{{ID: "a", Title: "A", Visible: true, Bounds: model.Rect{X: 1, Y: 2, W: 300, H: 200}}}, model.Rect{W: 1920, H: 1080}, time.Now())
	if err := SaveSnapshotFile(path, s); err != nil {
		t.Fatal(err)
	}
	got, err := LoadSnapshotFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Records) != 1 || got.Records[0].Window.ID != "a" {
		t.Fatalf("文件往返异常: %+v", got.Records)
	}
}

// 历史库 JSON 往返。
func TestHistoryStoreJSONRoundTrip(t *testing.T) {
	h := NewHistoryStore(10, time.Hour*24*365)
	h.Upsert(model.Window{ID: "a", Visible: true, Bounds: model.Rect{X: 1, Y: 2, W: 3, H: 4}}, time.Now())
	data, err := h.EncodeHistory()
	if err != nil {
		t.Fatal(err)
	}
	h2, err := DecodeHistory(data)
	if err != nil {
		t.Fatal(err)
	}
	if len(h2.Records) != 1 || h2.Records[0].Window.Bounds.W != 3 {
		t.Fatalf("历史库往返异常: %+v", h2.Records)
	}
}

// Restore 对同 ID 重复记录按更新处理，不在 order 里产生重复编号。
func TestRestoreUpsertNoDuplicateOrder(t *testing.T) {
	m := New(model.Rect{W: 1920, H: 1080})
	m.Restore([]model.Window{{ID: "a", Visible: true, Bounds: model.Rect{X: 1, Y: 1, W: 100, H: 100}}})
	m.Restore([]model.Window{{ID: "a", Visible: true, Bounds: model.Rect{X: 2, Y: 2, W: 100, H: 100}}})
	snap := m.Snapshot()
	if len(snap) != 1 {
		t.Fatalf("同 ID 不应重复入栈，快照条数 %d", len(snap))
	}
	if snap[0].Bounds.X != 2 {
		t.Fatalf("应更新为最新坐标，实为 %+v", snap[0].Bounds)
	}
}

// 防止测试辅助函数本身的 JSON 假设漂移：v1 信封必须带 version 字段。
func TestWireFormatHasVersion(t *testing.T) {
	data, err := EncodeSnapshot(NewSnapshot(nil, model.Rect{W: 1920, H: 1080}, time.Now()))
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatal(err)
	}
	if _, ok := raw["version"]; !ok {
		t.Fatal("v1 落盘格式缺少 version 字段")
	}
}
