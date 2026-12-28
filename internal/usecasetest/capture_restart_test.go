package usecasetest_test

import (
	"context"
	"slices"
	"testing"
	"time"

	capturesfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/captures/fake"
	probefake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/probecatalog/fake"
	tracerfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/fake"
	storefake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracestore/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

// ここのテストは、アタッチの順番、回数の数え方、上限を確かめるので、フェイクのプロセスを使う。本物のプロセスと ptrace で同じことを
// 確かめるのは cmd/kaidoku-dev の TestRecordingCapturesTheRestartedProcess。

var restartedKCM = domain.Process{Component: kcm, PID: 101, BinaryPath: kcmProcess.BinaryPath}

// restartWorld は、起動し直すプロセス（kcmProcess から restartedKCM）を持つ、スナップショットを取る記録の道具。
type restartWorld struct {
	tracer   *probesTracer
	fake     *tracerfake.Tracer
	captures *capturesfake.Capturer
	detailed *usecase.DetailedFunctions
	tracing  *usecase.Tracing
}

func newRestartWorld(t *testing.T, budget int64, limit int) restartWorld {
	t.Helper()
	fns := []string{fnSyncDeployment, fnWorkqueueAdd}
	w := restartWorld{
		fake: tracerfake.New(kcmProcess, restartedKCM), detailed: usecase.NewDetailedFunctions(),
		captures: capturesfake.New(capturesfake.Process{Process: kcmProcess, Functions: fns}, capturesfake.Process{Process: restartedKCM, Functions: fns}),
	}
	w.tracer = &probesTracer{Tracer: w.fake}
	w.detail(t, fnSyncDeployment, limit)
	rec := newRecorder(t, usecase.RecorderConfig{
		Tracer: w.tracer, Probes: probefake.New(kcmProbes...), Rules: builtinRules(t), Store: storefake.New(),
		Captures: w.captures, DetailedFunctions: w.detailed, CaptureBudget: budget,
	})
	var err error
	w.tracing, err = usecase.NewTracing(usecase.TracingConfig{
		Recorder: rec, Targets: fixedTargets{{Process: kcmProcess, Source: deploymentHeader.Source}}, QuietPeriod: time.Hour, MaxDuration: time.Hour,
	})
	if err != nil {
		t.Fatal(err)
	}
	return w
}

func (w restartWorld) detail(t *testing.T, function string, limit int) {
	t.Helper()
	if err := w.detailed.Set(t.Context(), domain.DetailedFunction{Component: kcm, Function: function, Limit: limit}); err != nil {
		t.Fatal(err)
	}
}

// restart は、kcmProcess が終わり、restartedKCM で起動し直したことを、Cluster と LeaderLoss と同じ順番で伝える。
func (w restartWorld) restart(t *testing.T) {
	t.Helper()
	w.captures.Exit(kcmProcess)
	target := usecase.Target{Process: restartedKCM, Source: deploymentHeader.Source}
	if err := w.tracing.Starting(t.Context(), usecase.Launch{Target: target, Again: true}); err != nil {
		t.Fatal(err)
	}
	mark := domain.RestartMark{Component: kcm, At: deploymentHeader.StartedAt, Reason: domain.RestartLeaderLost}
	if err := w.tracing.Restarted(t.Context(), target, mark); err != nil {
		t.Fatal(err)
	}
}

func (w restartWorld) start(t *testing.T) {
	t.Helper()
	if _, err := w.tracing.Start(t.Context(), deploymentHeader); err != nil {
		t.Fatal(err)
	}
}

func (w restartWorld) stop(t *testing.T) *domain.TraceResult {
	t.Helper()
	tr, err := w.tracing.Stop(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return tr.Result
}

func hit(c *capturesfake.Capturer, p domain.Process, function string, goroutines ...domain.GoroutineID) {
	for _, g := range goroutines {
		c.Hit(p, function, g)
	}
}

func markedGoroutines(marks []domain.CaptureMark) []domain.GoroutineID {
	var out []domain.GoroutineID
	for _, m := range marks {
		out = append(out, m.Goroutine)
	}
	return out
}

// 起動し直したプロセスでも取り続ける。回数は1回の記録で数えるので、起動し直しの前に取った分を引いた残りだけを取る。
func TestRecordCapturesTheRestartedProcess(t *testing.T) {
	for name, tc := range map[string]struct {
		before, after []domain.GoroutineID
		want          []domain.GoroutineID
	}{
		"the rest of the limit":  {before: []domain.GoroutineID{1}, after: []domain.GoroutineID{2, 3, 4}, want: []domain.GoroutineID{1, 2, 3}},
		"nothing before":         {after: []domain.GoroutineID{2, 3, 4, 5}, want: []domain.GoroutineID{2, 3, 4}},
		"the limit was used up":  {before: []domain.GoroutineID{1, 2, 3}, after: []domain.GoroutineID{4}, want: []domain.GoroutineID{1, 2, 3}},
		"nothing after":          {before: []domain.GoroutineID{1}, want: []domain.GoroutineID{1}},
		"more than was captured": {before: []domain.GoroutineID{1, 2, 3, 4}, after: []domain.GoroutineID{5}, want: []domain.GoroutineID{1, 2, 3}},
	} {
		t.Run(name, func(t *testing.T) {
			w := newRestartWorld(t, 0, 3)
			w.start(t)
			hit(w.captures, kcmProcess, fnSyncDeployment, tc.before...)
			w.restart(t)
			hit(w.captures, restartedKCM, fnSyncDeployment, tc.after...)
			r := w.stop(t)
			if got := markedGoroutines(r.Captures); !slices.Equal(got, tc.want) || len(r.CaptureSkips) != 0 {
				t.Errorf("captured goroutines = %v, skips = %+v, want %v without skips", got, r.CaptureSkips, tc.want)
			}
			// 記録を終えたら、起動し直したプロセスからもデタッチしている。
			s, err := w.captures.Capture(t.Context(), restartedKCM)
			if err != nil {
				t.Fatalf("the restarted process is still attached: %v", err)
			}
			_ = s.Close(t.Context())
		})
	}
}

// 起動し直したプロセスで取れなければ、取らなかったマークを1つだけ残す（同じプロセスを、動き出す前と起動したあとの2回伝えられても
// 重ねない）。
func TestRecordTellsWhenTheRestartedProcessIsNotCaptured(t *testing.T) {
	for name, tc := range map[string]struct {
		budget int64
		gone   bool
		want   domain.CaptureSkipReason
	}{
		"over budget":   {budget: 1 << 20, want: domain.CaptureOverBudget}, // スナップショット1つ分。
		"cannot attach": {gone: true, want: domain.CaptureFailed},
	} {
		t.Run(name, func(t *testing.T) {
			w := newRestartWorld(t, tc.budget, 3)
			w.start(t)
			hit(w.captures, kcmProcess, fnSyncDeployment, 1)
			if tc.gone {
				w.captures.Exit(restartedKCM)
			}
			w.restart(t)
			skips := w.stop(t).CaptureSkips
			if len(skips) != 1 || skips[0].Reason != tc.want || skips[0].Component != kcm || skips[0].Function != fnSyncDeployment {
				t.Errorf("skips = %+v, want one %s", skips, tc.want)
			}
		})
	}
}

// 記録の途中に詳しく記録する関数の指定を変えても、途中のトレースには効かない。観測する箇所を置き直しても、起動し直しても、記録を
// 始めたときの指定のままにする。次の記録からは新しい指定にする。
func TestRecordKeepsTheDetailedFunctionsOfItsStart(t *testing.T) {
	details := func(w restartWorld) map[string]domain.DetailLevel {
		out := map[string]domain.DetailLevel{}
		for _, p := range w.tracer.set {
			out[p.Function] = p.Detail
		}
		return out
	}
	w := newRestartWorld(t, 0, 3)
	w.start(t)
	want := details(w)
	if want[fnSyncDeployment] != domain.DetailFull || want[fnWorkqueueAdd] == domain.DetailFull {
		t.Fatalf("details at the start = %v, want only %s in full", want, fnSyncDeployment)
	}
	if err := w.detailed.Remove(t.Context(), kcm, fnSyncDeployment); err != nil {
		t.Fatal(err)
	}
	w.detail(t, fnWorkqueueAdd, 3)

	for _, step := range []struct {
		name string
		do   func()
	}{
		{"reload", func() {
			if err := w.tracing.ReloadProbes(t.Context()); err != nil {
				t.Fatal(err)
			}
		}},
		{"restart", func() { w.restart(t) }},
	} {
		w.tracer.set = nil
		step.do()
		if got := details(w); got[fnSyncDeployment] != domain.DetailFull || got[fnWorkqueueAdd] == domain.DetailFull {
			t.Errorf("details after the %s = %v, want %v", step.name, got, want)
		}
	}
	hit(w.captures, restartedKCM, fnWorkqueueAdd, 1)
	hit(w.captures, restartedKCM, fnSyncDeployment, 2)
	if got := markedGoroutines(w.stop(t).Captures); !slices.Equal(got, []domain.GoroutineID{2}) {
		t.Errorf("captured goroutines = %v, want only the one of %s", got, fnSyncDeployment)
	}

	w.start(t)
	if got := details(w); got[fnSyncDeployment] == domain.DetailFull || got[fnWorkqueueAdd] != domain.DetailFull {
		t.Errorf("details of the next recording = %v, want only %s in full", got, fnWorkqueueAdd)
	}
	w.stop(t)
}

// 起動の記録では、最初に動かすコンポーネントだけでスナップショットを取り、続くコンポーネントの最初の起動では取らない
// （docs/decisions/0037-hold-at-start.md の6）。
func TestRecordStartCapturesOnlyTheFirstComponent(t *testing.T) {
	w := newRestartWorld(t, 0, 3)
	launch := func(p domain.Process) usecase.Launch {
		return usecase.Launch{Target: usecase.Target{Process: p, Source: deploymentHeader.Source}}
	}
	plan := func() (domain.TraceHeader, []usecase.Target) {
		return domain.TraceHeader{Source: deploymentHeader.Source}, []usecase.Target{launch(kcmProcess).Target}
	}
	if err := w.tracing.RecordStart(t.Context(), plan, func(ctx context.Context) error {
		for i, p := range []domain.Process{kcmProcess, restartedKCM} {
			if err := w.tracing.Starting(ctx, launch(p)); err != nil {
				return err
			}
			hit(w.captures, p, fnSyncDeployment, domain.GoroutineID(i+1))
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	cs, err := w.captures.List(t.Context())
	if err != nil || len(cs) != 1 || cs[0].Goroutine != 1 {
		t.Errorf("captures = %+v, %v, want one of the first component", cs, err)
	}
}
