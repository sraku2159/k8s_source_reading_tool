package usecasetest_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

// beforeRuns は、ClusterConfig.BeforeRun に渡った対象と、そのときの様子を覚える。
type beforeRuns struct {
	h     *harness
	calls []beforeRunCall
}

type beforeRunCall struct {
	usecase.Launch
	state domain.ComponentState
	// listed は、そのとき Targets が同じ対象を返したか。
	listed bool
	// restarting は、そのとき Restarting が返したもの。
	restarting bool
}

func (b *beforeRuns) beforeRun(ctx context.Context, l usecase.Launch) {
	st, err := b.h.runtime.State(ctx, l.Target.Process.Component)
	if err != nil {
		b.h.t.Errorf("State: %v", err)
	}
	b.calls = append(b.calls, beforeRunCall{Launch: l, state: st, listed: slices.Contains(b.h.cluster.Targets(), l.Target), restarting: b.h.cluster.Restarting()})
}

// take は、覚えたものを返して忘れる。どれも、動き出す前に、Targets に入ってから呼ばれたことを確かめる。
func (b *beforeRuns) take() []domain.ComponentName {
	b.h.t.Helper()
	var out []domain.ComponentName
	for _, c := range b.calls {
		if c.restarting != c.Again {
			b.h.t.Errorf("Restarting while %s starts = %v, want %v only for a restart of the same build", c.Target.Process.Component, c.restarting, c.Again)
		}
		if c.state != domain.StateInitializing || !c.listed {
			b.h.t.Errorf("BeforeRun(%+v) with state %q and listed in Targets %v, want %q and true", c.Target, c.state, c.listed, domain.StateInitializing)
		}
		out = append(out, c.Target.Process.Component)
	}
	b.calls = nil
	return out
}

func newBeforeRuns(t *testing.T) *beforeRuns {
	b := &beforeRuns{}
	b.h = newHarness(t, withBeforeRun(b.beforeRun))
	return b
}

// TestBeforeRunIsCalledWhileHeld は、どの起動のし方でも、動かす前のプロセスを BeforeRun に渡し、そのプロセスを動かすことを
// 確かめる（docs/decisions/0037-hold-at-start.md）。
func TestBeforeRunIsCalledWhileHeld(t *testing.T) {
	b := newBeforeRuns(t)
	h, ctx := b.h, testContext(t)
	if _, err := h.start(ctx, domain.SourceSpec{Location: upstream, Ref: "master"}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	var order []domain.ComponentName
	for _, target := range h.cluster.Targets() {
		order = append(order, target.Process.Component)
	}
	if got := b.take(); len(got) != len(controlPlane) || !slices.Equal(got, order) {
		t.Errorf("BeforeRun during Start for %v, want every component in the start order %v", got, order)
	}

	p, err := h.cluster.Rebuild(ctx, kcm, domain.Settings{})
	if err != nil {
		t.Fatalf("Rebuild: %v", err)
	}
	if got := b.calls; len(got) != 1 || got[0].Target.Process != p || got[0].Again {
		t.Errorf("BeforeRun during Rebuild = %+v, want the new process %+v", got, p)
	}
	b.take()

	if err := h.runtime.Exit(kcm, 1); err != nil {
		t.Fatal(err)
	}
	if _, restarted, err := h.cluster.RestartFailed(ctx, kcm); err != nil || !restarted {
		t.Fatalf("RestartFailed = %v, %v", restarted, err)
	}
	if len(b.calls) != 1 || !b.calls[0].Again {
		t.Errorf("BeforeRun during RestartFailed = %+v, want one launch of the same build", b.calls)
	}
	if got := b.take(); !slices.Equal(got, []domain.ComponentName{kcm}) {
		t.Errorf("BeforeRun during RestartFailed for %v, want %s", got, kcm)
	}
	if h.cluster.Restarting() {
		t.Error("Restarting after RestartFailed returned, want false")
	}
}

// TestComponentThatExitsAtOnce は、起動してすぐ終わるコンポーネントも、動かす前に BeforeRun に渡り、そのあと追跡の対象から
// 外れることと、起動がエラーを返すことを確かめる。
func TestComponentThatExitsAtOnce(t *testing.T) {
	b := newBeforeRuns(t)
	h, ctx := b.h, testContext(t)
	if err := h.runtime.ExitOnNextRelease(kcm); err != nil {
		t.Fatal(err)
	}
	if _, err := h.start(ctx, domain.SourceSpec{Location: upstream, Ref: "master"}); err == nil {
		t.Fatal("Start succeeded though a component exited at once")
	}
	if got := b.take(); !slices.Contains(got, kcm) {
		t.Errorf("BeforeRun for %v, want %s among them", got, kcm)
	}
	if p := processOf(h.cluster.Targets(), kcm); p != (domain.Process{}) {
		t.Errorf("Targets still has the process that exited: %+v", p)
	}
	if st, err := h.runtime.State(ctx, kcm); err != nil || st != domain.StateFailed {
		t.Errorf("state of %s = %q, %v, want %q", kcm, st, err, domain.StateFailed)
	}
}

// TestWatchersHearAfterBeforeRun は、起動したプロセスを、BeforeRun が戻ってから WatchTargets に知らせることを確かめる。
// 通知を受けてデバッガをアタッチする Breakpoints が、BeforeRun の追跡より先にアタッチしないようにするため
// （docs/experiments/0017-ebpf-delve-coexist.md）。
func TestWatchersHearAfterBeforeRun(t *testing.T) {
	ctx := testContext(t)
	var changed <-chan struct{}
	drain := func() bool {
		select {
		case <-changed: // Rebuild の前は nil なので選ばれない。
			return true
		default:
			return false
		}
	}
	h := newHarness(t,
		// Lease は、前のプロセスを止めてから新しいプロセスを作るまでのあいだに消す。止めたときの通知をここで読み捨てる。
		withLeases(leaseFunc(func() { drain() })),
		withBeforeRun(func(context.Context, usecase.Launch) {
			if drain() {
				t.Error("a watcher heard of the process before BeforeRun returned")
			}
		}))
	if _, err := h.start(ctx, domain.SourceSpec{Location: upstream, Ref: "master"}); err != nil {
		t.Fatal(err)
	}
	changed = h.cluster.WatchTargets(ctx)
	if _, err := h.cluster.Rebuild(ctx, kcm, domain.Settings{}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-changed:
	case <-time.After(5 * time.Second):
		t.Error("watchers did not hear of the new process")
	}
}

// leaseFunc は、Lease を消す代わりに呼ぶ関数（port.LeaseRemover）。
type leaseFunc func()

func (f leaseFunc) RemoveLease(context.Context, domain.LeaseRef) error {
	f()
	return nil
}

// TestCancelledWhileHeld は、待たせているあいだに操作が取り消されたら、待たせたままのプロセスを残さないことを確かめる。
func TestCancelledWhileHeld(t *testing.T) {
	ctx, cancel := context.WithCancel(testContext(t))
	h := newHarness(t, withBeforeRun(func(_ context.Context, l usecase.Launch) {
		if l.Target.Process.Component == kcm {
			cancel()
		}
	}))
	if _, err := h.start(ctx, domain.SourceSpec{Location: upstream, Ref: "master"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("Start = %v, want context.Canceled", err)
	}
	if st, err := h.runtime.State(testContext(t), kcm); err != nil || st == domain.StateInitializing || st == domain.StateRunning {
		t.Errorf("state of %s after the cancel = %q, %v, want it stopped", kcm, st, err)
	}
}
