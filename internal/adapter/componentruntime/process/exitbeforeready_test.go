package process_test

import (
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/componentruntime/process"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// 準備ができる前にプロセスが自分で終わると、終了コードを載せた failed、終了コードのない failed（起動の失敗）の順に
// 続けて流れる。usecase.Cluster が、終了コードを起動の失敗の理由と一緒に画面に出すのに、この順を使う。
func TestExitBeforeReadyReportsTheExitFirst(t *testing.T) {
	ctx := testContext(t)
	exits := definition(t, "exits")
	exits.Args = []string{"--listen=not-an-address"}
	r := newRuntime(t, process.Config{}, exits)
	must(t, r.Build(ctx, exits.Name, plan(exits.Name, goodSource(t)), domain.Settings{}), "Build")
	states, err := r.States(ctx)
	must(t, err, "States")
	if _, err := r.Start(ctx, exits.Name); err == nil {
		t.Fatal("Start of a component that exits at once succeeded")
	}

	if c := <-states; c.State != domain.StateInitializing {
		t.Fatalf("got first change %+v, want initializing", c)
	}
	if c := <-states; c.State != domain.StateFailed || c.Exit == nil || c.Exit.Code != 1 {
		t.Errorf("got second change %+v, want failed with exit code 1", c)
	}
	if c := <-states; c.State != domain.StateFailed || c.Exit != nil || !c.Build.StartedAfter || c.Reason == "" {
		t.Errorf("got third change %+v, want failed with a reason and no exit", c)
	}
}
