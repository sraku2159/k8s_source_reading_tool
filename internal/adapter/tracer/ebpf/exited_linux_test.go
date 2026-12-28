//go:build linux

package ebpf_test

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"syscall"
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent/agentrpc"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent/agentrpc/agentrpctest"
	componentcatalog "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/componentcatalog/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/componentruntime/process"
	probecatalog "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/probecatalog/fake"
	traceragent "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/agent"
	tracer "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/ebpf"
	tracestore "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracestore/file"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

// loop は、観測する関数を呼び続けるプログラム。
const loop = `package main

import "time"

var n int

//go:noinline
func handle(i int) { n += i }

func main() {
	for {
		handle(1)
		time.Sleep(10 * time.Millisecond)
	}
}
`

// プロセスが自分で終わったコンポーネントは飛ばし、ほかのコンポーネントで記録を始める。何度始めても同じで、飛ばしたことがトレースに
// 残る。どれも終わっていれば、終わっていると分かるエラーになる（docs/decisions/0020-submit-when-recording-fails.md、#1053）。
// プロセス、eBPF、エージェントの API（mTLS）、保存先は、どれも本番と同じ実装を使う。
func TestRecordingSkipsExitedComponents(t *testing.T) {
	requireEBPF(t)
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	const gone, alive = domain.ComponentName("kube-controller-manager"), domain.ComponentName("kube-scheduler")
	client, processes := startLoops(t, ctx, gone, alive)

	var targets []usecase.Target
	var probes []domain.Probe
	for _, p := range processes {
		targets = append(targets, usecase.Target{Process: p})
		probes = append(probes, domain.Probe{ID: domain.ProbeID(p.Component), Component: p.Component, Function: "main.handle", Detail: domain.DetailStep, StepKind: "handle"})
	}
	dir := t.TempDir()
	store, err := tracestore.New(dir)
	if err != nil {
		t.Fatal(err)
	}
	catalog := &editable{Catalog: probecatalog.New(probes...)}
	recorder, err := usecase.NewRecorder(usecase.RecorderConfig{
		Tracer: traceragent.New(map[domain.ComponentName]agent.API{gone: client, alive: client}),
		Store:  store, Probes: catalog,
	})
	if err != nil {
		t.Fatal(err)
	}
	// record は、記録を始め、steps のコンポーネントのステップがそろうまで待って終え、別に開いた保存先から読んだトレースを返す。
	record := func(steps ...domain.ComponentName) domain.Trace {
		t.Helper()
		rec, err := recorder.Start(ctx, domain.TraceHeader{}, targets)
		if err != nil {
			t.Fatalf("Start: %v", err)
		}
		time.Sleep(300 * time.Millisecond)
		if err := rec.Reload(ctx, targets); err != nil {
			t.Errorf("Reload: %v", err)
		}
		if _, err := rec.Stop(ctx); err != nil {
			t.Fatalf("Stop: %v", err)
		}
		reopened, err := tracestore.New(dir)
		if err != nil {
			t.Fatal(err)
		}
		tr, err := reopened.Get(ctx, rec.ID())
		if err != nil {
			t.Fatal(err)
		}
		var got []domain.ComponentName
		for _, s := range tr.Steps {
			if !slices.Contains(got, s.Component) {
				got = append(got, s.Component)
			}
		}
		slices.Sort(got)
		if !slices.Equal(got, steps) {
			t.Errorf("steps of %v, want %v", got, steps)
		}
		return tr
	}

	if tr := record(gone, alive); len(tr.Header.Exited) != 0 {
		t.Errorf("Exited = %v while both are running", tr.Header.Exited)
	}
	kill(t, ctx, client, processes[0])
	for range 2 {
		if tr := record(alive); !slices.Equal(tr.Header.Exited, []domain.ComponentName{gone}) {
			t.Errorf("Exited = %v, want %s", tr.Header.Exited, gone)
		}
	}
	// 飛ばしたコンポーネントの定義を変えたときだけ、観測していないことを知らせる。
	rec, err := recorder.Start(ctx, domain.TraceHeader{}, targets)
	if err != nil {
		t.Fatal(err)
	}
	probes[0].StepKind = "edited"
	catalog.Catalog = probecatalog.New(probes...)
	if err := rec.Reload(ctx, targets); !errors.Is(err, domain.ErrProcessExited) {
		t.Errorf("Reload after editing the probe of %s: %v, want ErrProcessExited", gone, err)
	}
	if err := rec.Reload(ctx, targets); err != nil {
		t.Errorf("Reload again: %v", err)
	}
	if _, err := rec.Stop(ctx); err != nil {
		t.Fatal(err)
	}

	kill(t, ctx, client, processes[1])
	for range 2 {
		if _, err := recorder.Start(ctx, domain.TraceHeader{}, targets); !errors.Is(err, domain.ErrComponentNotRunning) {
			t.Errorf("Start after all the components exited: %v, want ErrComponentNotRunning", err)
		}
	}
}

// editable は、定義を途中で差し替えられる一覧。
type editable struct{ *probecatalog.Catalog }

// startLoops は、コンポーネント names のプロセスとして loop を動かすエージェントの API と、起動したプロセスを names の順で返す。
func startLoops(t *testing.T, ctx context.Context, names ...domain.ComponentName) (*agentrpc.Client, []domain.Process) {
	t.Helper()
	src := t.TempDir()
	for name, content := range map[string]string{"go.mod": "module example.invalid/loop\n\ngo 1.24\n", "main.go": loop} {
		if err := os.WriteFile(filepath.Join(src, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	bin := filepath.Join(src, "loop")
	build := exec.CommandContext(ctx, "go", "build", "-gcflags=all=-N -l", "-o", bin, ".")
	build.Dir = src
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	defs := make([]domain.ComponentDefinition, len(names))
	for i, n := range names {
		defs[i].Name = n
	}
	catalog, err := componentcatalog.New(defs...)
	if err != nil {
		t.Fatal(err)
	}
	runtime, err := process.New(process.Config{Dir: t.TempDir(), Catalog: catalog})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = runtime.Close() })
	a, err := agent.New(agent.Config{Components: names, Runtime: runtime, Tracer: tracer.NewTracer(tracer.Config{})})
	if err != nil {
		t.Fatal(err)
	}
	client := agentrpctest.Serve(t, a)
	processes := make([]domain.Process, len(names))
	for i, n := range names {
		if err := runtime.InstallBuild(ctx, n, bin, domain.Settings{}); err != nil {
			t.Fatal(err)
		}
		if processes[i], err = client.Start(ctx, n); err != nil {
			t.Fatal(err)
		}
	}
	return client, processes
}

// kill は、p を終わらせ、コンポーネントが自分で終わった状態になるまで待つ。
func kill(t *testing.T, ctx context.Context, client *agentrpc.Client, p domain.Process) {
	t.Helper()
	if err := syscall.Kill(p.PID, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	for {
		state, err := client.State(ctx, p.Component)
		if err != nil {
			t.Fatal(err)
		}
		if state == domain.StateFailed {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
}
