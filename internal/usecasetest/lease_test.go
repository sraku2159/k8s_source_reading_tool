package usecasetest_test

import (
	"errors"
	"fmt"
	"slices"
	"testing"

	leaseremoverfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/leaseremover/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

// 偽のカタログで leader election に加わるコンポーネントの Lease。
var (
	kcmLease       = domain.LeaseRef{Namespace: "kube-system", Name: "kube-controller-manager"}
	schedulerLease = domain.LeaseRef{Namespace: "kube-system", Name: "kube-scheduler"}
)

// stepLog は、進み具合を「手順 対象 状態」の文字列に並べる。
func stepLog(events []usecase.ProgressEvent) []string {
	out := make([]string, 0, len(events))
	for _, e := range events {
		out = append(out, fmt.Sprintf("%s %s %s", e.Step, e.Target, e.Status))
	}
	return out
}

// before は、list の中で a が b より前にあるかを返す（どちらかがなければ false）。
func before(list []string, a, b string) bool {
	i, j := slices.Index(list, a), slices.Index(list, b)
	return i >= 0 && j >= 0 && i < j
}

// TestStartRemovesLeasesBeforeLeaderElectionComponents は、Start が leader election に加わるコンポーネントだけ、
// kube-apiserver を起動したあと、そのコンポーネントを起動する前に Lease を消すことを確かめる（#124）。
func TestStartRemovesLeasesBeforeLeaderElectionComponents(t *testing.T) {
	leases := leaseremoverfake.New()
	leases.Put(t.Context(), kcmLease)
	leases.Put(t.Context(), schedulerLease)
	h := newHarness(t, withLeases(leases))
	ctx := testContext(t)
	if _, err := h.start(ctx, domain.SourceSpec{Location: upstream, Ref: "master"}); err != nil {
		t.Fatalf("Start: %v", err)
	}

	if got := leases.Removed(); !slices.Equal(got, []domain.LeaseRef{kcmLease, schedulerLease}) &&
		!slices.Equal(got, []domain.LeaseRef{schedulerLease, kcmLease}) {
		t.Errorf("removed leases = %+v, want those of %s and kube-scheduler", got, kcm)
	}
	got := stepLog(h.progress())
	for _, name := range []domain.ComponentName{kcm, "kube-scheduler"} {
		removed := fmt.Sprintf("%s %s %s", usecase.StepRemoveLease, name, usecase.StatusSucceeded)
		if !before(got, "start kube-apiserver succeeded", removed) || !before(got, removed, fmt.Sprintf("start %s started", name)) {
			t.Errorf("progress = %q, want %q after kube-apiserver started and before %s starts", got, removed, name)
		}
	}
	for _, name := range []domain.ComponentName{etcd, "kube-apiserver"} {
		if slices.Contains(got, fmt.Sprintf("%s %s %s", usecase.StepRemoveLease, name, usecase.StatusStarted)) {
			t.Errorf("progress = %q, want no lease removal for %s", got, name)
		}
	}
}

// TestStartGoesOnWhenLeaseRemovalFails は、Lease を消せなくても起動を続け、失敗を進み具合で知らせることを確かめる。
func TestStartGoesOnWhenLeaseRemovalFails(t *testing.T) {
	leases := leaseremoverfake.New()
	leases.FailWith(errors.New("kube-apiserver is unreachable"))
	h := newHarness(t, withLeases(leases))
	ctx := testContext(t)
	if _, err := h.start(ctx, domain.SourceSpec{Location: upstream, Ref: "master"}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	h.expectAll(ctx, domain.StateRunning)
	var failed *usecase.ProgressEvent
	for _, e := range h.progress() {
		if e.Step == usecase.StepRemoveLease && e.Target == string(kcm) && e.Status == usecase.StatusFailed {
			failed = &e
		}
	}
	if failed == nil || failed.Error == "" {
		t.Errorf("progress = %q, want a failed %s for %s with its reason", stepLog(h.progress()), usecase.StepRemoveLease, kcm)
	}
}

// TestRebuildRemovesLeaseBetweenStopAndStart は、Rebuild が leader election に加わるコンポーネントを、止めてから
// Lease を消し、そのあと起動することを確かめる（動いている前のプロセスは Lease を作り直すので、止める前には消さない）。
func TestRebuildRemovesLeaseBetweenStopAndStart(t *testing.T) {
	leases := leaseremoverfake.New()
	h := newHarness(t, withLeases(leases))
	ctx := testContext(t)
	if _, err := h.start(ctx, domain.SourceSpec{Location: upstream, Ref: "master"}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	old := processOf(h.cluster.Targets(), kcm)
	leases.Put(ctx, kcmLease)
	sub := h.subscribe(ctx)

	p, err := h.cluster.Rebuild(ctx, kcm, domain.Settings{})
	if err != nil {
		t.Fatalf("Rebuild: %v", err)
	}
	if leases.Exists(ctx, kcmLease) {
		t.Errorf("the lease of %s still exists after Rebuild", kcm)
	}
	if p == old || processOf(h.cluster.Targets(), kcm) != p {
		t.Errorf("target of %s = %+v after Rebuild returned %+v (old %+v), want the new process", kcm, processOf(h.cluster.Targets(), kcm), p, old)
	}
	want := []domain.ComponentState{domain.StateShuttingDown, domain.StateStopped, domain.StateInitializing, domain.StateRunning}
	if got := sub.transitions()[kcm]; !slices.Equal(got, want) {
		t.Errorf("states of %s during Rebuild = %v, want %v", kcm, got, want)
	}
}

// TestRestartComponent は、RestartComponent が自分で終わったコンポーネントを、ビルドし直さずに Lease を消してから
// 起動し直し、追跡の対象を新しいプロセスにすることと、誤りの場合を確かめる（#124、0005 の案C）。
func TestRestartComponent(t *testing.T) {
	leases := leaseremoverfake.New()
	h := newHarness(t, withLeases(leases))
	ctx := testContext(t)
	if _, err := h.cluster.RestartComponent(ctx, kcm); !errors.Is(err, domain.ErrNotReady) {
		t.Errorf("RestartComponent before Start = %v, want ErrNotReady", err)
	}
	if _, err := h.start(ctx, domain.SourceSpec{Location: upstream, Ref: "master"}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if _, err := h.cluster.RestartComponent(ctx, "kube-proxy"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("RestartComponent of an unknown component = %v, want ErrNotFound", err)
	}
	old := processOf(h.cluster.Targets(), kcm)
	builds := len(h.observed.seen[kcm])
	sub := h.subscribe(ctx)
	if err := h.runtime.Exit(kcm, 1, "leaderelection lost"); err != nil {
		t.Fatalf("Exit: %v", err)
	}
	leases.Put(ctx, kcmLease)

	p, err := h.cluster.RestartComponent(ctx, kcm)
	if err != nil {
		t.Fatalf("RestartComponent: %v", err)
	}
	if p == old || processOf(h.cluster.Targets(), kcm) != p {
		t.Errorf("target of %s = %+v after RestartComponent returned %+v (old %+v), want the new process", kcm, processOf(h.cluster.Targets(), kcm), p, old)
	}
	if leases.Exists(ctx, kcmLease) {
		t.Errorf("the lease of %s still exists after RestartComponent", kcm)
	}
	if got := len(h.observed.seen[kcm]); got != builds {
		t.Errorf("%s was built %d more times, want no rebuild", kcm, got-builds)
	}
	want := []domain.ComponentState{domain.StateFailed, domain.StateInitializing, domain.StateRunning}
	if got := sub.transitions()[kcm]; !slices.Equal(got, want) {
		t.Errorf("states of %s = %v, want %v", kcm, got, want)
	}
}

// processOf は、targets から name のプロセスを返す。なければゼロ値を返す。
func processOf(targets []usecase.Target, name domain.ComponentName) domain.Process {
	for _, tg := range targets {
		if tg.Process.Component == name {
			return tg.Process
		}
	}
	return domain.Process{}
}
