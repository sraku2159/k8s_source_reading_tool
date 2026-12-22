//go:build experiment && linux

package main

// 実験（#823、docs/experiments/0030-hold-at-start.md）: 起動してすぐ終わるコンポーネントで、クラスタの起動を最初から
// 記録し、main の始めのブレークポイントで止まれるか。本物の子プロセス、eBPF の uprobe、Delve をつなげて、画面と同じ API から
// 確かめる。ふだんのテストではビルドしない（-tags experiment のときだけ）。root と tracefs、手元の dlv が要る。
//
//	mountpoint -q /sys/kernel/tracing || mount -t tracefs nodev /sys/kernel/tracing
//	KAIDOKU_DLV=$(command -v dlv) go test -tags experiment -run TestRecordStartOfComponentThatExitsAtOnce -count=1 -v ./cmd/kaidoku-dev/

import (
	"cmp"
	"context"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"connectrpc.com/connect"

	catalogfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/componentcatalog/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/componentruntime/process"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/delve"
	probecatalogfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/probecatalog/fake"
	sourcecatalogfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/sourcecatalog/fake"
	sourcefetcherfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/sourcefetcher/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
	uiv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1"
	"github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1/uiv1connect"
)

const (
	atOnce = "atonce" // この実験だけの実装の名前と、すぐ終わるコンポーネントの名前。
	stays  = "stays"  // 先に起動して、動き続けるコンポーネント。
)

// atOnceBuilder は、手元の go でそのままビルドする計画を返す。
type atOnceBuilder struct{}

func (atOnceBuilder) Plan(src domain.BuildSource, target string) (domain.BuildPlan, error) {
	bin := filepath.Join(src.Dir, "_kaidoku", "bin", filepath.Base(target))
	return domain.BuildPlan{Source: src, Target: target, Binary: bin, Command: domain.Command{
		Dir: src.Dir, Args: []string{"go", "build", "-gcflags=all=-N -l", "-o", bin, "./" + target},
	}}, nil
}

func init() {
	location := domain.SourceSpec{Location: "https://example.invalid/atonce", Ref: "main"}
	sourceFetchers.Register(atOnce, func(Env) (port.SourceFetcher, error) {
		r := sourcefetcherfake.New(location.Location, location.Location)
		r.Commit(domain.Commit{Hash: "0123456789abcdef0123456789abcdef01234567"}, map[string]string{
			"go.mod":            "module example.invalid/atonce\n\ngo 1.26\n",
			"cmd/stays/main.go": "package main\n\nimport \"time\"\n\n//go:noinline\nfunc serve() { time.Sleep(time.Hour) }\n\nfunc main() { serve() }\n",
			"cmd/atonce/main.go": `package main

import (
	"fmt"
	"os"
)

//go:noinline
func checkVersion(v string) error { return fmt.Errorf("unsupported version %s", v) }

func main() {
	if err := checkVersion("v1.36"); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(3)
	}
}
`,
		}, location.Ref)
		return r, nil
	})
	sourceCatalogs.Register(atOnce, func(Env) (port.SourceCatalog, error) {
		return sourcecatalogfake.New(domain.SourceDefinition{Name: atOnce, Default: location})
	})
	builders.Register(atOnce, func(Env) (port.Builder, error) { return atOnceBuilder{}, nil })
	componentCatalogs.Register(atOnce, func(Env) (port.ComponentCatalog, error) {
		return catalogfake.New(
			domain.ComponentDefinition{Name: stays, Source: atOnce, Builder: atOnce, BuildTarget: "cmd/stays"},
			domain.ComponentDefinition{Name: atOnce, Source: atOnce, Builder: atOnce, BuildTarget: "cmd/atonce",
				DependsOn: []domain.ComponentName{stays}, ReadyURL: "https://127.0.0.1:1/healthz"},
		)
	})
	probeCatalogs.Register(atOnce, func(Env) (port.ProbeCatalog, error) {
		return probecatalogfake.New(
			domain.Probe{ID: "stays-serve", Component: stays, Function: "main.serve", Detail: domain.DetailStep, StepKind: "serve"},
			domain.Probe{ID: "atonce-check-version", Component: atOnce, Function: "main.checkVersion", Detail: domain.DetailStep, StepKind: "check-version",
				Extract: []domain.Extraction{{Name: "version", Expr: "v"}}},
		), nil
	})
}

