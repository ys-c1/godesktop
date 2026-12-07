package rolllock

import (
	"errors"
	"testing"

	"godesktop/internal/datastore"
	"godesktop/internal/migrate"
)

func newSetup(t *testing.T) (*datastore.Store, *migrate.Engine, *Orchestrator) {
	t.Helper()
	store := datastore.New(t.TempDir())
	engine, err := migrate.New(migrate.DemoSteps()...)
	if err != nil {
		t.Fatal(err)
	}
	// 现场：新版已把数据迁移到 v2。
	err = store.Save(datastore.Data{
		Version: 2,
		Records: []datastore.Record{
			{ID: "p1", Kind: migrate.KindPrefs, Data: []byte(`{"theme":"dark","mode":"auto"}`)},
			{ID: "u1", Kind: migrate.KindUsage, Data: []byte(`{"events":3}`)},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return store, engine, New(store, engine)
}

func TestDowngradeStrategyRollsDataBack(t *testing.T) {
	store, _, o := newSetup(t)
	rep, err := o.Run(Plan{FromApp: 2, ToApp: 1, Strategy: StrategyDowngrade})
	if err != nil {
		t.Fatalf("回退数据策略应成功：%v", err)
	}
	// 回滚前后两次版本校验：2 -> 1。
	if rep.BeforeVer != 2 || rep.AfterVer != 1 {
		t.Fatalf("版本校验不对：%+v", rep)
	}
	if rep.BeforeCount != 2 || rep.AfterCount != 1 || rep.Lost != 1 {
		t.Fatalf("条数核对不对：%+v", rep)
	}
	if len(rep.Reverted) != 1 || rep.Reverted[0] != migrate.KindUsage {
		t.Fatalf("应报告 usage 集合被回退，实得 %v", rep.Reverted)
	}
	// 旧程序现在能按 v1 精确读到。
	if _, err := store.Load(1); err != nil {
		t.Fatalf("回退后旧程序应能读 v1：%v", err)
	}
	if !rep.Restarted || !o.Restart().RequireRestart() {
		t.Fatal("回滚后必须置重启标记")
	}
}

func TestCompatStrategyBlockedWithoutCompatRead(t *testing.T) {
	store, _, o := newSetup(t)
	rep, err := o.Run(Plan{FromApp: 2, ToApp: 1, Strategy: StrategyCompat})
	if !errors.Is(err, ErrBlocked) {
		t.Fatalf("保留数据但旧程序无兼容读，应被闸门拦截，实得 %v", err)
	}
	if !rep.Blocked {
		t.Fatal("报告应标记拦截")
	}
	// 数据保持 v2 未被改动。
	d, _ := store.LoadRaw()
	if d.Version != 2 {
		t.Fatalf("保留策略不得改动数据版本，实得 v%d", d.Version)
	}
}

func TestPreflightStopsOnVersionMismatch(t *testing.T) {
	_, _, o := newSetup(t)
	// 计划假定现场是 v3，但磁盘其实是 v2——安装器必须停下等人工。
	_, err := o.Preflight(Plan{FromApp: 3, ToApp: 1, Strategy: StrategyDowngrade})
	if !errors.Is(err, ErrBlocked) {
		t.Fatalf("预检版本对不上应拦截，实得 %v", err)
	}
}

func TestRestartGateRejectsStaleProcess(t *testing.T) {
	_, _, o := newSetup(t)
	if _, err := o.Run(Plan{FromApp: 2, ToApp: 1, Strategy: StrategyDowngrade}); err != nil {
		t.Fatal(err)
	}
	// 没重启就启动：拒绝，防止读旧进程缓存。
	if err := o.Restart().VerifyAfterRestart(false, 1); !errors.Is(err, ErrBlocked) {
		t.Fatalf("未重启应拦截，实得 %v", err)
	}
	// 重启了但版本不符：拒绝。
	if err := o.Restart().VerifyAfterRestart(true, 2); !errors.Is(err, ErrBlocked) {
		t.Fatalf("版本不符应拦截，实得 %v", err)
	}
	// 重启且版本正确：放行并消费标记。
	if err := o.Restart().VerifyAfterRestart(true, 1); err != nil {
		t.Fatalf("正确重启应放行：%v", err)
	}
	if o.Restart().RequireRestart() {
		t.Fatal("放行后不应再要求重启")
	}
}

func TestReconcile23Percent(t *testing.T) {
	// 100 台里 23 台只回退程序不回退数据 -> 启动失败 23%。
	sample := FailureSample{Total: 100, Failed: 23}
	rate, outcomes, err := Reconcile(sample, 23)
	if err != nil {
		t.Fatal(err)
	}
	if rate != 23 {
		t.Fatalf("失败占比应为 23%%，实得 %d%%", rate)
	}
	if len(outcomes) != 2 || outcomes[0].FailRatePct != 0 || !outcomes[1].Blocked {
		t.Fatalf("两版策略摊开不对：%+v", outcomes)
	}
	// 上报数与实测对不上要报错。
	if _, _, err := Reconcile(sample, 20); err == nil {
		t.Fatal("实测与上报占比不一致应报错")
	}
	if _, _, err := Reconcile(FailureSample{Total: 0}, 23); err == nil {
		t.Fatal("非法样本应报错")
	}
}

func TestPlanValidate(t *testing.T) {
	if err := (Plan{FromApp: 1, ToApp: 2, Strategy: StrategyDowngrade}).Validate(); err == nil {
		t.Fatal("目标版本高于当前应报错")
	}
	if err := (Plan{FromApp: 2, ToApp: 1, Strategy: "weird"}).Validate(); err == nil {
		t.Fatal("未知策略应报错")
	}
}
