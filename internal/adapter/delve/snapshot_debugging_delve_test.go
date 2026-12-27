//go:build linux && (delve_v1_26 || delve_v1_27 || delve_old)

// ブレークポイントを置いたプロセスのスナップショットを、エージェントで取って開くことを、本物の Delve と gcore で確かめる。
// 動かし方は contract_delve_test.go と同じ。
package delve_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent/procdump"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/delve"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// cannotDump は、試している Delve にコアダンプを取る操作（DumpStart、v1.6.1 から）がないか。
var cannotDump = testDelveVersion == "v1.5.0"

// コアダンプを取れない Delve では、スナップショットは「デバッガが付いている」というエラー（domain.ErrDebuggerAttached）で断る。
// 断っても、対象とブレークポイントは、取れたときと同じように使える。
func TestSnapshotOfADebuggedProcess(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	tg := startTarget(t)
	tg.send(t, "ready")
	dlv := dlvPath(t)
	cfg := delve.Config{Launcher: func(string) []string { return []string{dlv} }, SocketParent: t.TempDir(), StartTimeout: time.Minute}
	dir := filepath.Join(t.TempDir(), "snapshots")
	a, err := agent.New(agent.Config{
		Components: []domain.ComponentName{tg.process.Component},
		Runtime:    targetRuntime{process: tg.process},
		Debugger:   delve.NewDebugger(cfg),
		Snapshots: agent.SnapshotConfig{
			Dir:    dir,
			Dumper: procdump.New(procdump.Config{}),
			Opener: delve.NewCoreOpener(cfg),
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = a.Close(context.WithoutCancel(ctx)) })
	if _, err := a.Start(ctx, tg.process.Component); err != nil {
		t.Fatal(err)
	}
	id, err := a.AttachDebug(ctx, tg.process)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.SetBreakpoint(ctx, id, domain.Location{Function: probeFunction}); err != nil {
		t.Fatal(err)
	}
	stops, err := a.Stopped(ctx, id)
	if err != nil {
		t.Fatal(err)
	}

	// 動いているあいだに取っても、止まった通知は出ず、取ったあとは動き続ける。
	if cannotDump {
		refuseDump(ctx, t, a, "running", tg.process)
	} else if _, ok := stackWith(ctx, t, takeAndOpen(ctx, t, a, "running", tg.process), probeFunction); ok {
		t.Errorf("a goroutine of the running process is in %s", probeFunction)
	}
	if !cannotDump {
		// 取り消したら、書きかけのダンプを残さない。
		if err := a.FreezeForSnapshot(ctx, []domain.Process{tg.process}); err != nil {
			t.Fatal(err)
		}
		canceled, cancel := context.WithCancel(ctx)
		cancel()
		if _, err := a.DumpForSnapshot(canceled, "canceled", tg.process); !errors.Is(err, context.Canceled) {
			t.Errorf("DumpForSnapshot = %v, want context.Canceled", err)
		}
		if err := a.ThawAfterSnapshot(ctx); err != nil {
			t.Fatal(err)
		}
		if left, err := os.ReadDir(filepath.Join(dir, "canceled")); err != nil || len(left) != 0 {
			t.Errorf("the canceled dump left %v (%v)", left, err)
		}
	}
	select {
	case e := <-stops.C:
		t.Fatalf("taking a snapshot reported a stop: %+v", e)
	default:
	}

	// 取ったあともブレークポイントは残っていて、止まる。止まっているあいだに取ったものには、止まった関数の引数がある。
	tg.write(t, "web-1")
	var stop domain.StopEvent
	select {
	case stop = <-stops.C:
	case <-ctx.Done():
		t.Fatal("the breakpoint did not stop the process after the snapshot")
	}
	if cannotDump {
		refuseDump(ctx, t, a, "held", tg.process)
	} else {
		values, ok := stackWith(ctx, t, takeAndOpen(ctx, t, a, "held", tg.process), probeFunction)
		if !ok {
			t.Fatalf("no goroutine of the stopped process is in %s", probeFunction)
		}
		if r := findValue(values.Args, "r"); r == nil || r.Unreadable != "" {
			t.Errorf("args of %s in the snapshot = %+v, want a readable r", probeFunction, values.Args)
		}
	}

	// 止まったままなので、スタックを読めて、続きを実行できる。
	if _, _, err := a.Stack(ctx, id, stop.Goroutine, 0); err != nil {
		t.Errorf("the process is no longer stopped after the snapshot: %v", err)
	}
	if err := a.Continue(ctx, id); err != nil {
		t.Fatal(err)
	}
	tg.answer(t)
}

// take は、バックエンドと同じ順にスナップショットを取り、DumpForSnapshot の結果を返す。
func take(ctx context.Context, t *testing.T, a *agent.Agent, id domain.SnapshotID, p domain.Process) (domain.ComponentDump, error) {
	t.Helper()
	if err := a.FreezeForSnapshot(ctx, []domain.Process{p}); err != nil {
		t.Fatalf("FreezeForSnapshot: %v", err)
	}
	dump, err := a.DumpForSnapshot(ctx, id, p)
	if thawErr := a.ThawAfterSnapshot(ctx); thawErr != nil {
		t.Errorf("ThawAfterSnapshot: %v", thawErr)
	}
	return dump, err
}

// refuseDump は、スナップショットが domain.ErrDebuggerAttached で断られることを確かめる。
func refuseDump(ctx context.Context, t *testing.T, a *agent.Agent, id domain.SnapshotID, p domain.Process) {
	t.Helper()
	if _, err := take(ctx, t, a, id, p); !errors.Is(err, domain.ErrDebuggerAttached) {
		t.Fatalf("DumpForSnapshot with Delve %s = %v, want ErrDebuggerAttached", testDelveVersion, err)
	}
}

// takeAndOpen は、バックエンドと同じ順にスナップショットを取り、開く。
func takeAndOpen(ctx context.Context, t *testing.T, a *agent.Agent, id domain.SnapshotID, p domain.Process) port.SnapshotView {
	t.Helper()
	start := time.Now()
	dump, err := take(ctx, t, a, id, p)
	if err != nil {
		t.Fatalf("DumpForSnapshot: %v", err)
	}
	t.Logf("%s: paused %s, dump %d bytes, %d bytes on disk", id, time.Since(start), dump.Size, dump.DiskUsage)
	v, err := a.OpenSnapshot(ctx, id, p.Component)
	if err != nil {
		t.Fatalf("OpenSnapshot: %v", err)
	}
	return openedView{a, v}
}

// openedView は、エージェントが開いたダンプを port.SnapshotView として読む。
type openedView struct {
	a  *agent.Agent
	id agent.SnapshotViewID
}

func (v openedView) Goroutines(ctx context.Context) ([]domain.Goroutine, error) {
	return v.a.SnapshotGoroutines(ctx, v.id)
}

func (v openedView) Stack(ctx context.Context, g domain.GoroutineID, depth int) ([]domain.Frame, []domain.FrameValues, error) {
	return v.a.SnapshotStack(ctx, v.id, g, depth)
}

func (v openedView) LoadValue(ctx context.Context, ref domain.ValueRef) (domain.Value, error) {
	return v.a.SnapshotLoadValue(ctx, v.id, ref)
}

func (v openedView) Close(ctx context.Context) error { return v.a.CloseSnapshot(ctx, v.id) }

// stackWith は、function のフレームがある goroutine を探し、そのフレームの値を返す。goroutine が1つもなければ失敗にする。
func stackWith(ctx context.Context, t *testing.T, v port.SnapshotView, function string) (domain.FrameValues, bool) {
	t.Helper()
	gs, err := v.Goroutines(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(gs) == 0 {
		t.Fatal("the snapshot has no goroutines")
	}
	for _, g := range gs {
		frames, values, err := v.Stack(ctx, g.ID, 0)
		if err != nil {
			t.Fatalf("Stack(%d): %v", g.ID, err)
		}
		for i, f := range frames {
			if f.Function == function {
				return values[i], true
			}
		}
	}
	return domain.FrameValues{}, false
}
