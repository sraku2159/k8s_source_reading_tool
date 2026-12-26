package agent_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent/agentrpc/agentrpctest"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent/agenttest"
	runtimefake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/componentruntime/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// fakeDumper は、止めているプロセスを覚え、止めているものだけダンプを書く。
type fakeDumper struct {
	mu        sync.Mutex
	frozen    map[int]bool
	freezeErr error
	dumpErr   error
	thawed    chan struct{}
}

func newFakeDumper() *fakeDumper {
	return &fakeDumper{frozen: map[int]bool{}, thawed: make(chan struct{}, 10)}
}

func (d *fakeDumper) Freeze(_ context.Context, pids []int) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, p := range pids {
		d.frozen[p] = true
	}
	return d.freezeErr
}

func (d *fakeDumper) Dump(_ context.Context, pid int, core string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.dumpErr != nil {
		return d.dumpErr
	}
	if !d.frozen[pid] {
		return errors.New("dumped a running process")
	}
	return os.WriteFile(core, []byte("core of a frozen process"), 0o600)
}

func (d *fakeDumper) Thaw(_ context.Context, pids []int) error {
	d.mu.Lock()
	for _, p := range pids {
		delete(d.frozen, p)
	}
	d.mu.Unlock()
	d.thawed <- struct{}{}
	return nil
}

func (d *fakeDumper) isFrozen(pid int) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.frozen[pid]
}

// fakeOpener は、開いたファイルを覚え、1つの goroutine だけのダンプを返す。
type fakeOpener struct{ opened [][2]string }

func (o *fakeOpener) OpenDump(_ context.Context, core, binary string) (port.SnapshotView, error) {
	o.opened = append(o.opened, [2]string{core, binary})
	return &fakeView{}, nil
}

type fakeView struct{ closed bool }

var fakeGoroutines = []domain.Goroutine{{ID: 1, Current: domain.Frame{Function: "main.main", File: "cmd/main.go", Line: 12}, Start: "runtime.main"}}

func (v *fakeView) Goroutines(context.Context) ([]domain.Goroutine, error) {
	if v.closed {
		return nil, domain.ErrNotReady
	}
	return fakeGoroutines, nil
}
func (v *fakeView) Stack(context.Context, domain.GoroutineID, int) ([]domain.Frame, []domain.FrameValues, error) {
	return []domain.Frame{{Function: "main.main"}}, nil, nil
}
func (v *fakeView) LoadValue(context.Context, domain.ValueRef) (domain.Value, error) {
	return domain.Value{}, domain.ErrNotFound
}
func (v *fakeView) Close(context.Context) error { v.closed = true; return nil }

// realBinary は、起動したプロセスのバイナリを実在するファイルにする（フェイク実装のパスは実在しない）。
type realBinary struct {
	port.ComponentRuntime
	path string
}

func (r realBinary) Start(ctx context.Context, name domain.ComponentName) (domain.Process, error) {
	p, err := r.ComponentRuntime.Start(ctx, name)
	p.BinaryPath = r.path
	return p, err
}

// transport は、テストがエージェントをどう呼ぶか。直接と、Connect の通信（agentrpc）越しの両方で同じことを確かめる。
type transport struct {
	name string
	via  func(*testing.T, agent.API) agent.API
}

var transports = []transport{
	{"InProcess", func(_ *testing.T, a agent.API) agent.API { return a }},
	{"OverConnect", func(t *testing.T, a agent.API) agent.API { return agentrpctest.Serve(t, a) }},
}

func eachTransport(t *testing.T, test func(*testing.T, transport)) {
	for _, tr := range transports {
		t.Run(tr.name, func(t *testing.T) { test(t, tr) })
	}
}

type snapshotFixture struct {
	agent  *agent.Agent
	api    agent.API
	p      domain.Process
	dumper *fakeDumper
	opener *fakeOpener
	dir    string
}

