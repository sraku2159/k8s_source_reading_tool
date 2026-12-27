//go:build linux && (amd64 || arm64)

package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent/forkcapture"
	catalogfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/componentcatalog/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/componentruntime/process"
	probecatalogfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/probecatalog/fake"
	tracerfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/fake"
	tracestorefile "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracestore/file"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

// TestMain は、このテストの実行ファイルを、スナップショットのヘルパー（forksnap サブコマンド）としても動かせるようにする。
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == forksnapCommand {
		if err := run(context.Background(), os.Args[1:], os.Stdout); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// leaderSource は、gate のファイルができるのを待ってから、1回めの起動では main.handle を2回呼んで自分で終わり（リーダーを失ったときの
// 代わり）、2回めの起動では5回呼んで動き続けるプログラム。待つ前に、祖先でないプロセスのアタッチを許す（PR_SET_PTRACER_ANY）。Yama の
// ptrace_scope が 1 のマシン（GitHub のランナーなど）で、root でなくてもヘルパーがアタッチできるようにするため。本番のコンテナでは
// CAP_SYS_PTRACE でアタッチするので要らない。
const leaderSource = `package main

import (
	"os"
	"syscall"
	"time"
)

var handled int

//go:noinline
func handle(n int) { handled += n }

func main() {
	marker, gate := os.Args[1], os.Args[2]
	syscall.RawSyscall(syscall.SYS_PRCTL, 0x59616d61, ^uintptr(0), 0)
	os.WriteFile(gate+".waiting", nil, 0o600)
	for {
		if _, err := os.Stat(gate); err == nil {
			break
		}
		time.Sleep(time.Millisecond)
	}
	os.Remove(gate)
	_, err := os.Stat(marker)
	if err != nil {
		os.WriteFile(marker, nil, 0o600)
		handle(1)
		handle(2)
		time.Sleep(500 * time.Millisecond)
		os.Exit(1)
	}
	for n := range 5 {
		handle(n)
	}
	time.Sleep(time.Hour)
}
`

// smallDump は、コアダンプの代わりに小さいファイルを書く forkcapture.Dumper。回数を確かめるだけで、中身は開かない。
type smallDump struct{}

func (smallDump) Dump(_ context.Context, _ int, core string) error {
	return os.WriteFile(core, []byte("core"), 0o600)
}

// runningTargets は、起動したプロセスを返す usecase.TargetSource。
type runningTargets struct {
	mu  sync.Mutex
	now []usecase.Target
}

func (r *runningTargets) set(t usecase.Target) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.now = []usecase.Target{t}
}

func (r *runningTargets) Targets() []usecase.Target {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.now
}

// 記録の途中に自分で終わって起動し直したコンポーネントでも、詳しく記録する関数のスナップショットを取り続け、回数は起動し直しの前と
// 合わせて数える。本物のプロセスを、関数を呼ぶ前に待たせて、本物の ptrace のヘルパーをアタッチする。追跡だけはフェイクを使う
// （eBPF は root と tracefs が要り、ここで確かめるスナップショットとは関係しないため）。
//
// ビルドし直したプロセスには（again が false）、スナップショットもアタッチせず、ここから先が記録に入らないことをトレースに残す
// （docs/decisions/0037-hold-at-start.md の4）。
func TestRecordingCapturesTheRestartedProcess(t *testing.T) {
	for _, tt := range []struct {
		name     string
		again    bool
		captures int
		reason   domain.RestartReason
	}{
		{"restarted with the same build", true, 3, domain.RestartLeaderLost},
		{"rebuilt", false, 2, domain.RestartUnrecorded},
	} {
		t.Run(tt.name, func(t *testing.T) { recordARestart(t, tt.again, tt.captures, tt.reason) })
	}
}

