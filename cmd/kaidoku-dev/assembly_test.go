package main

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect"

	capturesfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/captures/fake"
	componentbuiltin "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/componentcatalog/builtin"
	correlationbuiltin "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/correlationrule/builtin"
	probebuiltin "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/probecatalog/builtin"
	snapshotfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/snapshots/fake"
	sourcebuiltin "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/sourcecatalog/builtin"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
	uiv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1"
	"github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1/uiv1connect"
)

// optionalCalls は、組み立てていなければ「not configured」で断る機能ごとに1つの要求。値は要求の本文で、組み立てているかを
// 見る前の検査を通るだけの内容にする。
var optionalCalls = map[string]string{
	"ClusterService/PreviewStart":                 `{}`,
	"TraceService/StartRecording":                 `{}`,
	"TraceService/MeasureOverhead":                `{"manifest":"kind: ConfigMap"}`,
	"SnapshotService/TakeSnapshot":                `{}`,
	"SnapshotService/ListSnapshotGoroutines":      `{"snapshotId":"s1","component":"etcd"}`,
	"CaptureService/DeleteCapture":                `{"id":"c1"}`,
	"BreakpointService/SetBreakpoint":             `{"component":"etcd","location":{"function":"main.main"}}`,
	"DetailedFunctionService/SetDetailedFunction": `{"function":{"component":"etcd","function":"main.main"}}`,
	"ProbeService/RemoveProbe":                    `{"component":"etcd","id":"p1"}`,
	"SourceService/ListSourceDir":                 `{"component":"etcd"}`,
	"SourceService/OpenSource":                    `{"traceId":"t1","component":"etcd","file":"main.go","line":1}`,
	"SourceService/GetLineInfo":                   `{"component":"etcd","path":"main.go","line":1}`,
	"SourceService/FindKindDefinition":            `{"kind":{"version":"v1","kind":"Pod"}}`,
	"SourceService/FindNameReferences":            `{"kind":{"version":"v1","kind":"Pod"}}`,
	"SourceService/FindNameDocs":                  `{"kind":{"version":"v1","kind":"Pod"}}`,
	"SourceEditService/ListSourceEdits":           `{"component":"etcd"}`,
	"FeatureService/ListFeatures":                 `{}`,
	"FeatureService/GetDefinitions":               `{}`,
	"FeatureService/CheckVersionSkew":             `{}`,
	"ReleaseService/ListReleases":                 `{}`,
	"DiskService/GetDiskUsage":                    `{}`,
	"GoalService/ListGoals":                       `{}`,
	"GoalService/OpenGoal":                        `{"id":"g1"}`,
	"GoalService/LeaveGoal":                       `{}`,
}

// 選んだ実装と渡した実装で、使える機能が決まる。渡していない機能は「組み立てていない」で断り、ほかの機能は使える。
func TestAppOffersWhatItWasGiven(t *testing.T) {
	with := func(points ...string) map[string]string {
		use := useFakes()
		for _, p := range points {
			use[p] = Fake
		}
		return use
	}
	recording := []string{"TraceService/StartRecording", "TraceService/MeasureOverhead", "ProbeService/RemoveProbe"}
	breakpoints := []string{"BreakpointService/SetBreakpoint", "GoalService/LeaveGoal", "GoalService/OpenGoal"}
	snapshots := []string{"SnapshotService/TakeSnapshot", "SnapshotService/ListSnapshotGoroutines"}
	captures := []string{"CaptureService/DeleteCapture"}
	for _, tc := range []struct {
		name string
		opts options
		// want は、「組み立てていない」で断る要求。
		want []string
	}{
		{name: "nothing optional", opts: options{use: with()}, want: slices.Concat(recording, breakpoints, snapshots, captures)},
		{name: "tracer", opts: options{use: with("tracer")}, want: slices.Concat(breakpoints, snapshots, captures)},
		{name: "debugger", opts: options{use: with("debugger")}, want: slices.Concat(recording, snapshots, captures)},
		{name: "snapshots", opts: options{use: with(), snapshots: snapshotfake.New()}, want: slices.Concat(recording, breakpoints, captures)},
		{name: "captures", opts: options{use: with(), captures: capturesfake.New()}, want: slices.Concat(recording, breakpoints, snapshots)},
		{name: "everything", opts: options{use: with("tracer", "debugger"), snapshots: snapshotfake.New(), captures: capturesfake.New()}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.opts.workDir = t.TempDir()
			base := startAppWith(t, tc.opts)
			var got []string
			for _, call := range slices.Sorted(maps.Keys(optionalCalls)) {
				if strings.Contains(errorMessage(t, base, call, optionalCalls[call]), "not configured") {
					got = append(got, call)
				}
			}
			if want := slices.Sorted(slices.Values(tc.want)); !slices.Equal(got, want) {
				t.Errorf("not configured = %v, want %v", got, want)
			}
		})
	}
}

