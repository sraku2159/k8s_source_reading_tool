package contract

import (
	"context"
	"net/netip"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// PodObservation は、契約テストが読む、Pod の今の status。
type PodObservation struct {
	// IP は、status の podIP。なければ空。
	IP string
	// Running は、status の phase が Running であること。
	Running bool
	// Ready は、status の Ready の condition が True であること。
	Ready bool
}

// Placement は、契約テストが作る Pod の割り当て先。
type Placement int

const (
	// Unassigned は、どの Node にも割り当てない（kube-scheduler がまだ割り当てていない）。
	Unassigned Placement = iota
	// OnNode は、模擬する Node に割り当てる。
	OnNode
	// OnOtherNode は、模擬する Node とは別の Node に割り当てる。
	OnOtherNode
)

// PodSimulatorFixture は PodSimulator の契約テストの入力。AddPod、DeletePod、Observe、HasSandbox は、
// Sync の結果を実装の外（kube-apiserver と Node のエージェントか、フェイク実装の中）から読み書きする。
type PodSimulatorFixture struct {
	Simulator port.PodSimulator
	// AddPod は、status の空の Pod を、placement の Node に割り当てて作る。割り当て先は作ったあとで変えない
	// （Pod の spec.nodeName は一度決まると変わらないため）。
	AddPod func(ctx context.Context, name string, placement Placement)
	// DeletePod は、Pod を消す。
	DeletePod func(ctx context.Context, name string)
	// Observe は、Pod の今の status を返す。Pod がなければ false。
	Observe func(ctx context.Context, name string) (PodObservation, bool)
	// HasSandbox は、Pod のサンドボックスが Node の上にあれば true を返す。
	HasSandbox func(ctx context.Context, name string) bool
}

// RunPodSimulator は PodSimulator の契約テスト。
func RunPodSimulator(t *testing.T, newFixture func(t *testing.T) PodSimulatorFixture) {
	t.Helper()
	sync := func(t *testing.T, ctx context.Context, f PodSimulatorFixture, what string) {
		t.Helper()
		must(t, f.Simulator.Sync(ctx), what)
	}
	running := func(t *testing.T, ctx context.Context, f PodSimulatorFixture, name string) netip.Addr {
		t.Helper()
		got, ok := f.Observe(ctx, name)
		if !ok {
			t.Fatalf("pod %s does not exist", name)
		}
		if !got.Running || !got.Ready {
			t.Fatalf("pod %s = %+v, want running and ready", name, got)
		}
		ip, err := netip.ParseAddr(got.IP)
		if err != nil {
			t.Fatalf("pod %s has IP %q: %v", name, got.IP, err)
		}
		if !f.HasSandbox(ctx, name) {
			t.Fatalf("pod %s is running but has no sandbox", name)
		}
		return ip
	}

	t.Run("RunsPodOnNode", func(t *testing.T) {
		f := newFixture(t)
		ctx := testContext(t)
		f.AddPod(ctx, "a", OnNode)
		if f.HasSandbox(ctx, "a") {
			t.Fatal("sandbox exists before Sync")
		}
		sync(t, ctx, f, "Sync")
		running(t, ctx, f, "a")
	})

	t.Run("GivesEachPodItsOwnIP", func(t *testing.T) {
		f := newFixture(t)
		ctx := testContext(t)
		f.AddPod(ctx, "a", OnNode)
		f.AddPod(ctx, "b", OnNode)
		sync(t, ctx, f, "Sync")
		if a, b := running(t, ctx, f, "a"), running(t, ctx, f, "b"); a == b {
			t.Errorf("pods a and b share the IP %v", a)
		}
	})

	t.Run("KeepsIPAcrossSyncs", func(t *testing.T) {
		f := newFixture(t)
		ctx := testContext(t)
		f.AddPod(ctx, "a", OnNode)
		sync(t, ctx, f, "first Sync")
		first := running(t, ctx, f, "a")
		f.AddPod(ctx, "b", OnNode)
		sync(t, ctx, f, "second Sync")
		if second := running(t, ctx, f, "a"); second != first {
			t.Errorf("pod a had IP %v, then %v; want Sync to keep it", first, second)
		}
	})

	t.Run("LeavesUnassignedPodAlone", func(t *testing.T) {
		f := newFixture(t)
		ctx := testContext(t)
		f.AddPod(ctx, "a", Unassigned)
		sync(t, ctx, f, "Sync")
		if f.HasSandbox(ctx, "a") {
			t.Error("unassigned pod has a sandbox")
		}
		got, ok := f.Observe(ctx, "a")
		if !ok {
			t.Fatal("unassigned pod disappeared")
		}
		if got != (PodObservation{}) {
			t.Errorf("unassigned pod = %+v, want an empty status", got)
		}
	})

	t.Run("LeavesPodOnOtherNodeAlone", func(t *testing.T) {
		f := newFixture(t)
		ctx := testContext(t)
		f.AddPod(ctx, "a", OnOtherNode)
		sync(t, ctx, f, "Sync")
		if f.HasSandbox(ctx, "a") {
			t.Error("pod on another node has a sandbox")
		}
		if got, ok := f.Observe(ctx, "a"); !ok || got != (PodObservation{}) {
			t.Errorf("pod on another node = %+v, %v; want an empty status", got, ok)
		}
	})

	t.Run("RemovesSandboxWhenPodMovesToOtherNode", func(t *testing.T) {
		f := newFixture(t)
		ctx := testContext(t)
		f.AddPod(ctx, "a", OnNode)
		sync(t, ctx, f, "Sync")
		running(t, ctx, f, "a")
		// 同じ名前の Pod を、ほかの Node に割り当てて作り直す（Deployment などが作り直したときの模擬）。
		f.DeletePod(ctx, "a")
		f.AddPod(ctx, "a", OnOtherNode)
		sync(t, ctx, f, "Sync after moving the pod")
		if f.HasSandbox(ctx, "a") {
			t.Error("sandbox remains after the pod moved to another node")
		}
		if got, ok := f.Observe(ctx, "a"); !ok || got != (PodObservation{}) {
			t.Errorf("moved pod = %+v, %v; want an empty status", got, ok)
		}
	})

	t.Run("RemovesSandboxOfDeletedPod", func(t *testing.T) {
		f := newFixture(t)
		ctx := testContext(t)
		f.AddPod(ctx, "a", OnNode)
		f.AddPod(ctx, "b", OnNode)
		sync(t, ctx, f, "Sync")
		f.DeletePod(ctx, "a")
		sync(t, ctx, f, "Sync after DeletePod")
		if f.HasSandbox(ctx, "a") {
			t.Error("sandbox of the deleted pod remains")
		}
		running(t, ctx, f, "b")
	})
}