func newSnapshotFixture(t *testing.T, maxFreeze time.Duration, tr transport) snapshotFixture {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "kube-controller-manager")
	if err := os.WriteFile(bin, []byte("binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	f := snapshotFixture{dumper: newFakeDumper(), opener: &fakeOpener{}, dir: filepath.Join(t.TempDir(), "snapshots")}
	rt := realBinary{ComponentRuntime: runtimefake.New(runtimefake.Component{Name: agenttest.Component}), path: bin}
	f.agent, f.p = agenttest.StartWithConfig(t, rt, agent.Config{
		Snapshots: agent.SnapshotConfig{Dir: f.dir, Dumper: f.dumper, Opener: f.opener, MaxFreeze: maxFreeze},
	})
	f.api = tr.via(t, f.agent)
	return f
}

// 止めてからダンプを取り、バイナリを隣に複製し、動かす。開いて読み、消せる。
func TestSnapshotInTheBox(t *testing.T) { eachTransport(t, testSnapshotInTheBox) }

func testSnapshotInTheBox(t *testing.T, tr transport) {
	f := newSnapshotFixture(t, time.Hour, tr)
	ctx := t.Context()
	if err := f.api.FreezeForSnapshot(ctx, []domain.Process{f.p}); err != nil {
		t.Fatalf("FreezeForSnapshot: %v", err)
	}
	if !f.dumper.isFrozen(f.p.PID) {
		t.Fatal("the process is not frozen")
	}
	if err := f.api.FreezeForSnapshot(ctx, []domain.Process{f.p}); !errors.Is(err, domain.ErrAlreadyExists) {
		t.Errorf("freeze twice: got %v, want ErrAlreadyExists", err)
	}
	d, err := f.api.DumpForSnapshot(ctx, "snap1", f.p)
	if err != nil {
		t.Fatalf("DumpForSnapshot: %v", err)
	}
	if d.Component != f.p.Component || d.PID != f.p.PID || d.Size == 0 || d.DiskUsage == 0 {
		t.Errorf("dump = %+v", d)
	}
	if _, err := f.api.DumpForSnapshot(ctx, "snap1", f.p); !errors.Is(err, domain.ErrAlreadyExists) {
		t.Errorf("dump twice: got %v, want ErrAlreadyExists", err)
	}
	if err := f.api.ThawAfterSnapshot(ctx); err != nil {
		t.Fatalf("ThawAfterSnapshot: %v", err)
	}
	if f.dumper.isFrozen(f.p.PID) {
		t.Error("the process is still frozen")
	}
	if _, err := f.api.DumpForSnapshot(ctx, "snap2", f.p); !errors.Is(err, domain.ErrNotReady) {
		t.Errorf("dump a running process: got %v, want ErrNotReady", err)
	}
	if err := f.api.ThawAfterSnapshot(ctx); err != nil {
		t.Errorf("thaw when nothing is frozen: %v", err)
	}

	snapDir := filepath.Join(f.dir, "snap1")
	info, err := os.Stat(snapDir)
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o700 {
		t.Errorf("snapshot directory mode %o, want 700", perm)
	}
	if b, err := os.ReadFile(filepath.Join(snapDir, string(f.p.Component)+".bin")); err != nil || string(b) != "binary" {
		t.Errorf("binary copy = %q, %v", b, err)
	}
	// 同じファイルシステムなら、バイナリは複製せずハードリンクで残す（#231）。
	kept, err := os.Stat(filepath.Join(snapDir, string(f.p.Component)+".bin"))
	if err != nil {
		t.Fatal(err)
	}
	if started, err := os.Stat(f.p.BinaryPath); err != nil || !os.SameFile(kept, started) {
		t.Errorf("the kept binary is not a hard link to the started binary %s (%v)", f.p.BinaryPath, err)
	}

	vid, err := f.api.OpenSnapshot(ctx, "snap1", f.p.Component)
	if err != nil {
		t.Fatalf("OpenSnapshot: %v", err)
	}
	want := [2]string{filepath.Join(snapDir, string(f.p.Component)+".core"), filepath.Join(snapDir, string(f.p.Component)+".bin")}
	if !slices.Equal(f.opener.opened, [][2]string{want}) {
		t.Errorf("opened %v, want %v", f.opener.opened, want)
	}
	if gs, err := f.api.SnapshotGoroutines(ctx, vid); err != nil || !slices.Equal(gs, fakeGoroutines) {
		t.Errorf("SnapshotGoroutines = %v, %v, want %v", gs, err, fakeGoroutines)
	}
	if frames, _, err := f.api.SnapshotStack(ctx, vid, 1, 0); err != nil || len(frames) != 1 || frames[0].Function != "main.main" {
		t.Errorf("SnapshotStack = %v, %v", frames, err)
	}
	if _, err := f.api.SnapshotLoadValue(ctx, vid, "x"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("SnapshotLoadValue of an unknown value: got %v, want ErrNotFound", err)
	}
	if err := f.api.CloseSnapshot(ctx, vid); err != nil {
		t.Errorf("CloseSnapshot: %v", err)
	}
	if _, err := f.api.SnapshotGoroutines(ctx, vid); !errors.Is(err, domain.ErrNotReady) {
		t.Errorf("read a closed view: got %v, want ErrNotReady", err)
	}
	if err := f.api.CloseSnapshot(ctx, vid); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("close twice: got %v, want ErrNotFound", err)
	}
	if _, err := f.api.OpenSnapshot(ctx, "snap1", "etcd"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("open a component without a dump: got %v, want ErrNotFound", err)
	}

	if err := f.api.DeleteSnapshot(ctx, "snap1"); err != nil {
		t.Fatalf("DeleteSnapshot: %v", err)
	}
	if err := f.api.DeleteSnapshot(ctx, "snap1"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("delete twice: got %v, want ErrNotFound", err)
	}
	if _, err := f.api.OpenSnapshot(ctx, "snap1", f.p.Component); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("open a deleted snapshot: got %v, want ErrNotFound", err)
	}
}

