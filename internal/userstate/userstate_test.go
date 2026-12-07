package userstate

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"godesktop/internal/model"
)

func uidOf(id string) UIDFunc { return func() string { return id } }

// workload 回放录到的启动序列：50 次启动、14 段、13 次切用户。
// 现场口径的串号占比两成六即 13/50。
func workload() []string {
	lens := []int{4, 3, 5, 3, 4, 4, 3, 3, 4, 3, 4, 4, 3, 3}
	uids := []string{"1000", "1001"}
	var seq []string
	for i, n := range lens {
		for j := 0; j < n; j++ {
			seq = append(seq, uids[i%2])
		}
	}
	return seq
}

func launch(state *Store, uid string, contam *int) error {
	loaded, ok, err := state.Load()
	if err != nil {
		return err
	}
	if ok && loaded.OwnerUID != "" && loaded.OwnerUID != uid {
		*contam++
	}
	return state.Save(State{
		OwnerUID: uid,
		Config:   map[string]string{"theme": "theme-of-" + uid},
		Layout:   []model.Window{{ID: "main", Visible: true, Bounds: model.Rect{X: len(uid) * 10, Y: 1, W: 800, H: 600}}},
	})
}

// 不隔离版：公共目录，串号条数应等于切用户次数。
func TestCrossAccountShared(t *testing.T) {
	seq := workload()
	stores := map[string]*Store{"1000": NewShared(t.TempDir()), "1001": nil}
	stores["1001"] = NewShared(stores["1000"].Dir()) // 同一个公共目录

	contam, switches, prev := 0, 0, ""
	for _, uid := range seq {
		if err := launch(stores[uid], uid, &contam); err != nil {
			t.Fatal(err)
		}
		if prev != "" && prev != uid {
			switches++
		}
		prev = uid
	}
	rate := float64(contam) / float64(len(seq))
	t.Logf("不隔离版：%d 次启动，切用户 %d 次，串号 %d 条，占比 %.0f%%", len(seq), switches, contam, rate*100)
	if switches != 13 || contam != 13 {
		t.Fatalf("串号条数应等于切用户次数 13，实为 切用户 %d / 串号 %d", switches, contam)
	}
	if rate != 0.26 {
		t.Fatalf("串号占比应为 26%%，实为 %.2f", rate)
	}

	// 串号的具体表现：读回的是前一个用户的配置与窗口布局
	last, ok, err := stores["1001"].Load()
	if err != nil || !ok {
		t.Fatalf("公共目录应读到状态: ok=%v err=%v", ok, err)
	}
	if last.OwnerUID != seq[len(seq)-1] {
		t.Fatalf("公共目录里是谁的状态取决于谁最后写，实为 %s", last.OwnerUID)
	}
}

// 隔离版：按系统账号分目录，同一工作负载串号必须为 0。
func TestCrossAccountIsolated(t *testing.T) {
	seq := workload()
	base := t.TempDir()
	stores := map[string]*Store{}
	for _, uid := range []string{"1000", "1001"} {
		st, err := NewPerUser(base, uidOf(uid))
		if err != nil {
			t.Fatal(err)
		}
		stores[uid] = st
	}

	contam := 0
	for _, uid := range seq {
		if err := launch(stores[uid], uid, &contam); err != nil {
			t.Fatal(err)
		}
	}
	if contam != 0 {
		t.Fatalf("隔离版串号应为 0，实为 %d", contam)
	}

	// 来回切完之后，各人的配置与窗口布局还是各人的
	for _, uid := range []string{"1000", "1001"} {
		st, ok, err := stores[uid].Load()
		if err != nil || !ok {
			t.Fatalf("用户 %s 的状态应完整: ok=%v err=%v", uid, ok, err)
		}
		if st.Config["theme"] != "theme-of-"+uid {
			t.Fatalf("用户 %s 读到了别人的配置: %v", uid, st.Config)
		}
		if st.Layout[0].Bounds.X != len(uid)*10 {
			t.Fatalf("用户 %s 的窗口布局串了: %v", uid, st.Layout[0].Bounds)
		}
	}
	t.Logf("隔离版：%d 次启动，串号 0 条", len(seq))
}

