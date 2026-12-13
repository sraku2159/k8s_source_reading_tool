package agent_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	boxagent "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent/agentrpc/agentrpctest"
	dumperfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent/procdump/fake"
	runtimefake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/componentruntime/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/snapshots/agent"
	snapshotsfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/snapshots/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// transports は、バックエンドの側の実装とエージェントのあいだのつなぎ方。同じ契約テストを、同じプロセスの中でも、
// Connect と mTLS の通信越しにも通す。
var transports = []struct {
	name string
	wrap func(*testing.T, boxagent.API) boxagent.API
}{
	{"InProcess", func(_ *testing.T, a boxagent.API) boxagent.API { return a }},
	{"OverConnect", func(t *testing.T, a boxagent.API) boxagent.API { return agentrpctest.Serve(t, a) }},
}

// realBinary は、起動したプロセスのバイナリを実在するファイルにする（偽の実装のパスは実在しない。エージェントは
// ダンプの隣にバイナリを複製する）。
type realBinary struct {
	port.ComponentRuntime
	path string
}

func (r realBinary) Start(ctx context.Context, name domain.ComponentName) (domain.Process, error) {
	p, err := r.ComponentRuntime.Start(ctx, name)
	p.BinaryPath = r.path
	return p, err
}

// opener は、ダンプのファイルの名前（<コンポーネント>.core）のコンポーネントの、決まった goroutine をスナップショットを取った
// ダンプを開く（偽のスナップショットで作る）。
type opener struct{}

func (opener) OpenDump(ctx context.Context, core, _ string) (port.SnapshotView, error) {
	if _, err := os.Stat(core); err != nil {
		return nil, err
	}
	p := goroutines(domain.Process{Component: domain.ComponentName(strings.TrimSuffix(filepath.Base(core), ".core")), PID: 1})
	s := snapshotsfake.New(p)
	snap, err := s.Take(ctx, []domain.Process{p.Process})
	if err != nil {
		return nil, err
	}
	return s.Open(ctx, snap.ID, p.Component)
}

func goroutines(p domain.Process) snapshotsfake.Process {
	main := domain.Frame{Function: "runtime.main", File: "src/runtime/proc.go", Line: 283}
	return snapshotsfake.Process{Process: p, Goroutines: []snapshotsfake.Goroutine{{
		Goroutine: domain.Goroutine{ID: 1, Current: main, Start: "runtime.main"},
		Stack:     []domain.Frame{main},
		Values:    []domain.FrameValues{{Locals: []domain.Value{{Name: "x", Type: "*T", Ref: "ref-x"}}}},
		Refs:      map[domain.ValueRef]domain.Value{"ref-x": {Name: "x", Type: "*T", Text: "{...}"}},
	}}}
}

// dumper は偽の Dumper で、fail が立っていればダンプに失敗する。
type dumper struct {
	*dumperfake.Dumper
	fail bool
}

func (d *dumper) Dump(ctx context.Context, pid int, core string) error {
	if d.fail {
		return errors.New("disk full")
	}
	return d.Dumper.Dump(ctx, pid, core)
}

// testBox は、1つのコンポーネントを置いた Box のエージェント。
type testBox struct {
	agent  *boxagent.Agent
	p      domain.Process
	dumper *dumper
	dir    string
}