// 動かす指示が来なくても、MaxFreeze が過ぎたら動かす。
func TestFrozenProcessesThawByThemselves(t *testing.T) {
	eachTransport(t, testFrozenProcessesThawByThemselves)
}

func testFrozenProcessesThawByThemselves(t *testing.T, tr transport) {
	f := newSnapshotFixture(t, 50*time.Millisecond, tr)
	if err := f.api.FreezeForSnapshot(t.Context(), []domain.Process{f.p}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-f.dumper.thawed:
	case <-time.After(5 * time.Second):
		t.Fatal("the frozen process was not thawed")
	}
	if f.dumper.isFrozen(f.p.PID) {
		t.Error("the process is still frozen")
	}
	// 自動で動かしたあとは、また止められる。
	if err := f.api.FreezeForSnapshot(t.Context(), []domain.Process{f.p}); err != nil {
		t.Errorf("freeze again: %v", err)
	}
}

// 止められなければ、止めた分を動かしてエラーを返す。ダンプに失敗したら、半端なファイルを残さない。
func TestSnapshotFailures(t *testing.T) { eachTransport(t, testSnapshotFailures) }

func testSnapshotFailures(t *testing.T, tr transport) {
	f := newSnapshotFixture(t, time.Hour, tr)
	ctx := t.Context()
	f.dumper.freezeErr = errors.New("no permission")
	if err := f.api.FreezeForSnapshot(ctx, []domain.Process{f.p}); err == nil {
		t.Fatal("FreezeForSnapshot succeeded")
	}
	if f.dumper.isFrozen(f.p.PID) {
		t.Error("a process is left frozen after a failed freeze")
	}
	f.dumper.freezeErr = nil
	if err := f.api.FreezeForSnapshot(ctx, []domain.Process{f.p}); err != nil {
		t.Fatalf("freeze after a failure: %v", err)
	}
	f.dumper.dumpErr = errors.New("disk full")
	if _, err := f.api.DumpForSnapshot(ctx, "snap1", f.p); err == nil {
		t.Fatal("DumpForSnapshot succeeded")
	}
	if _, err := os.Stat(filepath.Join(f.dir, "snap1", string(f.p.Component)+".core")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a failed dump left a file: %v", err)
	}
}

// ID とコンポーネントの名前はファイルの名前に使うので、データディレクトリの外を指せない。起動していないプロセスや、
// Box にないコンポーネントは止めない。
func TestSnapshotRejectsBadInput(t *testing.T) { eachTransport(t, testSnapshotRejectsBadInput) }

