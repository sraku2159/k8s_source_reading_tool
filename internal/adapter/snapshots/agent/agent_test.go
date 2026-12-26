package agent_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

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

// realBinary は、起動したプロセスのバイナリを実在するファイルにする（フェイク実装のパスは実在しない。エージェントは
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
// ダンプを開く（フェイクのスナップショットで作る）。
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

// dumper はフェイクの Dumper で、fail が立っていればダンプに失敗する。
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
	agents    map[domain.ComponentName]boxagent.API
}

// restarted は、バックエンドを起動し直したあとの Snapshots（Box はそのまま）。
func (f fixture) restarted() *agent.Snapshots { return agent.New(f.agents) }

func newFixture(t *testing.T, wrap func(*testing.T, boxagent.API) boxagent.API) fixture {
	f := fixture{boxes: []testBox{newBox(t, "kube-controller-manager"), newBox(t, "kube-scheduler")}}
	agents := map[domain.ComponentName]boxagent.API{}
	for _, b := range f.boxes {
		agents[b.p.Component] = wrap(t, b.agent)
	}
	f.agents, f.snapshots = agents, agent.New(agents)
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

// Box の中ではフェイクの Dumper にダンプを取らせ、バックエンドの側はエージェントの API だけを呼ぶ。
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

func (b testBox) file(id domain.SnapshotID, name string) string {
	return filepath.Join(b.dir, string(id), name)
}

func remove(t *testing.T, path string) {
	t.Helper()
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
}

func onlySnapshot(t *testing.T, s *agent.Snapshots) domain.Snapshot {
	t.Helper()
	list, err := s.List(t.Context())
	if err != nil || len(list) != 1 {
		t.Fatalf("List = %+v, %v, want one snapshot", list, err)
	}
	return list[0]
}

// バックエンドを起動し直しても、取ったときの目録のまま一覧に残り、開けて、消せる。
func TestSnapshotsSurviveARestartOfTheBackend(t *testing.T) {
	for _, tr := range transports {
		t.Run(tr.name, func(t *testing.T) {
			f := newFixture(t, tr.wrap)
			ctx := t.Context()
			taken, err := f.snapshots.Take(ctx, []domain.Process{f.boxes[0].p, f.boxes[1].p})
			if err != nil {
				t.Fatal(err)
			}
			s := f.restarted()
			got := onlySnapshot(t, s)
			if !got.TakenAt.Equal(taken.TakenAt) {
				t.Errorf("TakenAt = %s, want %s", got.TakenAt, taken.TakenAt)
			}
			got.TakenAt = taken.TakenAt
			if !reflect.DeepEqual(got, taken) {
				t.Errorf("after a restart got %+v, want %+v", got, taken)
			}
			v, err := s.Open(ctx, taken.ID, f.boxes[0].p.Component)
			if err != nil {
				t.Fatalf("Open after a restart: %v", err)
			}
			if err := v.Close(ctx); err != nil {
				t.Error(err)
			}
			if err := s.Delete(ctx, taken.ID); err != nil {
				t.Fatalf("Delete after a restart: %v", err)
			}
			if list, err := s.List(ctx); err != nil || len(list) != 0 {
				t.Errorf("List after Delete = %+v, %v, want none", list, err)
			}
		})
	}
}

// 目録を残すようになる前に取ったスナップショットは、ダンプのファイルから分かる分だけで一覧に出し、開ける。
func TestSnapshotsWithoutARecordAreRecovered(t *testing.T) {
	for _, tr := range transports {
		t.Run(tr.name, func(t *testing.T) {
			f := newFixture(t, tr.wrap)
			ctx := t.Context()
			taken, err := f.snapshots.Take(ctx, []domain.Process{f.boxes[0].p, f.boxes[1].p})
			if err != nil {
				t.Fatal(err)
			}
			at := time.Date(2026, 12, 13, 1, 2, 3, 0, time.UTC)
			for i, b := range f.boxes {
				remove(t, b.file(taken.ID, "snapshot.json"))
				mtime := at.Add(time.Duration(i) * time.Second)
				if err := os.Chtimes(b.file(taken.ID, string(b.p.Component)+".core"), mtime, mtime); err != nil {
					t.Fatal(err)
				}
			}
			s := f.restarted()
			got := onlySnapshot(t, s)
			if !got.Recovered || !got.TakenAt.Equal(at) || got.Paused != 0 {
				t.Errorf("got %+v, want a recovered snapshot at the oldest file time %s", got, at)
			}
			if len(got.Dumps) != 2 {
				t.Fatalf("got %d dumps, want 2: %+v", len(got.Dumps), got.Dumps)
			}
			for i, d := range got.Dumps {
				want := taken.Dumps[i]
				want.PID = 0
				if d != want {
					t.Errorf("dump = %+v, want %+v", d, want)
				}
			}
			v, err := s.Open(ctx, taken.ID, f.boxes[1].p.Component)
			if err != nil {
				t.Fatalf("Open a recovered snapshot: %v", err)
			}
			_ = v.Close(ctx)
			if err := s.Delete(ctx, taken.ID); err != nil {
				t.Errorf("Delete a recovered snapshot: %v", err)
			}
		})
	}
}

// 開けなくなったダンプも、取る途中で終わったものも、隠さずに一覧に出し、消せる。
func TestUnusableSnapshotsStayInTheList(t *testing.T) {
	take := func(t *testing.T, f fixture) domain.SnapshotID {
		s, err := f.snapshots.Take(t.Context(), []domain.Process{f.boxes[0].p, f.boxes[1].p})
		if err != nil {
			t.Fatal(err)
		}
		return s.ID
	}
	for _, tc := range []struct {
		name      string
		breakIt   func(t *testing.T, f fixture, id domain.SnapshotID)
		recovered bool
		missing   []bool
	}{
		{name: "a box lost its files", missing: []bool{true, false}, breakIt: func(t *testing.T, f fixture, id domain.SnapshotID) {
			if err := os.RemoveAll(f.boxes[0].file(id, "")); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "a dump without its binary", missing: []bool{false, true}, breakIt: func(t *testing.T, f fixture, id domain.SnapshotID) {
			remove(t, f.boxes[1].file(id, "kube-scheduler.bin"))
		}},
		{name: "an unreadable record in one box", missing: []bool{false, false}, breakIt: func(t *testing.T, f fixture, id domain.SnapshotID) {
			if err := os.WriteFile(f.boxes[0].file(id, "snapshot.json"), []byte("{"), 0o600); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "empty directories of an unfinished take", recovered: true, breakIt: func(t *testing.T, f fixture, id domain.SnapshotID) {
			for _, b := range f.boxes {
				for _, name := range []string{"snapshot.json", string(b.p.Component) + ".core", string(b.p.Component) + ".bin"} {
					remove(t, b.file(id, name))
				}
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t, transports[0].wrap)
			id := take(t, f)
			tc.breakIt(t, f, id)
			got := onlySnapshot(t, f.restarted())
			var missing []bool
			for _, d := range got.Dumps {
				missing = append(missing, d.Missing)
			}
			for _, d := range got.Dumps {
				// なくなったファイルの大きさを、残っている大きさに数えない。
				if gone := !exists(f, id, d.Component); gone != (d.DiskUsage == 0) {
					t.Errorf("dump = %+v, file gone: %v", d, gone)
				}
			}
			if got.ID != id || got.Recovered != tc.recovered || !slices.Equal(missing, tc.missing) {
				t.Errorf("got %+v, want recovered %v and missing %v", got, tc.recovered, tc.missing)
			}
			if err := f.restarted().Delete(t.Context(), id); err != nil {
				t.Errorf("Delete = %v", err)
			}
		})
	}
}

// exists は、ダンプのファイルが残っているかを返す。
func exists(f fixture, id domain.SnapshotID, component domain.ComponentName) bool {
	return slices.ContainsFunc(f.boxes, func(b testBox) bool {
		_, err := os.Stat(b.file(id, string(component)+".core"))
		return b.p.Component == component && err == nil
	})
}

// slowList は、一覧を頼まれたら before を呼んでから答える Box。
type slowList struct {
	boxagent.API
	before func()
}

func (s slowList) ListSnapshots(ctx context.Context) ([]boxagent.StoredSnapshot, error) {
	s.before()
	return s.API.ListSnapshots(ctx)
}

// 一覧を聞いているあいだに取り始めて取り終えたスナップショットは、Box ごとに答えの時点が違うので、欠けたものとして
// 出さない。次の一覧には、そろったものが出る。
func TestListDuringATakeDoesNotShowAPartialSnapshot(t *testing.T) {
	f := newFixture(t, transports[0].wrap)
	processes := []domain.Process{f.boxes[0].p, f.boxes[1].p}
	first, second := f.boxes[0].p.Component, f.boxes[1].p.Component
	var s *agent.Snapshots
	answered := make(chan struct{})
	f.agents[first] = answeredList{f.agents[first], sync.OnceFunc(func() { close(answered) })}
	f.agents[second] = slowList{f.agents[second], sync.OnceFunc(func() {
		<-answered
		if _, err := s.Take(t.Context(), processes); err != nil {
			t.Errorf("Take: %v", err)
		}
	})}
	s = f.restarted()
	if list, err := s.List(t.Context()); err != nil || len(list) != 0 {
		t.Errorf("List during a take = %+v, %v, want none", list, err)
	}
	if got := onlySnapshot(t, s); len(got.Dumps) != 2 || got.Dumps[0].Missing || got.Dumps[1].Missing {
		t.Errorf("List after the take = %+v, want both dumps", got)
	}
}

// answeredList は、一覧に答えたら after を呼ぶ Box。
type answeredList struct {
	boxagent.API
	after func()
}

func (a answeredList) ListSnapshots(ctx context.Context) ([]boxagent.StoredSnapshot, error) {
	defer a.after()
	return a.API.ListSnapshots(ctx)
}

// unreachable は、一覧に答えない Box。
type unreachable struct{ boxagent.API }

func (unreachable) ListSnapshots(context.Context) ([]boxagent.StoredSnapshot, error) {
	return nil, domain.ErrAgentUnreachable
}

// 聞けない Box があれば、欠けた一覧を黙って返さない。
func TestListFailsWhenABoxCannotAnswer(t *testing.T) {
	f := newFixture(t, transports[0].wrap)
	f.agents["kube-scheduler"] = unreachable{f.agents["kube-scheduler"]}
	if list, err := f.restarted().List(t.Context()); !errors.Is(err, domain.ErrAgentUnreachable) {
		t.Errorf("List = %+v, %v, want ErrAgentUnreachable", list, err)
	}
}

// スナップショットを取れない Box（ダンプの取り方を選んでいないエージェント）があっても、ほかの Box のものは出す。
func TestListSkipsABoxWithoutSnapshots(t *testing.T) {
	f := newFixture(t, transports[0].wrap)
	taken, err := f.snapshots.Take(t.Context(), []domain.Process{f.boxes[0].p})
	if err != nil {
		t.Fatal(err)
	}
	none, err := boxagent.New(boxagent.Config{Components: []domain.ComponentName{"etcd"}, Runtime: runtimefake.New(runtimefake.Component{Name: "etcd"})})
	if err != nil {
		t.Fatal(err)
	}
	f.agents["etcd"] = none
	if got := onlySnapshot(t, f.restarted()); got.ID != taken.ID {
		t.Errorf("List has %s, want %s", got.ID, taken.ID)
	}
}