// recordARestart は、2回の呼び出しで自分で終わるプロセスを記録し、again のし方で起動したプロセスが動いたあとに、スナップショットの数と
// マークの理由を確かめる。
func recordARestart(t *testing.T, again bool, wantCaptures int, reason domain.RestartReason) {
	const leader = domain.ComponentName("leader")
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	src, dir := t.TempDir(), t.TempDir()
	gate := filepath.Join(dir, "gate")
	for name, content := range map[string]string{"go.mod": "module example.invalid/leader\n\ngo 1.22\n", "main.go": leaderSource} {
		if err := os.WriteFile(filepath.Join(src, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	catalog, err := catalogfake.New(domain.ComponentDefinition{Name: leader, Args: []string{filepath.Join(dir, "marker"), gate}})
	if err != nil {
		t.Fatal(err)
	}
	runtime, err := process.New(process.Config{Dir: filepath.Join(dir, "run"), Catalog: catalog})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = runtime.Close() })
	bin := filepath.Join(src, "leader")
	source := domain.ResolvedSource{Spec: domain.SourceSpec{Location: src, Ref: "test"}, Commit: "c1"}
	if err := runtime.Build(ctx, leader, domain.BuildPlan{
		Source: domain.BuildSource{Resolved: source, Dir: src}, Target: ".", Binary: bin,
		Command: domain.Command{Dir: src, Args: []string{"go", "build", "-o", bin, "."}, Env: []string{"GOWORK=off", "GOFLAGS=", "CGO_ENABLED=0"}},
	}, domain.Settings{}); err != nil {
		t.Fatal(err)
	}

	forker, err := forkers.Select(Env{}, map[string]string{"forker": "forksnap"})
	if err != nil {
		t.Fatal(err)
	}
	captures, err := forkcapture.New(forkcapture.Config{Dir: filepath.Join(dir, "captures"), Forker: forker, Dumper: smallDump{}, Opener: openerStub{}})
	if err != nil {
		t.Fatal(err)
	}
	detailed := usecase.NewDetailedFunctions()
	if err := detailed.Set(ctx, domain.DetailedFunction{Component: leader, Function: "main.handle", Limit: 3}); err != nil {
		t.Fatal(err)
	}
	store, err := tracestorefile.New(filepath.Join(dir, "traces"))
	if err != nil {
		t.Fatal(err)
	}
	first := startWaiting(t, ctx, runtime, leader, gate)
	targets := &runningTargets{}
	targets.set(usecase.Target{Process: first, Source: source})
	// フェイクの追跡は、アタッチするプロセスを先に知らせておく。2つめのプロセスには、起動してから作ったものを足せないので、
	// 追跡のアタッチは失敗する。スナップショットは、それとは別にアタッチする。
	recorder, err := usecase.NewRecorder(usecase.RecorderConfig{
		Tracer: tracerfake.New(first), Store: store, Captures: captures, DetailedFunctions: detailed,
		Probes: probecatalogfake.New(domain.Probe{ID: "handle", Component: leader, Function: "main.handle", Detail: domain.DetailStep, StepKind: "handle"}),
	})
	if err != nil {
		t.Fatal(err)
	}
	tracing, err := usecase.NewTracing(usecase.TracingConfig{Recorder: recorder, Targets: targets})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tracing.Start(ctx, domain.TraceHeader{Source: source}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(gate, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	eventually(t, ctx, "the first process to exit by itself", func() bool {
		st, err := runtime.State(ctx, leader)
		return err == nil && st == domain.StateFailed
	})

	// ここから、Cluster の起動し直し（launch と LeaderLoss）と同じ順番。Cluster は、最初の命令の前で待たせたプロセスで行う。
	second := usecase.Target{Process: startWaiting(t, ctx, runtime, leader, gate), Source: source}
	targets.set(second)
	_ = tracing.Starting(ctx, usecase.Launch{Target: second, Again: again})
	if err := os.WriteFile(gate, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	_ = tracing.Restarted(ctx, second, domain.RestartMark{Component: leader, At: time.Now(), Reason: domain.RestartLeaderLost})
	eventually(t, ctx, "the captures and the calls of the second process", func() bool {
		cs, err := captures.List(ctx)
		_, waiting := os.Stat(gate)
		return err == nil && len(cs) >= wantCaptures && errors.Is(waiting, os.ErrNotExist)
	})
	tr, err := tracing.Stop(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got, skips := tr.Result.Captures, tr.Result.CaptureSkips; len(got) != wantCaptures || len(skips) != 0 {
		t.Errorf("captures = %+v, skips = %+v, want %d captures over the two processes", got, skips, wantCaptures)
	}
	if len(tr.Restarts) != 1 || tr.Restarts[0].Component != leader || tr.Restarts[0].Reason != reason {
		t.Errorf("restarts = %+v, want one %q mark", tr.Restarts, reason)
	}
}

// startWaiting は、leaderSource のプログラムを起動し、gate を待ち始めたら返す。
func startWaiting(t *testing.T, ctx context.Context, r *process.Runtime, name domain.ComponentName, gate string) domain.Process {
	t.Helper()
	p, err := r.Start(ctx, name)
	if err != nil {
		t.Fatal(err)
	}
	eventually(t, ctx, "the process to wait for the gate", func() bool { return os.Remove(gate+".waiting") == nil })
	return p
}

// eventually は、ok が true を返すまで待つ。ctx が先に終わったら失敗にする。
func eventually(t *testing.T, ctx context.Context, what string, ok func() bool) {
	t.Helper()
	for !ok() {
		select {
		case <-ctx.Done():
			t.Fatalf("waiting for %s: %v", what, ctx.Err())
		case <-time.After(20 * time.Millisecond):
		}
	}
}