// errorMessage は、call（<サービス>/<メソッド>）に JSON の body を送り、エラーの文を返す。エラーでなければ空。
func errorMessage(t *testing.T, base, call, body string) string {
	t.Helper()
	resp, err := http.Post(base+"/api/kaidoku.ui.v1."+call, "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode == http.StatusOK {
		return ""
	}
	var e struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(data, &e); err != nil || e.Code == "" {
		t.Fatalf("%s: status %d with %q, want a Connect error", call, resp.StatusCode, data)
	}
	if e.Code == connect.CodeInvalidArgument.String() && call != "TraceService/MeasureOverhead" {
		t.Errorf("%s: %s: the request does not reach the feature", call, e.Message)
	}
	return e.Message
}

// 観測する箇所を外す操作は、開いているゴールに残る（ほかのゴールを開いて戻っても外れたままで、戻せる）。ゴールを開けない
// （デバッガのない）組み立てでも、外して戻せる。
func TestAppKeepsProbeChangesInTheOpenGoal(t *testing.T) {
	const component, id = "kube-controller-manager", string(correlationbuiltin.ProbeKCMDeploymentSync)
	use := useFakes()
	use["tracer"] = Fake
	use["probecatalog"] = probebuiltin.Name
	withDebugger := maps.Clone(use)
	withDebugger["debugger"] = Fake

	t.Run("with a debugger", func(t *testing.T) {
		ctx, base := t.Context(), startApp(t, withDebugger)+"/api"
		goals := uiv1connect.NewGoalServiceClient(http.DefaultClient, base)
		probes := uiv1connect.NewProbeServiceClient(http.DefaultClient, base)
		create := func(title string) string {
			res, err := goals.CreateGoal(ctx, connect.NewRequest(&uiv1.CreateGoalRequest{Goal: &uiv1.Goal{Title: title}}))
			if err != nil {
				t.Fatal(err)
			}
			return res.Msg.GetId()
		}
		open := func(goal string) {
			if _, err := goals.OpenGoal(ctx, connect.NewRequest(&uiv1.OpenGoalRequest{Id: goal})); err != nil {
				t.Fatal(err)
			}
		}
		restore := func() error {
			_, err := probes.RestoreProbe(ctx, connect.NewRequest(&uiv1.RestoreProbeRequest{Component: component, Id: id}))
			return err
		}
		a, b := create("a"), create("b")
		open(a)
		if _, err := probes.RemoveProbe(ctx, connect.NewRequest(&uiv1.RemoveProbeRequest{Component: component, Id: id})); err != nil {
			t.Fatal(err)
		}
		open(b)
		if err := restore(); connect.CodeOf(err) != connect.CodeNotFound {
			t.Errorf("RestoreProbe in goal b = %v, want not_found: only goal a removed it", err)
		}
		open(a)
		if err := restore(); err != nil {
			t.Errorf("RestoreProbe in goal a = %v, want the removal kept in the goal", err)
		}
	})
	t.Run("without a debugger", func(t *testing.T) {
		probes := uiv1connect.NewProbeServiceClient(http.DefaultClient, startApp(t, use)+"/api")
		if _, err := probes.RemoveProbe(t.Context(), connect.NewRequest(&uiv1.RemoveProbeRequest{Component: component, Id: id})); err != nil {
			t.Fatal(err)
		}
		if _, err := probes.RestoreProbe(t.Context(), connect.NewRequest(&uiv1.RestoreProbeRequest{Component: component, Id: id})); err != nil {
			t.Errorf("RestoreProbe = %v, want the removed probe back", err)
		}
	})
}