func newBox(t *testing.T, component domain.ComponentName) testBox {
	t.Helper()
	ctx := context.Background()
	bin := filepath.Join(t.TempDir(), string(component))
	if err := os.WriteFile(bin, []byte("binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	b := testBox{dumper: &dumper{Dumper: dumperfake.New()}, dir: filepath.Join(t.TempDir(), "snapshots")}
	rt := realBinary{ComponentRuntime: runtimefake.New(runtimefake.Component{Name: component}), path: bin}
	a, err := boxagent.New(boxagent.Config{
		Components: []domain.ComponentName{component},
		Runtime:    rt,
		Snapshots:  boxagent.SnapshotConfig{Dir: b.dir, Dumper: b.dumper, Opener: opener{}},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = a.Close(ctx) })
	if err := a.Build(ctx, component, domain.BuildPlan{}, domain.Settings{}); err != nil {
		t.Fatal(err)
	}
	if b.p, err = a.Start(ctx, component); err != nil {
		t.Fatal(err)
	}
	b.agent = a
	return b
}

type fixture struct {
	snapshots *agent.Snapshots
	boxes     []testBox
}

func newFixture(t *testing.T, wrap func(*testing.T, boxagent.API) boxagent.API) fixture {
	f := fixture{boxes: []testBox{newBox(t, "kube-controller-manager"), newBox(t, "kube-scheduler")}}
	agents := map[domain.ComponentName]boxagent.API{}
	for _, b := range f.boxes {
		agents[b.p.Component] = wrap(t, b.agent)
	}
	f.snapshots = agent.New(agents)
	return f
}

func (f fixture) contract() contract.SnapshotsFixture {
	var targets []domain.Process
	frozen := map[domain.ComponentName]*dumper{}
	for _, b := range f.boxes {
		targets = append(targets, b.p)
		frozen[b.p.Component] = b.dumper
	}
	return contract.SnapshotsFixture{
		Snapshots: f.snapshots,
		Targets:   targets,
		Function:  "runtime.main",
		Missing:   domain.Process{Component: "etcd", PID: 303},
		Running: func(_ *testing.T, p domain.Process) bool {
			d, ok := frozen[p.Component]
			return ok && !d.Frozen(p.PID)
		},
	}
}

// Box の中では偽の Dumper にダンプを取らせ、バックエンドの側はエージェントの API だけを呼ぶ。
func TestContract(t *testing.T) {
	for _, tr := range transports {
		t.Run(tr.name, func(t *testing.T) {
			newContract := func(t *testing.T) contract.SnapshotsFixture { return newFixture(t, tr.wrap).contract() }
			contract.RunSnapshotter(t, newContract)
			contract.RunSnapshotStore(t, newContract)
			contract.RunSnapshotReader(t, newContract)
		})
	}
}

// 1つの Box でダンプに失敗したら、ほかの Box で取れたダンプも消し、すべての Box で動かす。
func TestTakeRemovesPartialDumps(t *testing.T) {
	for _, tr := range transports {
		t.Run(tr.name, func(t *testing.T) {
			f := newFixture(t, tr.wrap)
			ctx := t.Context()
			f.boxes[1].dumper.fail = true
			if _, err := f.snapshots.Take(ctx, []domain.Process{f.boxes[0].p, f.boxes[1].p}); err == nil {
				t.Fatal("Take succeeded")
			}
			for _, b := range f.boxes {
				if b.dumper.Frozen(b.p.PID) {
					t.Errorf("%s is left frozen", b.p.Component)
				}
				entries, err := os.ReadDir(b.dir)
				if err != nil && !errors.Is(err, os.ErrNotExist) {
					t.Fatal(err)
				}
				if len(entries) != 0 {
					t.Errorf("%s's box keeps %d snapshot directories after a failed Take", b.p.Component, len(entries))
				}
			}
			if list, _ := f.snapshots.List(ctx); len(list) != 0 {
				t.Errorf("List = %v after a failed Take", list)
			}
		})
	}
}

// Delete は、ダンプを持つ Box のファイルも消す。
func TestDeleteRemovesTheDumpsInTheBoxes(t *testing.T) {
	f := newFixture(t, transports[0].wrap)
	ctx := t.Context()
	s, err := f.snapshots.Take(ctx, []domain.Process{f.boxes[0].p, f.boxes[1].p})
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range f.boxes {
		if _, err := os.Stat(filepath.Join(b.dir, string(s.ID), string(b.p.Component)+".core")); err != nil {
			t.Fatalf("dump of %s: %v", b.p.Component, err)
		}
	}
	if err := f.snapshots.Delete(ctx, s.ID); err != nil {
		t.Fatal(err)
	}
	for _, b := range f.boxes {
		if _, err := os.Stat(filepath.Join(b.dir, string(s.ID))); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s's box still has the snapshot: %v", b.p.Component, err)
		}
	}
}
