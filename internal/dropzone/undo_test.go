package dropzone

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"godesktop/internal/model"
)

// ---- 测试辅助 ----

func writeTestFile(t *testing.T, path, content string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := writeFileAtomic(path, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
}

func readTestFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func newTestManager(t *testing.T) (*Manager, string) {
	t.Helper()
	dir := t.TempDir()
	m, err := New(Config{StoreDir: filepath.Join(dir, "store")})
	if err != nil {
		t.Fatal(err)
	}
	return m, dir
}

func sha256String(t *testing.T, s string) string {
	t.Helper()
	return shaBytes([]byte(s))
}

// ---- 操作集合圈定 ----

func TestMandatoryUndoSetCoversAllStateChangingDrops(t *testing.T) {
	set := MandatoryUndoSet()
	if len(set) != 4 {
		t.Fatalf("必须撤销的叶子操作应为 4 类，实为 %d", len(set))
	}
	want := map[OpKind]bool{
		KindPlaceCopyNew: true, KindPlaceCopyOverwrite: true,
		KindPlaceMoveNew: true, KindPlaceMoveOverwrite: true,
	}
	for _, op := range set {
		if !want[op.Kind] || !MustUndo(op.Kind) || !op.Cascade {
			t.Fatalf("集合条目不正确：%+v", op)
		}
	}
	cases := []struct {
		mode Mode
		ow   bool
		kind OpKind
	}{
		{ModeCopy, false, KindPlaceCopyNew},
		{ModeCopy, true, KindPlaceCopyOverwrite},
		{ModeMove, false, KindPlaceMoveNew},
		{ModeMove, true, KindPlaceMoveOverwrite},
	}
	for _, c := range cases {
		if got := Classify(c.mode, c.ow); got != c.kind {
			t.Fatalf("Classify(%s,%v)=%s， want %s", c.mode, c.ow, got, c.kind)
		}
	}
	if MustUndo("hover-throttle") || MustUndo("extension-rejected") {
		t.Fatal("悬停/判定拒绝等未落盘操作不应进入必须撤销集合")
	}
}

func TestNewDefaultsTTLTo24hAndValidatesDir(t *testing.T) {
	m, err := New(Config{StoreDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	if m.TTL() != DefaultTTL || DefaultTTL != 24*time.Hour {
		t.Fatalf("默认撤销窗口应为 24h，实为 %v", m.TTL())
	}
	if _, err := New(Config{StoreDir: ""}); !errors.Is(err, model.ErrBadOption) {
		t.Fatalf("空 StoreDir 应报参数非法，实为 %v", err)
	}
}

// ---- 单类操作的撤销证明 ----

func TestCopyNewDropThenUndoRemovesTarget(t *testing.T) {
	m, root := newTestManager(t)
	src := filepath.Join(root, "src", "a.txt")
	dst := filepath.Join(root, "dst")
	writeTestFile(t, src, "hello-copy", 0o644)

	res, err := m.Drop(DropRequest{DestDir: dst, Sources: []string{src}, Mode: ModeCopy})
	if err != nil {
		t.Fatal(err)
	}
	b := res.Batch
	if b == nil || len(b.Entries) != 1 {
		t.Fatalf("应产生 1 条批次记录：%+v", res)
	}
	e := b.Entries[0]
	if e.Kind != string(KindPlaceCopyNew) || e.Overwrite {
		t.Fatalf("应为复制新增：%+v", e)
	}
	target := filepath.Join(dst, "a.txt")
	if got := readTestFile(t, target); got != "hello-copy" {
		t.Fatalf("目标内容不对：%q", got)
	}
	if sum, _, _ := sha256File(target); sum != sha256String(t, "hello-copy") {
		t.Fatal("目标哈希与载荷不一致")
	}
	if _, err := os.Stat(artifactPath(m.cfg.StoreDir, b.ID, e.PayloadRel)); err != nil {
		t.Fatalf("暂存载荷应存在：%v", err)
	}
	evs, err := m.Journal().Read()
	if err != nil || len(evs) != 1 || evs[0].Type != EventDrop || evs[0].Batch != b.ID {
		t.Fatalf("投放应写一条 drop 日志，evs=%+v err=%v", evs, err)
	}

	rep, err := m.Undo(b.ID)
	if err != nil || !rep.AllOK() || rep.Succeeded != 1 {
		t.Fatalf("撤销应成功：rep=%+v err=%v", rep, err)
	}
	if exists(target) {
		t.Fatal("复制新增撤销后目标文件应被删除")
	}
	got, err := m.loadBatch(b.ID)
	if err != nil || got.Status != StatusUndone || got.UndoneAt == nil {
		t.Fatalf("批次状态应为 undone：%+v err=%v", got, err)
	}
	// 幂等：再次撤销仍然收敛到前态。
	rep2, err := m.Undo(b.ID)
	if err != nil || !rep2.AllOK() || !rep2.Reapplied {
		t.Fatalf("重复撤销应幂等成功：%+v err=%v", rep2, err)
	}
}

func TestCopyOverwriteRestoresPreviousBytes(t *testing.T) {
	m, root := newTestManager(t)
	src := filepath.Join(root, "src", "report.md")
	dst := filepath.Join(root, "dst")
	writeTestFile(t, src, "WRONG-NEW-CONTENT", 0o644)
	writeTestFile(t, filepath.Join(dst, "report.md"), "ORIGINAL-IMPORTANT", 0o600)

	res, err := m.Drop(DropRequest{DestDir: dst, Sources: []string{src}})
	if err != nil {
		t.Fatal(err)
	}
	e := res.Batch.Entries[0]
	if e.Kind != string(KindPlaceCopyOverwrite) || !e.Overwrite || e.PrevSHA256 != sha256String(t, "ORIGINAL-IMPORTANT") {
		t.Fatalf("应记录覆盖前备份：%+v", e)
	}
	if got := readTestFile(t, filepath.Join(dst, "report.md")); got != "WRONG-NEW-CONTENT" {
		t.Fatalf("投放后应为错误新内容，实为 %q", got)
	}

	rep, err := m.Undo(res.Batch.ID)
	if err != nil || !rep.AllOK() {
		t.Fatalf("撤销失败：%v %+v", err, rep)
	}
	if got := readTestFile(t, filepath.Join(dst, "report.md")); got != "ORIGINAL-IMPORTANT" {
		t.Fatalf("撤销后必须逐字节还原旧内容，实为 %q", got)
	}
	info, _ := os.Stat(filepath.Join(dst, "report.md"))
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("旧文件权限也应还原为 0600，实为 %o", info.Mode().Perm())
	}
	if readTestFile(t, src) != "WRONG-NEW-CONTENT" {
		t.Fatal("复制投放不应改动源文件")
	}
}

func TestMoveNewRestoresSourceAndRemovesTarget(t *testing.T) {
	m, root := newTestManager(t)
	src := filepath.Join(root, "src", "moved.bin")
	dst := filepath.Join(root, "dst")
	writeTestFile(t, src, "move-me", 0o644)

	res, err := m.Drop(DropRequest{DestDir: dst, Sources: []string{src}, Mode: ModeMove})
	if err != nil {
		t.Fatal(err)
	}
	e := res.Batch.Entries[0]
	if e.Kind != string(KindPlaceMoveNew) {
		t.Fatalf("应为移动新增：%s", e.Kind)
	}
	if exists(src) {
		t.Fatal("移动投放后源应已消失")
	}
	if !exists(filepath.Join(dst, "moved.bin")) {
		t.Fatal("移动投放后目标应存在")
	}
	if _, err := m.Undo(res.Batch.ID); err != nil {
		t.Fatal(err)
	}
	if got := readTestFile(t, src); got != "move-me" {
		t.Fatalf("撤销后源文件应还原，实为 %q", got)
	}
	if exists(filepath.Join(dst, "moved.bin")) {
		t.Fatal("撤销后目标处不应再有投放文件")
	}
}

func TestMoveOverwriteRestoresBothTrees(t *testing.T) {
	m, root := newTestManager(t)
	srcDir := filepath.Join(root, "src")
	dstDir := filepath.Join(root, "dst")
	src := filepath.Join(srcDir, "same.dat")
	tgt := filepath.Join(dstDir, "same.dat")
	writeTestFile(t, src, "DROPPED-WRONG", 0o644)
	writeTestFile(t, tgt, "TARGET-OLD-SECRET", 0o644)

	beforeSrc, err := TreeDigest(srcDir)
	if err != nil {
		t.Fatal(err)
	}
	beforeDst, err := TreeDigest(dstDir)
	if err != nil {
		t.Fatal(err)
	}
	before := mergedDigest(map[string]map[string]string{"src": beforeSrc, "dst": beforeDst})
	res, err := m.Drop(DropRequest{DestDir: dstDir, Sources: []string{src}, Mode: ModeMove})
	if err != nil {
		t.Fatal(err)
	}
	if res.Batch.Entries[0].Kind != string(KindPlaceMoveOverwrite) {
		t.Fatalf("类别应为移动覆盖：%s", res.Batch.Entries[0].Kind)
	}
	if _, err := m.Undo(res.Batch.ID); err != nil {
		t.Fatal(err)
	}
	afterSrc, err := TreeDigest(srcDir)
	if err != nil {
		t.Fatal(err)
	}
	afterDst, err := TreeDigest(dstDir)
	if err != nil {
		t.Fatal(err)
	}
	after := mergedDigest(map[string]map[string]string{"src": afterSrc, "dst": afterDst})
	if !DigestEqual(before, after) {
		t.Fatalf("移动覆盖撤销后双树摘要不一致：\nbefore=%v\nafter=%v", before, after)
	}
}

// ---- 批次级联 ----

func TestCascadeBatchSixMixedFilesOneUndo(t *testing.T) {
	m, root := newTestManager(t)
	srcDir := filepath.Join(root, "csrc")
	dstDir := filepath.Join(root, "cdst")
	files := []struct {
		name string
		mode Mode
		newC string
		oldC string // 空=目标原本不存在
	}{
		{"alpha.txt", ModeCopy, "A-new", ""},
		{"beta.txt", ModeCopy, "B-new", "B-old-backup"},
		{"gamma.txt", ModeMove, "G-new", ""},
		{"delta.txt", ModeMove, "D-new", "D-old-backup"},
		{"epsilon.log", ModeCopy, "E-new", ""},
		{"zeta.txt", ModeCopy, "Z-new", "Z-old-backup"},
	}
	var paths []string
	var modes []Mode
	for _, f := range files {
		writeTestFile(t, filepath.Join(srcDir, f.name), f.newC, 0o644)
		paths = append(paths, filepath.Join(srcDir, f.name))
		modes = append(modes, f.mode)
		if f.oldC != "" {
			writeTestFile(t, filepath.Join(dstDir, f.name), f.oldC, 0o644)
		}
	}
	beforeDst, _ := TreeDigest(dstDir)
	beforeSrc, _ := TreeDigest(srcDir)

	res, err := m.Drop(DropRequest{DestDir: dstDir, Sources: paths, EntryModes: modes})
	if err != nil {
		t.Fatal(err)
	}
	b := res.Batch
	if len(b.Entries) != 6 || b.ID == "" {
		t.Fatalf("同一批应含 6 条目共享 BatchID：%+v", b)
	}
	kinds := map[string]int{}
	for _, e := range b.Entries {
		kinds[e.Kind]++
	}
	if kinds[string(KindPlaceCopyNew)] != 2 || kinds[string(KindPlaceCopyOverwrite)] != 2 ||
		kinds[string(KindPlaceMoveNew)] != 1 || kinds[string(KindPlaceMoveOverwrite)] != 1 {
		t.Fatalf("四类操作覆盖数量不对：%v", kinds)
	}

	rep, err := m.Undo(b.ID)
	if err != nil || rep.Total != 6 || rep.Succeeded != 6 || rep.Failed != 0 {
		t.Fatalf("级联撤销应 6/6：rep=%+v err=%v", rep, err)
	}
	afterDst, _ := TreeDigest(dstDir)
	afterSrc, _ := TreeDigest(srcDir)
	if !DigestEqual(beforeDst, afterDst) || !DigestEqual(beforeSrc, afterSrc) {
		t.Fatalf("级联撤销后两棵树都必须回到操作前")
	}
	for _, f := range files {
		if f.oldC != "" {
			if got := readTestFile(t, filepath.Join(dstDir, f.name)); got != f.oldC {
				t.Fatalf("%s 应还原旧内容 %q，实为 %q", f.name, f.oldC, got)
			}
		}
	}
	evs, _ := m.Journal().Read()
	var drops, undos int
	for _, ev := range evs {
		if ev.Batch == b.ID && ev.Type == EventDrop {
			drops++
		}
		if ev.Batch == b.ID && ev.Type == EventUndo {
			undos++
		}
	}
	if drops != 1 || undos != 1 {
		t.Fatalf("同一批应只有 1 条 drop 与 1 条 undo 日志，实为 drop=%d undo=%d", drops, undos)
	}
}

// ---- 判定拒绝 / 冲突策略 ----

func TestRejectedByExtensionCreatesNoBatch(t *testing.T) {
	m, root := newTestManager(t)
	src := filepath.Join(root, "x.txt")
	dst := filepath.Join(root, "dst")
	writeTestFile(t, src, "x", 0o644)
	res, err := m.Drop(DropRequest{DestDir: dst, Sources: []string{src}, AllowExt: []string{".png"}})
	if err != nil {
		t.Fatal(err)
	}
	if res.Batch != nil || len(res.Rejected) != 1 || res.Reasons[src] == "" {
		t.Fatalf("扩展名拒绝不应产生批次：%+v", res)
	}
	if list, _ := m.List(); len(list) != 0 {
		t.Fatal("拒绝的投放不应出现在撤销列表")
	}
	if exists(filepath.Join(dst, "x.txt")) {
		t.Fatal("被拒文件不应落盘")
	}
}

func TestCollisionRenameAndSkip(t *testing.T) {
	m, root := newTestManager(t)
	src := filepath.Join(root, "src", "a.png")
	dst := filepath.Join(root, "dst")
	writeTestFile(t, src, "new", 0o644)
	writeTestFile(t, filepath.Join(dst, "a.png"), "old", 0o644)

	res, err := m.Drop(DropRequest{DestDir: dst, Sources: []string{src}, Collision: CollisionRename})
	if err != nil {
		t.Fatal(err)
	}
	if res.Batch.Entries[0].Target != filepath.Join(dst, "a (1).png") {
		t.Fatalf("改名策略应得到 a (1).png，实为 %s", res.Batch.Entries[0].Target)
	}
	if readTestFile(t, filepath.Join(dst, "a.png")) != "old" {
		t.Fatal("改名策略不得覆盖原文件")
	}

	m2, root2 := newTestManager(t)
	src2 := filepath.Join(root2, "src", "b.png")
	dst2 := filepath.Join(root2, "dst")
	writeTestFile(t, src2, "new2", 0o644)
	writeTestFile(t, filepath.Join(dst2, "b.png"), "old2", 0o644)
	res2, err := m2.Drop(DropRequest{DestDir: dst2, Sources: []string{src2}, Collision: CollisionSkip})
	if err != nil {
		t.Fatal(err)
	}
	if len(res2.Skipped) != 1 || res2.Batch != nil {
		t.Fatalf("skip 策略应跳过且无批次：%+v", res2)
	}
	if readTestFile(t, filepath.Join(dst2, "b.png")) != "old2" {
		t.Fatal("skip 策略不得改动目标")
	}
}

// ---- TTL 窗口 ----

func TestTTLWindowBoundary(t *testing.T) {
	// 窗口内（23h59m）可撤销。
	dir := t.TempDir()
	clock := &mutableClock{t: time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)}
	m, err := New(Config{StoreDir: filepath.Join(dir, "store1"), TTL: 24 * time.Hour, Now: clock.Now})
	if err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(dir, "s1.txt")
	dst := filepath.Join(dir, "d1")
	writeTestFile(t, src, "x", 0o644)
	res, err := m.Drop(DropRequest{DestDir: dst, Sources: []string{src}})
	if err != nil {
		t.Fatal(err)
	}
	clock.Advance(23*time.Hour + 59*time.Minute)
	if _, err := m.Undo(res.Batch.ID); err != nil {
		t.Fatalf("未超过一天应可撤销：%v", err)
	}

	// 超过一天（24h+1s）拒绝撤销并清除。
	dir2 := t.TempDir()
	clock2 := &mutableClock{t: time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)}
	m2, err := New(Config{StoreDir: filepath.Join(dir2, "store2"), TTL: 24 * time.Hour, Now: clock2.Now})
	if err != nil {
		t.Fatal(err)
	}
	src2 := filepath.Join(dir2, "s2.txt")
	dst2 := filepath.Join(dir2, "d2")
	writeTestFile(t, src2, "y", 0o644)
	res2, err := m2.Drop(DropRequest{DestDir: dst2, Sources: []string{src2}})
	if err != nil {
		t.Fatal(err)
	}
	clock2.Advance(24*time.Hour + time.Second)
	_, err = m2.Undo(res2.Batch.ID)
	if !errors.Is(err, ErrExpired) {
		t.Fatalf("超窗应返回 ErrExpired，实为 %v", err)
	}
	if _, err := m2.loadBatch(res2.Batch.ID); !errors.Is(err, ErrBatchNotFound) {
		t.Fatalf("超窗撤销应顺手清除批次目录，load 应 NotFound，实为 %v", err)
	}
}

