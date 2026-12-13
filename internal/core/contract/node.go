package contract

import (
	"context"
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// NodeObservation は、契約テストが読む、模擬する Node の今の状態。
type NodeObservation struct {
	// Ready は、Node の Ready の condition が True であること。
	Ready bool
	// Schedulable は、allocatable に Pod の数と CPU とメモリがあり、Pod を割り当てられること。
	Schedulable bool
	// LeaseRenewed は、Node の Lease の最後の更新の時刻。Lease がなければゼロ値。
	LeaseRenewed time.Time
}

// NodeSimulatorFixture は NodeSimulator の契約テストの入力。Observe、MarkNotReady、Remove は、Sync の結果を
// 実装の外（kube-apiserver か、偽の実装の中）から読み書きする。
type NodeSimulatorFixture struct {
	Simulator port.NodeSimulator
	// Observe は、模擬する Node の今の状態を返す。Node がなければ false。
	Observe func(ctx context.Context) (NodeObservation, bool)
	// MarkNotReady は、Node の Ready の condition を True 以外にする（node lifecycle controller が Unknown に
	// したときの模擬）。
	MarkNotReady func(ctx context.Context)
	// Remove は、Node と Lease を消す（データを初期化したときの模擬）。
	Remove func(ctx context.Context)
}

// leaseResolution は、2回の Sync のあいだに待つ時間。Lease の更新の時刻が進んだことを見分けられる長さにする。
const leaseResolution = 10 * time.Millisecond

// RunNodeSimulator は NodeSimulator の契約テスト。
func RunNodeSimulator(t *testing.T, newFixture func(t *testing.T) NodeSimulatorFixture) {
	t.Helper()
	observe := func(t *testing.T, ctx context.Context, f NodeSimulatorFixture, what string) NodeObservation {
		t.Helper()
		got, ok := f.Observe(ctx)
		if !ok {
			t.Fatalf("%s: no node", what)
		}
		if !got.Ready || !got.Schedulable || got.LeaseRenewed.IsZero() {
			t.Fatalf("%s: node = %+v, want ready, schedulable and a renewed lease", what, got)
		}
		return got
	}

	t.Run("CreatesReadyNode", func(t *testing.T) {
		f := newFixture(t)
		ctx := testContext(t)
		if _, ok := f.Observe(ctx); ok {
			t.Fatal("node exists before Sync")
		}
		if err := f.Simulator.Sync(ctx); err != nil {
			t.Fatalf("Sync: %v", err)
		}
		observe(t, ctx, f, "after Sync")
	})

	t.Run("RenewsLease", func(t *testing.T) {
		f := newFixture(t)
		ctx := testContext(t)
		if err := f.Simulator.Sync(ctx); err != nil {
			t.Fatalf("Sync: %v", err)
		}
		first := observe(t, ctx, f, "after the first Sync")
		// Lease の時刻の分解能（kube-apiserver ではマイクロ秒）より長く待ってから、もう一度そろえる。
		time.Sleep(leaseResolution)
		if err := f.Simulator.Sync(ctx); err != nil {
			t.Fatalf("second Sync: %v", err)
		}
		second := observe(t, ctx, f, "after the second Sync")
		if !second.LeaseRenewed.After(first.LeaseRenewed) {
			t.Errorf("lease renewed at %v, then at %v; want the second Sync to renew it", first.LeaseRenewed, second.LeaseRenewed)
		}
	})

	t.Run("RestoresReady", func(t *testing.T) {
		f := newFixture(t)
		ctx := testContext(t)
		if err := f.Simulator.Sync(ctx); err != nil {
			t.Fatalf("Sync: %v", err)
		}
		f.MarkNotReady(ctx)
		if got, ok := f.Observe(ctx); !ok || got.Ready {
			t.Fatalf("after MarkNotReady: node = %+v, %v; want a node that is not ready", got, ok)
		}
		if err := f.Simulator.Sync(ctx); err != nil {
			t.Fatalf("Sync after MarkNotReady: %v", err)
		}
		observe(t, ctx, f, "after Sync")
	})

	t.Run("RecreatesRemovedNode", func(t *testing.T) {
		f := newFixture(t)
		ctx := testContext(t)
		if err := f.Simulator.Sync(ctx); err != nil {
			t.Fatalf("Sync: %v", err)
		}
		f.Remove(ctx)
		if _, ok := f.Observe(ctx); ok {
			t.Fatal("node exists after Remove")
		}
		if err := f.Simulator.Sync(ctx); err != nil {
			t.Fatalf("Sync after Remove: %v", err)
		}
		observe(t, ctx, f, "after Sync")
	})
}
