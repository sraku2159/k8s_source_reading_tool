package usecasetest_test

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	probefake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/probecatalog/fake"
	tracerfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/fake"
	storefile "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracestore/file"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

// smallDisk は、すぐいっぱいになる本物のファイルシステム（tmpfs）をマウントして、そのディレクトリを返す。root でなければ飛ばす。
func smallDisk(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := syscall.Mount("tmpfs", dir, "tmpfs", 0, "size=256k"); err != nil {
		t.Skipf("mount a small tmpfs (needs root): %v", err)
	}
	t.Cleanup(func() { _ = syscall.Unmount(dir, syscall.MNT_DETACH) })
	return dir
}

// fill は、dir のファイルシステムの空きがなくなるまで書いたファイルのパスを返す。
func fill(t *testing.T, dir string) string {
	t.Helper()
	f, err := os.Create(filepath.Join(dir, "filler"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	for err == nil {
		_, err = io.WriteString(f, "0123456789abcdef")
	}
	if !errors.Is(err, syscall.ENOSPC) {
		t.Fatalf("fill the disk: %v, want no space left", err)
	}
	return f.Name()
}

// 記録の途中にディスクの空きがなくなると、トレースは記録の途中のまま残る。空きができれば、次の記録を始めるときに、保存できていた
// ステップまでのトレースとして完了する（バックエンドを起動し直さなくてよい）。本物のファイルの保存先で確かめる。
func TestTracingFinishesTheTraceLeftByAFullDisk(t *testing.T) {
	ctx := testContext(t)
	disk := smallDisk(t)
	store, err := storefile.New(filepath.Join(disk, "traces"))
	if err != nil {
		t.Fatal(err)
	}
	fake := tracerfake.New(kcmProcess)
	tracing, err := usecase.NewTracing(usecase.TracingConfig{
		Recorder: newRecorder(t, usecase.RecorderConfig{Tracer: fake, Probes: probefake.New(kcmProbes...), Rules: builtinRules(t), Store: store}),
		Targets:  fixedTargets{{Process: kcmProcess, Source: deploymentHeader.Source}}, QuietPeriod: time.Hour, MaxDuration: time.Hour,
	})
	if err != nil {
		t.Fatal(err)
	}
	id, err := tracing.Start(ctx, deploymentHeader)
	if err != nil {
		t.Fatal(err)
	}
	fake.Run(kcmProcess, workqueueAdd("default/web"))
	waitSteps(t, store, id, 1)
	filler := fill(t, disk)
	for range 200 { // 確保してあるブロックの残りに入る分より多く書く。
		fake.Run(kcmProcess, workqueueAdd("default/web"))
	}
	if _, err := tracing.Stop(ctx); !errors.Is(err, syscall.ENOSPC) {
		t.Fatalf("Stop on a full disk = %v, want no space left", err)
	}
	if tr, err := store.Get(ctx, id); err != nil || tr.Result != nil {
		t.Fatalf("trace on a full disk = %+v, %v, want an unfinished one", tr.Result, err)
	}

	if err := os.Remove(filler); err != nil {
		t.Fatal(err)
	}
	next, err := tracing.Start(ctx, deploymentHeader)
	if err != nil {
		t.Fatal(err)
	}
	left, err := store.Get(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if left.Result == nil || !left.Result.Interrupted || len(left.Steps) == 0 {
		t.Errorf("the left trace has %d steps and the result %+v, want an interrupted one", len(left.Steps), left.Result)
	}
	if tr, err := store.Get(ctx, next); err != nil || tr.Result != nil {
		t.Errorf("the new trace = %+v, %v, want it still being recorded", tr.Result, err)
	}
	if tr, err := tracing.Stop(ctx); err != nil || tr.Result == nil || tr.Result.Interrupted {
		t.Errorf("Stop of the new trace = %+v, %v", tr.Result, err)
	}
	if list, err := store.List(ctx, domain.TraceFilter{}); err != nil || len(list) != 2 {
		t.Errorf("traces = %+v, %v, want 2", list, err)
	}
}

// 完了できないまま残ったトレースは、空きができれば、次の記録を始めなくても完了する。本物のいっぱいのディスクで確かめる。時間は
// synctest で進める。
func TestRetryUnfinishedAfterAFullDisk(t *testing.T) {
	disk := smallDisk(t)
	store, err := storefile.New(filepath.Join(disk, "traces"))
	if err != nil {
		t.Fatal(err)
	}
	synctest.Test(t, func(t *testing.T) {
		ctx := t.Context()
		tracing, tracer, captures := captureTracing(t, store)
		go tracing.RetryUnfinished(ctx)
		id, err := tracing.Start(ctx, deploymentHeader)
		if err != nil {
			t.Fatal(err)
		}
		tracer.Run(kcmProcess, workqueueAdd("default/web"))
		waitSteps(t, store, id, 1)
		addKnownOutcome(t, tracing, captures, id)
		filler := fill(t, disk)
		if _, err := tracing.Stop(ctx); !errors.Is(err, syscall.ENOSPC) {
			t.Fatalf("Stop on a full disk = %v, want no space left", err)
		}
		time.Sleep(time.Minute)
		synctest.Wait()
		if tr, err := store.Get(ctx, id); err != nil || tr.Result != nil {
			t.Fatalf("trace on a full disk = %+v, %v, want an unfinished one", tr.Result, err)
		}
		if err := os.Remove(filler); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Minute)
		synctest.Wait()
		tr, err := store.Get(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		checkKnownOutcome(t, tr)
	})
}
