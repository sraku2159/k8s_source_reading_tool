package agent_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent/agenttest"
	runtimefake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/componentruntime/fake"
	debuggerfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/debugger/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// holdingDebugger は、付けたまま止めてダンプを取れるデバッガ（agent.DumpHolder のアタッチを返す）。
type holdingDebugger struct {
	port.Debugger
	holdErr error
	// halfway は、ダンプを半分書いたところで呼ぶ。エラーを返せば、そこでやめる。nil なら呼ばない。
	halfway func() error

	mu   sync.Mutex
	held bool
}

func (d *holdingDebugger) Attach(ctx context.Context, p domain.Process) (port.DebugSession, error) {
	s, err := d.Debugger.Attach(ctx, p)
	if err != nil {
		return nil, err
	}
	return holdingSession{DebugSession: s, d: d}, nil
}

func (d *holdingDebugger) hold(held bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.held = held
}

func (d *holdingDebugger) isHeld() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.held
}

type holdingSession struct {
	port.DebugSession
	d *holdingDebugger
}

func (s holdingSession) HoldForDump(context.Context) (func(context.Context, string) error, func(), error) {
	if s.d.holdErr != nil {
		return nil, nil, s.d.holdErr
	}
	s.d.hold(true)
	return func(_ context.Context, core string) error {
		if !s.d.isHeld() {
			return errors.New("dumped a running process")
		}
		if s.d.halfway != nil {
			if err := os.WriteFile(core, []byte("core taken"), 0o600); err != nil {
				return err
			}
			if err := s.d.halfway(); err != nil {
				return err
			}
		}
		return os.WriteFile(core, []byte("core taken by the debugger"), 0o600)
	}, func() { s.d.hold(false) }, nil
}

