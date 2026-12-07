package update

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadTableFromJSON(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "baseline.json")
	raw := `{
      "versions": ["1.0.0", "1.1.0", "1.2.0"],
      "fullSizeMb": 120,
      "rows": [
        {"span": 1, "kind": "delta", "anchorRule": "prev", "sizeMb": 30, "required": false},
        {"span": 2, "kind": "baseline", "anchorRule": "target-2", "sizeMb": 50, "required": true}
      ]
    }`
	if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	tbl, err := LoadTable(path)
	if err != nil {
		t.Fatal(err)
	}
	sel := NewSelector(tbl)
	r, ok := sel.LookupSpan(2)
	if !ok || !r.Required || r.SizeMB != 50 {
		t.Fatalf("配置未正确加载：%+v", r)
	}
	pkg, err := sel.Select("1.0.0", "1.2.0")
	if err != nil {
		t.Fatal(err)
	}
	if pkg.Kind != KindBaseline || pkg.SizeMB != 50 {
		t.Fatalf("应按配置选基线包：%+v", pkg)
	}
}

func TestLoadTableRejectsBadJSON(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "bad.json")
	if err := os.WriteFile(path, []byte(`{"versions":["a"],"fullSizeMb":10,"rows":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadTable(path); err == nil {
		t.Fatal("非法配置应被拒绝")
	}
}