func testSnapshotRejectsBadInput(t *testing.T, tr transport) {
	f := newSnapshotFixture(t, time.Hour, tr)
	ctx := t.Context()
	for _, id := range []domain.SnapshotID{"", ".", "..", "../x", "a/b", `a\b`} {
		if _, err := f.api.DumpForSnapshot(ctx, id, f.p); !errors.Is(err, domain.ErrInvalidArgument) {
			t.Errorf("DumpForSnapshot(%q): got %v, want ErrInvalidArgument", id, err)
		}
		record := domain.Snapshot{ID: id, TakenAt: time.Unix(1, 0), Dumps: []domain.ComponentDump{{Component: f.p.Component, PID: 1}}}
		if err := f.api.RecordSnapshot(ctx, record); !errors.Is(err, domain.ErrInvalidArgument) {
			t.Errorf("RecordSnapshot(%q): got %v, want ErrInvalidArgument", id, err)
		}
		if err := f.api.DeleteSnapshot(ctx, id); !errors.Is(err, domain.ErrInvalidArgument) {
			t.Errorf("DeleteSnapshot(%q): got %v, want ErrInvalidArgument", id, err)
		}
		if _, err := f.api.OpenSnapshot(ctx, id, f.p.Component); !errors.Is(err, domain.ErrInvalidArgument) {
			t.Errorf("OpenSnapshot(%q): got %v, want ErrInvalidArgument", id, err)
		}
	}
	if _, err := f.api.OpenSnapshot(ctx, "snap1", "../etc"); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Errorf("OpenSnapshot with a path as the component: got %v, want ErrInvalidArgument", err)
	}
	other := domain.Process{Component: f.p.Component, PID: f.p.PID + 1}
	if err := f.api.FreezeForSnapshot(ctx, []domain.Process{other}); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("freeze a process the agent did not start: got %v, want ErrNotFound", err)
	}
	if err := f.api.FreezeForSnapshot(ctx, []domain.Process{{Component: "etcd", PID: 1}}); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("freeze a component in another box: got %v, want ErrNotFound", err)
	}
	if err := f.api.FreezeForSnapshot(ctx, nil); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Errorf("freeze nothing: got %v, want ErrInvalidArgument", err)
	}
	if err := f.api.FreezeForSnapshot(ctx, []domain.Process{f.p, f.p}); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Errorf("freeze the same process twice: got %v, want ErrInvalidArgument", err)
	}
}

// Dumper のない Box では、スナップショットの操作は ErrNotReady。Dumper があるのにデータディレクトリが絶対パスでなければ作れない。
func TestSnapshotNotConfigured(t *testing.T) {
	eachTransport(t, func(t *testing.T, tr transport) {
		a, p := agenttest.Start(t, nil, nil)
		api := tr.via(t, a)
		ctx := t.Context()
		if err := api.FreezeForSnapshot(ctx, []domain.Process{p}); !errors.Is(err, domain.ErrNotReady) {
			t.Errorf("FreezeForSnapshot: got %v, want ErrNotReady", err)
		}
		if _, err := api.OpenSnapshot(ctx, "snap1", p.Component); !errors.Is(err, domain.ErrNotReady) {
			t.Errorf("OpenSnapshot: got %v, want ErrNotReady", err)
		}
		if _, err := api.ListSnapshots(ctx); !errors.Is(err, domain.ErrNotReady) {
			t.Errorf("ListSnapshots: got %v, want ErrNotReady", err)
		}
	})
	rt := runtimefake.New(runtimefake.Component{Name: "etcd"})
	_, err := agent.New(agent.Config{Components: []domain.ComponentName{"etcd"}, Runtime: rt, Snapshots: agent.SnapshotConfig{Dumper: newFakeDumper(), Dir: "relative"}})
	if !errors.Is(err, domain.ErrInvalidArgument) {
		t.Errorf("relative snapshot directory: got %v, want ErrInvalidArgument", err)
	}
}

// Close は、止めているプロセスを動かす。
func TestCloseThawsFrozenProcesses(t *testing.T) {
	f := newSnapshotFixture(t, time.Hour, transports[0])
	if err := f.agent.FreezeForSnapshot(t.Context(), []domain.Process{f.p}); err != nil {
		t.Fatal(err)
	}
	if err := f.agent.Close(t.Context()); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if f.dumper.isFrozen(f.p.PID) {
		t.Error("Close left the process frozen")
	}
}
