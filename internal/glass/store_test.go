package glass

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestFileCacheRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "glass-cache.json")
	c := NewFileCache(path)
	if _, ok := c.Load(); ok {
		t.Fatal("文件不存在时应未命中")
	}

	want := &Cached{
		AppVersion:  "1.4.2",
		Fingerprint: "windows|10.0.22631|build22631",
		ProbedAt:    time.Now().Truncate(time.Second),
		Stable:      ProbeStable(win11Env()),
	}
	if err := c.Save(want); err != nil {
		t.Fatal(err)
	}
	got, ok := c.Load()
	if !ok {
		t.Fatal("保存后应能读回")
	}
	if got.AppVersion != want.AppVersion || got.Fingerprint != want.Fingerprint {
		t.Fatalf("缓存元数据不一致：%+v", got)
	}
	if got.Stable.Supported != want.Stable.Supported || len(got.Stable.Checks) != 2 {
		t.Fatalf("稳定结论落盘后失真：%+v", got.Stable)
	}

	// 临时文件应已被 rename 掉，目录里只剩正式文件。
	if _, err := os.Stat(path + ".tmp"); !os.IsNotExist(err) {
		t.Fatal("原子写后不应残留临时文件")
	}
}

func TestFileCacheCorruptTreatedAsMiss(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cache.json")
	if err := os.WriteFile(path, []byte("{broken json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, ok := NewFileCache(path).Load(); ok {
		t.Fatal("损坏缓存应视为未命中，不能让首屏崩掉")
	}
}

func TestFilePrefsLifecycle(t *testing.T) {
	path := filepath.Join(t.TempDir(), "prefs.json")
	p := NewFilePrefs(path)
	if got := p.Load(); got != OverrideAuto {
		t.Fatalf("缺省开关应为 auto，实为 %s", got)
	}
	if err := p.Save(OverrideOn); err != nil {
		t.Fatal(err)
	}
	// 重新创建一个实例，验证跨进程持久化。
	if got := NewFilePrefs(path).Load(); got != OverrideOn {
		t.Fatalf("重启后开关应保留为 on，实为 %s", got)
	}
}

func TestFilePrefsCorruptFallsBackToAuto(t *testing.T) {
	path := filepath.Join(t.TempDir(), "prefs.json")
	if err := os.WriteFile(path, []byte("not-json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := NewFilePrefs(path).Load(); got != OverrideAuto {
		t.Fatalf("开关文件损坏应安全回落 auto，实为 %s", got)
	}
}

func TestMemCacheAndPrefs(t *testing.T) {
	mc := NewMemCache()
	if _, ok := mc.Load(); ok {
		t.Fatal("内存缓存初始应为空")
	}
	c := &Cached{AppVersion: "9", ProbedAt: time.Now(), Stable: ProbeStable(win11Env())}
	if err := mc.Save(c); err != nil {
		t.Fatal(err)
	}
	got, ok := mc.Load()
	if !ok || got.AppVersion != "9" {
		t.Fatal("内存缓存读写不一致")
	}
	// 读回的应是副本，改外面不影响缓存内部。
	got.AppVersion = "mutated"
	again, _ := mc.Load()
	if again.AppVersion != "9" {
		t.Fatal("缓存应隔离外部修改")
	}

	mp := NewMemPrefs()
	if mp.Load() != OverrideAuto {
		t.Fatal("内存开关默认应为 auto")
	}
	if err := mp.Save(OverrideOff); err != nil || mp.Load() != OverrideOff {
		t.Fatal("内存开关读写失败")
	}
}

func TestFingerprintStableAndSensitive(t *testing.T) {
	a := win11Env()
	if a.Fingerprint() != win11Env().Fingerprint() {
		t.Fatal("相同环境指纹应稳定")
	}
	b := win11Env()
	b.OSBuild = 26100
	if a.Fingerprint() == b.Fingerprint() {
		t.Fatal("构建号变化应反映在指纹上")
	}
	// 易变项不进指纹：接口加载状态、合成器开关等都由各自层级负责，
	// 指纹只描述“这台机器是什么系统”，不描述“它此刻状态如何”。
	c := win11Env()
	c.CompositionOn = false
	c.APIs = APIState{Loaded: false, Err: "x"}
	if a.Fingerprint() != c.Fingerprint() {
		t.Fatal("接口状态与合成器开关等易变项不应进入缓存指纹")
	}
}
