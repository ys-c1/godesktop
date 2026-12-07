package migrate

import (
	"testing"

	"godesktop/internal/datastore"
)

func TestEngineRejectsBrokenChain(t *testing.T) {
	bad := Step{From: 2, To: 3} // 缺 v1 起点
	if _, err := New(bad); err == nil {
		t.Fatal("断链/缺处理器应报错")
	}
	good := Step{From: 1, To: 2, Up: func(r []datastore.Record) ([]datastore.Record, error) { return r, nil },
		Down: func(r []datastore.Record) ([]datastore.Record, int, error) { return r, 0, nil }}
	if _, err := New(good); err != nil {
		t.Fatalf("合法步骤应通过：%v", err)
	}
}

func TestUpgradeDowngradeRoundTrip(t *testing.T) {
	engine, err := New(DemoSteps()...)
	if err != nil {
		t.Fatal(err)
	}
	if engine.MaxVersion() != 2 {
		t.Fatalf("最高版本应为 2，实得 %d", engine.MaxVersion())
	}
	start := datastore.Data{
		Version: 1,
		Records: []datastore.Record{
			{ID: "p1", Kind: KindPrefs, Data: []byte(`{"theme":"dark"}`)},
		},
	}
	up, err := engine.Upgrade(start, 2)
	if err != nil {
		t.Fatal(err)
	}
	if up.Version != 2 || len(up.Records) != 2 {
		t.Fatalf("升级后应有 2 条（含新增 usage），实得 %+v", up)
	}

	down, lost, err := engine.Downgrade(up, 1)
	if err != nil {
		t.Fatal(err)
	}
	if down.Version != 1 || len(down.Records) != 1 {
		t.Fatalf("回退后应只剩 1 条 prefs，实得 %+v", down)
	}
	if lost != 1 {
		t.Fatalf("usage 集合无法落回 v1，丢失条数应为 1，实得 %d", lost)
	}
	if string(down.Records[0].Data) != `{"theme":"dark"}` {
		t.Fatalf("prefs 应还原为 v1 结构，实得 %s", down.Records[0].Data)
	}
}

func TestDirectionGuards(t *testing.T) {
	engine, _ := New(DemoSteps()...)
	d := datastore.Data{Version: 2}
	if _, err := engine.Upgrade(d, 1); err == nil {
		t.Fatal("Upgrade 降版本应报错")
	}
	d1 := datastore.Data{Version: 1}
	if _, _, err := engine.Downgrade(d1, 2); err == nil {
		t.Fatal("Downgrade 升版本应报错")
	}
}