func TestRecordStartOfComponentThatExitsAtOnce(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root for eBPF and ptrace")
	}
	dlv := cmp.Or(os.Getenv("KAIDOKU_DLV"), "dlv")
	use := useFakes()
	maps.Copy(use, map[string]string{
		"sourcefetcher": atOnce, "sourcecatalog": atOnce, "componentcatalog": atOnce, "probecatalog": atOnce,
		"componentruntime": process.Name, "tracer": "ebpf", "correlationrule": Fake, "objectidentifier": Fake,
	})
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	base := startAppWith(t, options{workDir: t.TempDir(), use: use,
		debugger: delve.NewDebugger(delve.Config{Launcher: func(string) []string { return []string{dlv} }})})
	cluster := uiv1connect.NewClusterServiceClient(http.DefaultClient, base+"/api")
	breakpoints := uiv1connect.NewBreakpointServiceClient(http.DefaultClient, base+"/api")
	traces := uiv1connect.NewTraceServiceClient(http.DefaultClient, base+"/api")

	// 動いていないコンポーネントのブレークポイントは、開いているゴールに覚えておく（docs/decisions/0031-goal-store.md）。
	goals := uiv1connect.NewGoalServiceClient(http.DefaultClient, base+"/api")
	goal, err := goals.CreateGoal(ctx, connect.NewRequest(&uiv1.CreateGoalRequest{Goal: &uiv1.Goal{Title: "why does it exit"}}))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := goals.OpenGoal(ctx, connect.NewRequest(&uiv1.OpenGoalRequest{Id: goal.Msg.GetId()})); err != nil {
		t.Fatal(err)
	}
	set, err := breakpoints.SetBreakpoint(ctx, connect.NewRequest(&uiv1.SetBreakpointRequest{
		Component: atOnce, Location: &uiv1.BreakpointLocation{Function: "main.main"},
	}))
	if err != nil {
		t.Fatal(err)
	}
	if got := set.Msg.GetBreakpoint().GetState(); got != "pending" {
		t.Errorf("breakpoint before the start = %q, want pending", got)
	}
	if _, err := cluster.StartCluster(ctx, connect.NewRequest(&uiv1.StartClusterRequest{Record: true})); err != nil {
		t.Fatal(err)
	}
	poll(t, ctx, "the breakpoint at the start of main", func() bool {
		res, err := breakpoints.ListBreakpoints(ctx, connect.NewRequest(&uiv1.ListBreakpointsRequest{}))
		return err == nil && len(res.Msg.GetStops()) == 1
	})
	stack, err := breakpoints.GetBreakpointStack(ctx, connect.NewRequest(&uiv1.GetBreakpointStackRequest{Component: atOnce}))
	if err != nil || len(stack.Msg.GetFrames()) == 0 || stack.Msg.GetFrames()[0].GetFunction() != "main.main" {
		t.Errorf("stack at the breakpoint = %v, %v, want main.main on top", stack, err)
	}
	recording, err := traces.GetRecording(ctx, connect.NewRequest(&uiv1.GetRecordingRequest{}))
	if err != nil || !recording.Msg.GetRecording() {
		t.Fatalf("GetRecording at the breakpoint = %v, %v, want recording", recording, err)
	}
	if _, err := breakpoints.ContinueBreakpoint(ctx, connect.NewRequest(&uiv1.ContinueBreakpointRequest{Component: atOnce})); err != nil {
		t.Fatal(err)
	}
	poll(t, ctx, "the end of the start", func() bool {
		res, err := cluster.GetStatus(ctx, connect.NewRequest(&uiv1.GetStatusRequest{}))
		return err == nil && res.Msg.GetOperation() == ""
	})
	got, err := traces.GetTrace(ctx, connect.NewRequest(&uiv1.GetTraceRequest{Id: recording.Msg.GetTraceId()}))
	if err != nil {
		t.Fatal(err)
	}
	steps := map[string]int{}
	for _, s := range got.Msg.GetTrace().GetSteps() {
		steps[s.GetKind()]++
		t.Logf("step %s: %s", s.GetKind(), s)
	}
	if want := map[string]int{"serve": 1, "check-version": 1}; !maps.Equal(steps, want) {
		t.Errorf("steps = %v, want %v", steps, want)
	}
	if got.Msg.GetTrace().GetResult() == nil {
		t.Error("the trace is not finished after the start failed")
	}
}

func poll(t *testing.T, ctx context.Context, what string, ok func() bool) {
	t.Helper()
	for !ok() {
		select {
		case <-ctx.Done():
			t.Fatalf("waiting for %s: %v", what, ctx.Err())
		case <-time.After(50 * time.Millisecond):
		}
	}
}