// 組み立てていないと、エラーではなく空を返す項目も、API に渡っている。ゴールのスナップショットと見積もりは、知らないゴールを
// 調べて断る（渡していなければ、調べずに空を返す）。
func TestAppPassesInputsThatAreSilentWhenMissing(t *testing.T) {
	// フェイクのソースの定義にはデフォルトの参照先がないので、ソースとコンポーネントには、実際のデフォルトの定義を使う。
	use := useFakes()
	use["sourcecatalog"], use["componentcatalog"] = sourcebuiltin.Name, componentbuiltin.Name
	ctx, base := t.Context(), startAppWith(t, options{workDir: t.TempDir(), use: use, captures: capturesfake.New()})+"/api"
	sources, err := uiv1connect.NewClusterServiceClient(http.DefaultClient, base).ListSources(ctx, connect.NewRequest(&uiv1.ListSourcesRequest{}))
	if err != nil || len(sources.Msg.GetDefaults()) == 0 {
		t.Errorf("ListSources = %v, %v, want the default sources of the catalog", sources, err)
	}
	captures := uiv1connect.NewCaptureServiceClient(http.DefaultClient, base)
	if _, err := captures.ListCaptures(ctx, connect.NewRequest(&uiv1.ListCapturesRequest{GoalId: "missing"})); connect.CodeOf(err) != connect.CodeNotFound {
		t.Errorf("ListCaptures of an unknown goal = %v, want not_found", err)
	}
	if _, err := captures.EstimateCaptureSpace(ctx, connect.NewRequest(&uiv1.EstimateCaptureSpaceRequest{GoalId: "missing"})); connect.CodeOf(err) != connect.CodeNotFound {
		t.Errorf("EstimateCaptureSpace of an unknown goal = %v, want not_found", err)
	}
}

// 機能の組み立ては、コンポーネントを動かす前にアタッチするものを渡し、後始末するものを、閉じるのと逆の順に返す。app は実行環境を最初に
// 持つので、ブレークポイント、ソースの閲覧、実行環境の順に閉じる。ソースの閲覧は gopls の終わりを待つので、ブレークポイントより先に
// 閉じると、止まったコンポーネントからデバッガを外す前に強制終了されうる。
func TestNewAppHandsOverWhatToAttachAndClose(t *testing.T) {
	use := useFakes()
	use["tracer"], use["debugger"] = Fake, Fake
	watched := &watchedRuntime{ComponentRuntime: newCloseRecorder(t).ComponentRuntime}
	opts := options{workDir: t.TempDir(), use: use, runtime: watched}
	log := slog.New(slog.NewTextHandler(testWriter{t}, nil))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	env, err := newEnv(opts, log)
	if err != nil {
		t.Fatal(err)
	}
	parts, err := newCluster(ctx, env, opts)
	if err != nil {
		t.Fatal(err)
	}
	env.Catalog = parts.catalog
	// リーダーの見張りは、状態の変化を求めたあと、いつでもコンポーネントを起動し直しうる。
	watched.onStates = func() {
		if parts.attach.tracing == nil || parts.attach.breakpoints == nil {
			t.Error("a component could be restarted before what to attach was set")
		}
	}
	shared, err := newSharedParts(env, opts, parts.edits)
	if err != nil {
		t.Fatal(err)
	}
	features, err := newFeatures(ctx, env, opts, parts, shared, log)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		cancel()
		<-features.watchingLeader
		<-features.pruning
		<-features.finishing
		if err := closeAll(features.closers); err != nil {
			t.Error(err)
		}
	}()
	if !watched.asked {
		t.Error("nothing watches the component states")
	}
	if parts.attach.tracing == nil || parts.attach.breakpoints == nil {
		t.Errorf("attached before a component runs: tracing %v, breakpoints %v, want both", parts.attach.tracing != nil, parts.attach.breakpoints != nil)
	}
	if len(features.closers) != 2 {
		t.Fatalf("closers = %v, want the source view and the breakpoints", features.closers)
	}
	if _, ok := features.closers[0].(*usecase.SourceView); !ok {
		t.Errorf("closers[0] = %T, want *usecase.SourceView", features.closers[0])
	}
	if _, ok := features.closers[1].(breakpointsCloser); !ok {
		t.Errorf("closers[1] = %T, want breakpointsCloser", features.closers[1])
	}
}

