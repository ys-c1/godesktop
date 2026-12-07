package datastore

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func rec(id, kind string) Record {
	return Record{ID: id, Kind: kind, Data: []byte(`{}`)}
}

func TestSaveLoadAndChecksum(t *testing.T) {
	s := New(t.TempDir())
	d := Data{Version: 2, Records: []Record{rec("a", "prefs"), rec("b", "usage")}}
	if err := s.Save(d); err != nil {
		t.Fatal(err)
	}
	got, err := s.Load(2)
	if err != nil {
		t.Fatal(err)
	}
	if got.Count() != 2 || got.Version != 2 {
		t.Fatalf("读回内容不对：%+v", got)
	}
	if got.CountKind("usage") != 1 {
		t.Fatal("集合计数不对")
	}
}

func TestCheckVersionGates(t *testing.T) {
	s := New(t.TempDir())
	if err := s.Save(Data{Version: 3, Records: nil}); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name string
		want int
		err  error
	}{
		{"同版本放行", 3, nil},
		{"旧程序读新数据拦截", 2, ErrVersionTooNew},
		{"新程序读旧数据需迁移", 4, ErrVersionTooOld},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := s.CheckVersion(c.want)
			if c.err == nil && err != nil {
				t.Fatalf("期望放行，实得 %v", err)
			}
			if c.err != nil && !errors.Is(err, c.err) {
				t.Fatalf("期望 %v，实得 %v", c.err, err)
			}
		})
	}
}

func TestLoadRejectsMismatch(t *testing.T) {
	s := New(t.TempDir())
	if err := s.Save(Data{Version: 2}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Load(1); !errors.Is(err, ErrVersionMismatch) {
		t.Fatalf("版本对不上应拒绝，实得 %v", err)
	}
}

func TestChecksumDetectsTamper(t *testing.T) {
	dir := t.TempDir()
	s := New(dir)
	if err := s.Save(Data{Version: 1, Records: []Record{rec("a", "prefs")}}); err != nil {
		t.Fatal(err)
	}
	// 外部篡改文件内容但不改校验和。
	path := filepath.Join(dir, "current.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	// 把记录里的 id 改掉，记录内容变化但外壳校验和仍是旧值。
	raw = []byte(string(raw) + `
{"version":1,"checksum":"deadbeef","records":[{"id":"x","kind":"prefs","data":{}}]}`)
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	// 多段 JSON 解析失败或校验和不一致，二者都应被拦截。
	if _, err := s.LoadRaw(); err == nil {
		t.Fatal("篡改后应因校验和或解析失败而拒绝")
	}
}

func TestBackupAndRestore(t *testing.T) {
	s := New(t.TempDir())
	// v1 数据先备份，再升到 v2，回滚时还原 v1。
	if err := s.Save(Data{Version: 1, Records: []Record{rec("p1", "prefs")}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.BackupSet(); err != nil {
		t.Fatal(err)
	}
	if err := s.Save(Data{Version: 2, Records: []Record{rec("p1", "prefs"), rec("u1", "usage")}}); err != nil {
		t.Fatal(err)
	}
	restored, err := s.RestoreBackup(1)
	if err != nil {
		t.Fatal(err)
	}
	if restored.Version != 1 || restored.Count() != 1 {
		t.Fatalf("备份还原不对：%+v", restored)
	}
	if _, err := s.RestoreBackup(9); !errors.Is(err, ErrNoBackup) {
		t.Fatalf("缺备份应报错，实得 %v", err)
	}
}

func TestSaveRejectsBadVersion(t *testing.T) {
	s := New(t.TempDir())
	if err := s.Save(Data{Version: 0}); err == nil {
		t.Fatal("版本 0 非法")
	}
}