func TestPurgeExpiredRemovesArtifactsButKeepsJournal(t *testing.T) {
	dir := t.TempDir()
	clock := &mutableClock{t: time.Now()}
	m, err := New(Config{StoreDir: filepath.Join(dir, "store"), Now: clock.Now})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		src := filepath.Join(dir, "src", string(rune('a'+i))+".txt")
		dst := filepath.Join(dir, "dst")
		writeTestFile(t, src, "z", 0o644)
		if _, err := m.Drop(DropRequest{DestDir: dst, Sources: []string{src}}); err != nil {
			t.Fatal(err)
		}
	}
	total, batchBytes, err := m.DiskUsage()
	if err != nil || batchBytes <= 0 || total < batchBytes {
		t.Fatalf("投放后应有工件占用：total=%d batch=%d err=%v", total, batchBytes, err)
	}
	clock.Advance(25 * time.Hour)
	n, err := m.PurgeExpired()
	if err != nil || n != 2 {
		t.Fatalf("应清除 2 个过期批次：n=%d err=%v", n, err)
	}
	_, batchAfter, err := m.DiskUsage()
	if err != nil || batchAfter != 0 {
		t.Fatalf("清除后批次工件应为 0，实为 %d err=%v", batchAfter, err)
	}
	evs, err := m.Journal().Read()
	if err != nil || len(evs) < 4 { // 2 drop + 2 expire
		t.Fatalf("审计日志应保留：%d 条 err=%v", len(evs), err)
	}
	var expires int
	for _, ev := range evs {
		if ev.Type == EventExpire {
			expires++
		}
	}
	if expires != 2 {
		t.Fatalf("应有 2 条 expire 日志，实为 %d", expires)
	}
}