// debuggedFixture は、デバッガ d を付けたプロセスのある snapshotFixture。
func debuggedFixture(t *testing.T, maxFreeze time.Duration, tr transport, d port.Debugger) snapshotFixture {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "kube-controller-manager")
	if err := os.WriteFile(bin, []byte("binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	f := snapshotFixture{dumper: newFakeDumper(), opener: &fakeOpener{}, dir: filepath.Join(t.TempDir(), "snapshots")}
	rt := realBinary{ComponentRuntime: runtimefake.New(runtimefake.Component{Name: agenttest.Component}), path: bin}
	f.agent, f.p = agenttest.StartWithConfig(t, rt, agent.Config{
		Debugger:  d,
		Snapshots: agent.SnapshotConfig{Dir: f.dir, Dumper: f.dumper, Opener: f.opener, MaxFreeze: maxFreeze},
	})
	f.api = tr.via(t, f.agent)
	if _, err := f.api.AttachDebug(t.Context(), f.p); err != nil {
		t.Fatalf("AttachDebug: %v", err)
	}
	return f
}

// デバッガを付けたプロセスは、そのデバッガに止めさせ、取らせる（ptrace は1つだけなので、gcore は付かない）。
func TestSnapshotWithADebugger(t *testing.T) {
	eachTransport(t, func(t *testing.T, tr transport) {
		d := &holdingDebugger{Debugger: debuggerfake.New(agenttest.Process)}
		f := debuggedFixture(t, time.Hour, tr, d)
		ctx := t.Context()
		if err := f.api.FreezeForSnapshot(ctx, []domain.Process{f.p}); err != nil {
			t.Fatalf("FreezeForSnapshot: %v", err)
		}
		if !d.isHeld() || f.dumper.isFrozen(f.p.PID) {
			t.Fatalf("held by the debugger: %v, frozen by the dumper: %v, want only the debugger", d.isHeld(), f.dumper.isFrozen(f.p.PID))
		}
		if _, err := f.api.DumpForSnapshot(ctx, "snap1", f.p); err != nil {
			t.Fatalf("DumpForSnapshot: %v", err)
		}
		if err := f.api.ThawAfterSnapshot(ctx); err != nil {
			t.Fatal(err)
		}
		if d.isHeld() {
			t.Error("the debugger still holds the process after the thaw")
		}
		got, err := os.ReadFile(filepath.Join(f.dir, "snap1", string(f.p.Component)+".core"))
		if err != nil || string(got) != "core taken by the debugger" {
			t.Errorf("core = %q, %v, want the one taken by the debugger", got, err)
		}
	})
}

// filesIn は、dir の下にあるファイルのパスを返す。
func filesIn(t *testing.T, dir string) []string {
	t.Helper()
	var out []string
	if err := filepath.WalkDir(dir, func(path string, e os.DirEntry, err error) error {
		if err == nil && !e.IsDir() {
			out = append(out, path)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return out
}

// デバッガが取っている途中でエージェントが終わっても、書きかけのダンプを次のエージェントが消す（gcore と同じ）。途中で失敗したら、
// 書きかけを残さない。
func TestUnfinishedDumpOfTheDebuggerIsRemoved(t *testing.T) {
	broken := errors.New("the connection was closed")
	d := &holdingDebugger{Debugger: debuggerfake.New(agenttest.Process)}
	f := debuggedFixture(t, time.Hour, transports[0], d)
	var left []string
	d.halfway = func() error {
		if n := len(filesIn(t, f.dir)); n != 1 {
			t.Errorf("%d files halfway through the dump, want 1", n)
		}
		// 前のエージェントが、ここで強制終了したことにする。
		if _, err := agent.New(agent.Config{Snapshots: agent.SnapshotConfig{Dir: f.dir, Dumper: newFakeDumper()}}); err != nil {
			t.Error(err)
		}
		left = filesIn(t, f.dir)
		return nil
	}
	if err := f.api.FreezeForSnapshot(t.Context(), []domain.Process{f.p}); err != nil {
		t.Fatal(err)
	}
	_, _ = f.api.DumpForSnapshot(t.Context(), "killed", f.p) // 書いている先を消したので、失敗してよい。
	if len(left) != 0 {
		t.Errorf("the next agent left %v", left)
	}
	d.halfway = func() error { return broken }
	if _, err := f.api.DumpForSnapshot(t.Context(), "failed", f.p); !errors.Is(err, broken) {
		t.Errorf("DumpForSnapshot = %v, want %v", err, broken)
	}
	if left := filesIn(t, f.dir); len(left) != 0 {
		t.Errorf("the failed dump left %v", left)
	}
}

// 動かす指示が来なくても、デバッガに止めさせたプロセスを、MaxFreeze が過ぎたら動かす。
func TestDebuggerHoldIsReleasedAfterMaxFreeze(t *testing.T) {
	d := &holdingDebugger{Debugger: debuggerfake.New(agenttest.Process)}
	f := debuggedFixture(t, 10*time.Millisecond, transports[0], d)
	if err := f.api.FreezeForSnapshot(t.Context(), []domain.Process{f.p}); err != nil && !errors.Is(err, domain.ErrNotReady) {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(10 * time.Second); d.isHeld(); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the debugger still holds the process")
		}
	}
}

// デバッガがダンプを取れないか、止められなければ、理由を返し、止めたままにしない。
func TestSnapshotWithADebuggerThatCannotDump(t *testing.T) {
	stuck := errors.New("the debugger does not answer")
	eachTransport(t, func(t *testing.T, tr transport) {
		for name, c := range map[string]struct {
			debugger port.Debugger
			want     error
		}{
			"cannot dump": {debuggerfake.New(agenttest.Process), domain.ErrDebuggerAttached},
			"cannot stop": {&holdingDebugger{Debugger: debuggerfake.New(agenttest.Process), holdErr: stuck}, nil},
		} {
			t.Run(name, func(t *testing.T) {
				f := debuggedFixture(t, time.Hour, tr, c.debugger)
				ctx := t.Context()
				// 2回目も同じエラーになる（1回目のあとに、止めている状態を残さない）。
				for range 2 {
					err := f.api.FreezeForSnapshot(ctx, []domain.Process{f.p})
					if err == nil || errors.Is(err, domain.ErrAlreadyExists) || c.want != nil && !errors.Is(err, c.want) {
						t.Fatalf("FreezeForSnapshot = %v, want %v", err, c.want)
					}
				}
				if f.dumper.isFrozen(f.p.PID) {
					t.Error("the process is frozen after the failure")
				}
			})
		}
	})
}
