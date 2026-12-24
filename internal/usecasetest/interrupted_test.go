package usecasetest_test

import (
	"context"
	"errors"
	"reflect"
	"testing"

	identifierbuiltin "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/objectidentifier/builtin"
	probefake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/probecatalog/fake"
	tracerfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/fake"
	storefake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracestore/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

// neverFinished は、トレースを完了できない port.TraceStore。記録の途中で強制終了したバックエンドの代わりに使う。
type neverFinished struct{ port.TraceStore }

func (neverFinished) Finish(context.Context, domain.TraceID, domain.TraceResult) error {
	return errDisk
}

// 途中のまま残ったトレースを完了すると、同じ処理を最後まで記録したときと同じ関連付けになり、途中で終わったことが残る。
// 終わったトレースは変えない。
func TestFinishInterrupted(t *testing.T) {
	ctx := testContext(t)
	store := storefake.New()
	record := func(store port.TraceStore) (domain.Trace, error) {
		tracer := tracerfake.New(kcmProcess)
		rec := newRecorder(t, usecase.RecorderConfig{
			Tracer: tracer, Probes: probefake.New(kcmProbes...), Rules: builtinRules(t), Objects: identifierbuiltin.Identifier{}, Store: store,
		})
		recording, err := rec.Start(ctx, deploymentHeader, []usecase.Target{{Process: kcmProcess, Source: deploymentHeader.Source}})
		if err != nil {
			t.Fatal(err)
		}
		// ID が s10 を超えても、届いた順に読み戻すことも確かめる。
		for range 4 {
			tracer.Run(kcmProcess, workqueueAdd("default/web"))
			tracer.Run(kcmProcess, syncDeployment("default/web"))
			tracer.Run(kcmProcess, tracerfake.Call{Function: fnLeaseRenew, Goroutine: 5})
		}
		tr, err := recording.Stop(ctx)
		tr.ID = recording.ID()
		return tr, err
	}
	whole, err := record(store)
	if err != nil {
		t.Fatal(err)
	}
	left, err := record(neverFinished{store})
	if !errors.Is(err, errDisk) {
		t.Fatalf("Stop = %v, want the trace left unfinished", err)
	}

	// 次のバックエンド。
	next := newRecorder(t, usecase.RecorderConfig{
		Tracer: tracerfake.New(), Probes: probefake.New(kcmProbes...), Rules: builtinRules(t), Objects: identifierbuiltin.Identifier{}, Store: store,
	})
	if err := next.FinishInterrupted(ctx); err != nil {
		t.Fatal(err)
	}
	got, err := store.Get(ctx, left.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := got.Validate(); err != nil {
		t.Error(err)
	}
	if got.Result == nil || !got.Result.Interrupted {
		t.Fatalf("result = %+v, want an interrupted one", got.Result)
	}
	if last := got.Steps[len(got.Steps)-1].Time; !got.Result.FinishedAt.Equal(last) {
		t.Errorf("finished at %v, want the time of the last step %v", got.Result.FinishedAt, last)
	}
	want := *whole.Result
	want.Interrupted, want.FinishedAt = true, got.Result.FinishedAt
	if len(want.Links) != 4 || !reflect.DeepEqual(*got.Result, want) {
		t.Errorf("result = %+v\nwant   %+v", *got.Result, want)
	}
	if again, err := store.Get(ctx, whole.ID); err != nil || !reflect.DeepEqual(again.Result, whole.Result) {
		t.Errorf("the finished trace changed: %+v, %v", again.Result, err)
	}
}