// app は、実行環境と、機能の後始末するものをすべて持つ。機能の組み立てが途中で失敗したら、実行環境も閉じる。
func TestNewAppClosesEverything(t *testing.T) {
	log := slog.New(slog.NewTextHandler(testWriter{t}, nil))
	start := func(t *testing.T, use map[string]string, runtime *closeRecorder) (*app, error) {
		ctx, cancel := context.WithCancel(context.Background())
		ln, err := listenLoopback("127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		a, err := newApp(ctx, options{workDir: t.TempDir(), use: use, runtime: runtime}, ln, log)
		t.Cleanup(func() {
			cancel()
			ln.Close()
			if a != nil {
				a.wait(context.Background(), log)
			}
		})
		return a, err
	}
	withDebugger := useFakes()
	withDebugger["debugger"] = Fake

	t.Run("started", func(t *testing.T) {
		runtime := newCloseRecorder(t)
		a, err := start(t, withDebugger, runtime)
		if err != nil {
			t.Fatal(err)
		}
		if len(a.closers) != 3 || a.closers[0] != io.Closer(runtime) {
			t.Errorf("closers = %v, want the runtime, then the 2 of the features", a.closers)
		}
		if err := a.Close(); err != nil || !runtime.closed {
			t.Errorf("Close = %v, runtime closed %v, want the runtime closed", err, runtime.closed)
		}
	})
	t.Run("failed to build a feature", func(t *testing.T) {
		use := maps.Clone(withDebugger)
		use["docssource"] = "no-such-implementation"
		runtime := newCloseRecorder(t)
		if _, err := start(t, use, runtime); err == nil {
			t.Fatal("newApp succeeded, want the error of selecting the docs source")
		}
		if !runtime.closed {
			t.Error("the runtime was not closed")
		}
	})
}

// newCloseRecorder は、フェイクの実行環境に、Close を呼ばれたかを覚えさせたもの。
func newCloseRecorder(t *testing.T) *closeRecorder {
	t.Helper()
	catalog, err := componentCatalogs.Select(Env{}, useFakes())
	if err != nil {
		t.Fatal(err)
	}
	runtime, err := componentRuntimes.Select(Env{Catalog: catalog}, useFakes())
	if err != nil {
		t.Fatal(err)
	}
	return &closeRecorder{ComponentRuntime: runtime}
}

// watchedRuntime は、状態の変化を求められたときに onStates を呼ぶ実行環境。
type watchedRuntime struct {
	port.ComponentRuntime
	onStates func()
	asked    bool
}

func (r *watchedRuntime) States(ctx context.Context) (<-chan domain.StateChange, error) {
	r.onStates()
	r.asked = true
	return r.ComponentRuntime.States(ctx)
}