// ---- 撤回后重新投放 ----

func TestRedropAfterUndoDoesNotNeedOriginal(t *testing.T) {
	m, root := newTestManager(t)
	srcDir := filepath.Join(root, "rsrc")
	dstDir := filepath.Join(root, "rdst")
	specs := []struct{ name, newC, oldC string }{
		{"fresh.txt", "FRESH-DROPPED", ""},
		{"old1.txt", "NEW-1", "OLD-1"},
		{"old2.txt", "NEW-2", "OLD-2"},
	}
	var paths []string
	for _, s := range specs {
		writeTestFile(t, filepath.Join(srcDir, s.name), s.newC, 0o644)
		paths = append(paths, filepath.Join(srcDir, s.name))
		if s.oldC != "" {
			writeTestFile(t, filepath.Join(dstDir, s.name), s.oldC, 0o644)
		}
	}
	res, err := m.Drop(DropRequest{DestDir: dstDir, Sources: paths})
	if err != nil {
		t.Fatal(err)
	}
	parentID := res.Batch.ID
	// 未撤销先重投必须被拒绝。
	if _, err := m.Redrop(parentID); !errors.Is(err, ErrNotUndone) {
		t.Fatalf("active 批次重投应报 ErrNotUndone，实为 %v", err)
	}
	if _, err := m.Undo(parentID); err != nil {
		t.Fatal(err)
	}
	// 模拟用户找不到原文件：删掉全部原始源。
	for _, s := range specs {
		if err := os.Remove(filepath.Join(srcDir, s.name)); err != nil {
			t.Fatal(err)
		}
	}
	nb, err := m.Redrop(parentID)
	if err != nil {
		t.Fatalf("无源文件也应能凭暂存重投：%v", err)
	}
	if nb.ParentID != parentID || len(nb.Entries) != 3 {
		t.Fatalf("重投批次应关联父批次且含 3 条目：%+v", nb)
	}
	for i, s := range specs {
		p := filepath.Join(dstDir, s.name)
		if got := readTestFile(t, p); got != s.newC {
			t.Fatalf("重投后 %s 应为 %q，实为 %q", s.name, s.newC, got)
		}
		if nb.Entries[i].SHA256 != sha256String(t, s.newC) {
			t.Fatalf("重投条目哈希不对：%s", s.name)
		}
	}
	parent, _ := m.loadBatch(parentID)
	if parent.Status != StatusRedropped || parent.RedroppedAt == nil {
		t.Fatalf("父批次应为 redropped 终态：%+v", parent)
	}
	// 重投本身也是可撤销投放：撤销新批次后目标回到撤回后状态。
	if _, err := m.Undo(nb.ID); err != nil {
		t.Fatalf("重投批次应可再撤销：%v", err)
	}
	if got := readTestFile(t, filepath.Join(dstDir, "old1.txt")); got != "OLD-1" {
		t.Fatalf("撤销重投后 old1 应回到撤回后旧内容，实为 %q", got)
	}
	if exists(filepath.Join(dstDir, "fresh.txt")) {
		t.Fatal("撤销重投后新增文件应移除")
	}
}