// 目录必须按系统账号区分，不能用应用自建标识。
func TestDirKeyedBySystemAccount(t *testing.T) {
	base := t.TempDir()
	a1, err := NewPerUser(base, uidOf("1000"))
	if err != nil {
		t.Fatal(err)
	}
	a2, err := NewPerUser(base, uidOf("1000")) // 同一系统账号的另一次启动
	if err != nil {
		t.Fatal(err)
	}
	b, err := NewPerUser(base, uidOf("1001"))
	if err != nil {
		t.Fatal(err)
	}
	if a1.Dir() != a2.Dir() {
		t.Fatalf("同一系统账号必须落同一目录: %s vs %s", a1.Dir(), a2.Dir())
	}
	if a1.Dir() == b.Dir() {
		t.Fatalf("不同系统账号必须不同目录: %s", a1.Dir())
	}
	// 应用自建标识（实例号、灰度用的 "user-1"）不得出现在目录里
	if strings.Contains(a1.Dir(), "user-1") {
		t.Fatalf("目录用了应用自建标识: %s", a1.Dir())
	}
	if filepath.Base(a1.Dir()) != "1000" {
		t.Fatalf("目录末段应为系统账号，实为 %s", filepath.Base(a1.Dir()))
	}
	if _, err := NewPerUser(base, uidOf("../root")); err == nil {
		t.Fatal("带路径穿越的账号应被拒绝")
	}
}

// 切用户时会话令牌要一起清掉，光隔离目录不够。
func TestTokenClearedOnUserSwitch(t *testing.T) {
	base := t.TempDir()
	a, err := NewPerUser(base, uidOf("1000"))
	if err != nil {
		t.Fatal(err)
	}
	b, err := NewPerUser(base, uidOf("1001"))
	if err != nil {
		t.Fatal(err)
	}
	if err := a.SaveToken("tok-of-1000"); err != nil {
		t.Fatal(err)
	}

	// 第一层：目录隔离，B 的目录里本来就没有 A 的令牌
	if tok, err := b.LoadToken(); err != nil || tok != "" {
		t.Fatalf("B 不应看到任何令牌: %q err=%v", tok, err)
	}

	// 第二层：A 的令牌文件被备份还原/误拷进 B 的目录，属主不符即作废并删除
	src, err := os.ReadFile(filepath.Join(a.Dir(), tokenFile))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(b.Dir(), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(b.Dir(), tokenFile), src, 0o600); err != nil {
		t.Fatal(err)
	}
	if tok, err := b.LoadToken(); err != nil || tok != "" {
		t.Fatalf("属主不符的令牌应被清掉: %q err=%v", tok, err)
	}
	if _, err := os.Stat(filepath.Join(b.Dir(), tokenFile)); !os.IsNotExist(err) {
		t.Fatal("作废的令牌文件应被删除")
	}

	// 对照：不隔离版里 B 直接读到 A 的令牌
	shared := NewShared(t.TempDir())
	if err := shared.SaveToken("tok-of-1000"); err != nil {
		t.Fatal(err)
	}
	if tok, _ := shared.LoadToken(); tok != "tok-of-1000" {
		t.Fatal("不隔离版应复现令牌串号")
	}
}

// 核对首启耗时：隔离只多一层 mkdir，开销必须有界。
func TestFirstLaunchLatency(t *testing.T) {
	def := State{Config: map[string]string{"theme": "default"}}
	const n = 50
	var shared, perUser time.Duration
	for i := 0; i < n; i++ {
		d, err := FirstLaunch(NewShared(t.TempDir()), def)
		if err != nil {
			t.Fatal(err)
		}
		shared += d
	}
	for i := 0; i < n; i++ {
		st, err := NewPerUser(t.TempDir(), uidOf("1000"))
		if err != nil {
			t.Fatal(err)
		}
		d, err := FirstLaunch(st, def)
		if err != nil {
			t.Fatal(err)
		}
		perUser += d
	}
	t.Logf("首启耗时：不隔离 %v/次，隔离 %v/次", shared/n, perUser/n)
	if perUser/n > 20*time.Millisecond {
		t.Fatalf("隔离版首启耗时超界: %v/次", perUser/n)
	}
}

func ExampleNewPerUser() {
	st, _ := NewPerUser("/tmp/godesktop", uidOf("1000"))
	fmt.Println(filepath.Base(st.Dir()))
	// Output: 1000
}