// ---- 持久化与部分失败 ----

func TestManagerReopenLoadsBatchesAndUndoes(t *testing.T) {
	dir := t.TempDir()
	cfg := Config{StoreDir: filepath.Join(dir, "store")}
	m1, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(dir, "src", "persist.txt")
	dst := filepath.Join(dir, "dst")
	writeTestFile(t, src, "persist-me", 0o644)
	res, err := m1.Drop(DropRequest{DestDir: dst, Sources: []string{src}})
	if err != nil {
		t.Fatal(err)
	}
	id := res.Batch.ID

	m2, err := New(Config{StoreDir: cfg.StoreDir})
	if err != nil {
		t.Fatal(err)
	}
	list, err := m2.List()
	if err != nil || len(list) != 1 || list[0].ID != id || !list[0].Undoable {
		t.Fatalf("重开后应看到 1 个可撤销批次：%+v err=%v", list, err)
	}
	if _, err := m2.Undo(id); err != nil {
		t.Fatalf("跨实例撤销应成功：%v", err)
	}
	if exists(filepath.Join(dst, "persist.txt")) {
		t.Fatal("跨实例撤销后目标应消失")
	}
}

func TestUndoPartialFailureKeepsBatchRetryable(t *testing.T) {
	m, root := newTestManager(t)
	src := filepath.Join(root, "src", "a.txt")
	dst := filepath.Join(root, "dst")
	writeTestFile(t, src, "new", 0o644)
	writeTestFile(t, filepath.Join(dst, "a.txt"), "old", 0o644)
	res, err := m.Drop(DropRequest{DestDir: dst, Sources: []string{src}})
	if err != nil {
		t.Fatal(err)
	}
	id := res.Batch.ID
	// 破坏前态备份，制造单条目不可恢复。
	prevAbs := artifactPath(m.cfg.StoreDir, id, res.Batch.Entries[0].PrevRel)
	if err := os.Remove(prevAbs); err != nil {
		t.Fatal(err)
	}
	rep, err := m.Undo(id)
	if err == nil {
		t.Fatal("备份缺失时 Undo 应返回错误")
	}
	if rep == nil || rep.Failed != 1 || rep.Succeeded != 0 {
		t.Fatalf("报告应显示 1 失败 0 成功：%+v", rep)
	}
	b, _ := m.loadBatch(id)
	if b.Status != StatusActive {
		t.Fatalf("部分失败后批次应保持 active 可重试，实为 %s", b.Status)
	}
	evs, _ := m.Journal().Read()
	var failedEv int
	for _, ev := range evs {
		if ev.Type == EventUndoFailed {
			failedEv++
		}
	}
	if failedEv != 1 {
		t.Fatal("应记录 undo_failed 日志")
	}
}

func TestListSortedAndSummaryFields(t *testing.T) {
	m, root := newTestManager(t)
	for _, name := range []string{"a.txt", "b.txt"} {
		src := filepath.Join(root, "src", name)
		dst := filepath.Join(root, "dst")
		writeTestFile(t, src, name, 0o644)
		if _, err := m.Drop(DropRequest{DestDir: dst, Sources: []string{src}}); err != nil {
			t.Fatal(err)
		}
		time.Sleep(2 * time.Millisecond) // 保证 CreatedAt 可排序区分
	}
	list, err := m.List()
	if err != nil || len(list) != 2 {
		t.Fatalf("List 应返回 2 条：%+v err=%v", list, err)
	}
	if list[0].CreatedAt.Before(list[1].CreatedAt) {
		t.Fatal("列表应按创建时间倒序")
	}
	for _, s := range list {
		if s.Files != 1 || s.Bytes <= 0 || s.TTLRemaining <= 0 || !s.Undoable {
			t.Fatalf("摘要字段异常：%+v", s)
		}
	}
}
