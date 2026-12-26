package httpapi_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/encoding/prototext"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/httpapi"
	objectsubmitterfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/objectsubmitter/fake"
	tracestorefake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracestore/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
	commonv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/common/v1"
	tracev1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/trace/v1"
	uiv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1"
	"github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1/uiv1connect"
)

func (f *fixture) traceClient() uiv1connect.TraceServiceClient {
	return uiv1connect.NewTraceServiceClient(f.httpClient(), f.srv.URL+httpapi.APIPrefix)
}

var traceStart = time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)

func deploymentHeader(name, commit string, startedAt time.Time) domain.TraceHeader {
	return domain.TraceHeader{
		Object: domain.SubmittedObject{
			GVK:       domain.GroupVersionKind{Group: "apps", Version: "v1", Kind: "Deployment"},
			Namespace: "default",
			Name:      name,
			Operation: domain.OperationCreate,
		},
		Source:    domain.ResolvedSource{Spec: domain.SourceSpec{Location: "kubernetes", Ref: "v1.36.0"}, Commit: commit},
		Settings:  map[domain.ComponentName]domain.Settings{"kube-apiserver": {Flags: map[string]string{"v": "4"}}},
		StartedAt: startedAt,
	}
}

// addTrace は、steps と values を足したトレースを保存先に作り、result があれば完了する。
func addTrace(t *testing.T, store *tracestorefake.Store, h domain.TraceHeader, steps []domain.Step, values map[domain.StepID]domain.StepValues, marks []domain.SnapshotMark, result *domain.TraceResult, losses ...domain.TraceLoss) domain.TraceID {
	t.Helper()
	ctx := t.Context()
	id, err := store.Create(ctx, h)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range steps {
		if err := store.AppendStep(ctx, id, s, values[s.ID]); err != nil {
			t.Fatal(err)
		}
	}
	for _, m := range marks {
		if err := store.AppendSnapshot(ctx, id, m); err != nil {
			t.Fatal(err)
		}
	}
	for _, l := range losses {
		if err := store.AppendLoss(ctx, id, l); err != nil {
			t.Fatal(err)
		}
	}
	if result != nil {
		if err := store.Finish(ctx, id, *result); err != nil {
			t.Fatal(err)
		}
	}
	return id
}

func assertProtoEqual(t *testing.T, got, want proto.Message) {
	t.Helper()
	if !proto.Equal(got, want) {
		t.Errorf("got\n%s\nwant\n%s", prototext.Format(got), prototext.Format(want))
	}
}

func TestListTraces(t *testing.T) {
	f := newFixture(t)
	older := addTrace(t, f.traces, deploymentHeader("web", "aaa", traceStart), []domain.Step{{ID: "s1"}, {ID: "s2"}}, nil, nil,
		&domain.TraceResult{FinishedAt: traceStart.Add(time.Second)})
	podHeader := deploymentHeader("p", "bbb", traceStart.Add(time.Minute))
	podHeader.Object.GVK = domain.GroupVersionKind{Version: "v1", Kind: "Pod"}
	podHeader.Object.Operation = domain.OperationDelete
	podHeader.Edits = map[domain.ComponentName]domain.EditVersionID{"kube-controller-manager": "e1"}
	podHeader.Startup = []domain.ComponentName{"etcd", "kube-apiserver"}
	newer := addTrace(t, f.traces, podHeader, []domain.Step{{ID: "s1"}}, nil, nil, nil)

	deploymentSummary := &uiv1.TraceSummary{
		Id: string(older),
		Object: &tracev1.SubmittedObject{
			Gvk:       &tracev1.GroupVersionKind{Group: "apps", Version: "v1", Kind: "Deployment"},
			Namespace: "default",
			Name:      "web",
			Operation: tracev1.Operation_OPERATION_CREATE,
		},
		Commit:     "aaa",
		StartedAt:  timestamppb.New(traceStart),
		FinishedAt: timestamppb.New(traceStart.Add(time.Second)),
		StepCount:  2,
		Finished:   true,
	}
	// 記録の途中のトレースは finished_at を持たない。
	podSummary := &uiv1.TraceSummary{
		Id: string(newer),
		Object: &tracev1.SubmittedObject{
			Gvk:       &tracev1.GroupVersionKind{Version: "v1", Kind: "Pod"},
			Namespace: "default",
			Name:      "p",
			Operation: tracev1.Operation_OPERATION_DELETE,
		},
		Commit:    "bbb",
		StartedAt: timestamppb.New(traceStart.Add(time.Minute)),
		StepCount: 1,
		// 書き換えのバージョンを重ねたコンポーネントだけ、バージョンの ID が出る。
		Edits: map[string]string{"kube-controller-manager": "e1"},
		// 起動の記録では、起動したコンポーネントの名前が出る。
		Startup: []string{"etcd", "kube-apiserver"},
	}

	cases := []struct {
		name string
		req  *uiv1.ListTracesRequest
		want []*uiv1.TraceSummary
	}{
		{"all, newest first", &uiv1.ListTracesRequest{}, []*uiv1.TraceSummary{podSummary, deploymentSummary}},
		{"by kind", &uiv1.ListTracesRequest{Kind: "Deployment"}, []*uiv1.TraceSummary{deploymentSummary}},
		{"by commit", &uiv1.ListTracesRequest{Commit: "bbb"}, []*uiv1.TraceSummary{podSummary}},
		{"since", &uiv1.ListTracesRequest{Since: timestamppb.New(traceStart.Add(time.Second))}, []*uiv1.TraceSummary{podSummary}},
		{"no match", &uiv1.ListTracesRequest{Kind: "Service"}, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			res, err := f.traceClient().ListTraces(t.Context(), connect.NewRequest(c.req))
			if err != nil {
				t.Fatal(err)
			}
			assertProtoEqual(t, res.Msg, &uiv1.ListTracesResponse{Traces: c.want})
		})
	}
}

func TestGetTraceReturnsStepsLinksMergesAndRepetitions(t *testing.T) {
	f := newFixture(t)
	at := func(ms int) time.Time { return traceStart.Add(time.Duration(ms) * time.Millisecond) }
	rv := domain.CorrelationKey{Kind: domain.KeyResourceVersion, Value: "42"}
	wq := domain.CorrelationKey{Kind: domain.KeyWorkqueueKey, Value: "default/web"}
	steps := []domain.Step{
		{ID: "s1", Probe: "etcd-put", Component: "kube-apiserver", Kind: "write", Function: "store.Create", Goroutine: 7, Time: at(1),
			Stack: []domain.Frame{{Function: "store.Create", File: "store.go", Line: 10}, {Function: "handler.Create", File: "create.go", Line: 20}},
			Keys:  []domain.CorrelationKey{rv}},
		{ID: "s2", Probe: "sync", Component: "kube-controller-manager", Kind: "sync", Function: "syncDeployment", Goroutine: 9, Time: at(2),
			Keys: []domain.CorrelationKey{rv, wq}},
		{ID: "s3", Probe: "sync", Component: "kube-controller-manager", Kind: "sync", Function: "syncDeployment", Goroutine: 9, Time: at(3),
			Keys: []domain.CorrelationKey{wq}},
		{ID: "s5", Probe: "lease", Component: "kube-controller-manager", Function: "renew", Time: at(5)},
	}
	result := &domain.TraceResult{
		Links:     []domain.Link{{From: "s1", To: "s2", Rule: "resource-version", Basis: []domain.CorrelationKey{rv}}},
		Merges:    []domain.MergeGroup{{Steps: []domain.StepID{"s2", "s3"}, Key: wq}},
		Unrelated: []domain.StepID{"s5"},
		Captures: []domain.CaptureMark{{Capture: "cap-1", Component: "kube-controller-manager", Function: "syncDeployment", Goroutine: 9,
			At: at(2), Paused: 3 * time.Millisecond, Step: "s2"}},
		CaptureSkips: []domain.CaptureSkipMark{{Component: "kube-controller-manager", Function: "syncDeployment", Goroutine: 9,
			At: at(3), Reason: domain.CaptureOverBudget, Step: "s3"}},
		Overhead:   &domain.Overhead{WithTracing: 3 * time.Second, WithoutTracing: 2 * time.Second},
		FinishedAt: at(10),
	}
	marks := []domain.SnapshotMark{{ID: "snap-1", TakenAt: at(3)}}
	loss := domain.TraceLoss{ID: "s4", Lost: domain.LostEvents{Component: "etcd", Time: at(4), Count: 5}}
	id := addTrace(t, f.traces, deploymentHeader("web", "aaa", traceStart), steps, nil, marks, result, loss)
	deletion := domain.CaptureDeletion{Capture: "cap-1", At: at(20), Reason: domain.CaptureDeletedForSpace}
	if err := f.traces.AppendCaptureDeletion(t.Context(), id, deletion); err != nil {
		t.Fatal(err)
	}

	res, err := f.traceClient().GetTrace(t.Context(), connect.NewRequest(&uiv1.GetTraceRequest{Id: string(id), IncludeUnrelated: true}))
	if err != nil {
		t.Fatal(err)
	}
	rvp := &tracev1.CorrelationKey{Kind: "resourceVersion", Value: "42"}
	wqp := &tracev1.CorrelationKey{Kind: "workqueue-key", Value: "default/web"}
	want := &uiv1.Trace{
		Id: string(id),
		Header: &tracev1.Header{
			Object: &tracev1.SubmittedObject{
				Gvk:       &tracev1.GroupVersionKind{Group: "apps", Version: "v1", Kind: "Deployment"},
				Namespace: "default",
				Name:      "web",
				Operation: tracev1.Operation_OPERATION_CREATE,
			},
			Source:    &commonv1.ResolvedSource{Spec: &commonv1.SourceSpec{Location: "kubernetes", Ref: "v1.36.0"}, Commit: "aaa"},
			Settings:  map[string]*commonv1.Settings{"kube-apiserver": {Flags: map[string]string{"v": "4"}}},
			StartedAt: timestamppb.New(traceStart),
		},
		Steps: []*tracev1.Step{
			{Id: "s1", Probe: "etcd-put", Component: "kube-apiserver", Kind: "write", Function: "store.Create", Goroutine: 7, Time: timestamppb.New(at(1)),
				Stack: []*commonv1.Frame{{Function: "store.Create", File: "store.go", Line: 10}, {Function: "handler.Create", File: "create.go", Line: 20}},
				Keys:  []*tracev1.CorrelationKey{rvp}},
			{Id: "s2", Probe: "sync", Component: "kube-controller-manager", Kind: "sync", Function: "syncDeployment", Goroutine: 9, Time: timestamppb.New(at(2)),
				Keys: []*tracev1.CorrelationKey{rvp, wqp}},
			{Id: "s3", Probe: "sync", Component: "kube-controller-manager", Kind: "sync", Function: "syncDeployment", Goroutine: 9, Time: timestamppb.New(at(3)),
				Keys: []*tracev1.CorrelationKey{wqp}},
			{Id: "s5", Probe: "lease", Component: "kube-controller-manager", Function: "renew", Time: timestamppb.New(at(5))},
		},
		Snapshots: []*tracev1.SnapshotMark{{Id: "snap-1", TakenAt: timestamppb.New(at(3))}},
		Result: &tracev1.Result{
			Links:     []*tracev1.Link{{From: "s1", To: "s2", Rule: "resource-version", Basis: []*tracev1.CorrelationKey{rvp}}},
			Merges:    []*tracev1.MergeGroup{{Steps: []string{"s2", "s3"}, Key: wqp}},
			Unrelated: []string{"s5"},
			Captures: []*tracev1.CaptureMark{{Capture: "cap-1", Component: "kube-controller-manager", Function: "syncDeployment", Goroutine: 9,
				At: timestamppb.New(at(2)), Paused: durationpb.New(3 * time.Millisecond), Step: "s2"}},
			CaptureSkips: []*tracev1.CaptureSkipMark{{Component: "kube-controller-manager", Function: "syncDeployment", Goroutine: 9,
				At: timestamppb.New(at(3)), Reason: "over-budget", Step: "s3"}},
			Overhead:   &tracev1.Overhead{WithTracing: durationpb.New(3 * time.Second), WithoutTracing: durationpb.New(2 * time.Second)},
			FinishedAt: timestamppb.New(at(10)),
		},
		Repetitions: []*uiv1.Repetition{{Component: "kube-controller-manager", Probe: "sync", Key: wq.Value, Steps: []string{"s2", "s3"}}},
		Losses:      []*tracev1.Loss{{Id: "s4", Component: "etcd", Time: timestamppb.New(at(4)), Count: 5}},

		CaptureDeletions: []*tracev1.CaptureDeletion{{Capture: "cap-1", At: timestamppb.New(at(20)), Reason: "space"}},
	}
	assertProtoEqual(t, res.Msg, &uiv1.GetTraceResponse{Trace: want})
}

// TestGetTraceOrdersTheStepsInFlowOrder は、別のコンポーネントのステップが遅れて届いても、処理の流れの順に返し、保存したものは
// 変えないことを確かめる。
func TestGetTraceOrdersTheStepsInFlowOrder(t *testing.T) {
	f := newFixture(t)
	at := func(ms int) time.Time { return traceStart.Add(time.Duration(ms) * time.Millisecond) }
	steps := []domain.Step{
		{ID: "s1", Component: "kube-apiserver", Function: "parseEvent", Time: at(3)},
		{ID: "s2", Component: "kube-apiserver", Function: "OptimisticPut", Time: at(4)},
		{ID: "s3", Component: "etcd", Function: "Txn", Time: at(1)},
		{ID: "s4", Component: "etcd", Function: "put", Time: at(2)},
	}
	id := addTrace(t, f.traces, deploymentHeader("web", "aaa", traceStart), steps, nil, nil,
		&domain.TraceResult{Links: []domain.Link{{From: "s2", To: "s4"}, {From: "s4", To: "s1"}}, FinishedAt: at(9)})
	res, err := f.traceClient().GetTrace(t.Context(), connect.NewRequest(&uiv1.GetTraceRequest{Id: string(id)}))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, s := range res.Msg.GetTrace().GetSteps() {
		got = append(got, s.GetFunction())
	}
	if want := []string{"Txn", "OptimisticPut", "put", "parseEvent"}; !slices.Equal(got, want) {
		t.Errorf("steps = %q, want %q", got, want)
	}
	stored, err := f.traces.Get(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	if stored.Steps[0].ID != "s1" {
		t.Errorf("the first stored step = %s, want s1", stored.Steps[0].ID)
	}
}

func TestGetTraceWhileRecording(t *testing.T) {
	f := newFixture(t)
	id := addTrace(t, f.traces, deploymentHeader("web", "aaa", traceStart), []domain.Step{{ID: "s1", Component: "kube-apiserver", Time: traceStart}}, nil, nil, nil)
	res, err := f.traceClient().GetTrace(t.Context(), connect.NewRequest(&uiv1.GetTraceRequest{Id: string(id)}))
	if err != nil {
		t.Fatal(err)
	}
	tr := res.Msg.GetTrace()
	if tr.GetResult() != nil {
		t.Errorf("result = %v, want none while recording", tr.GetResult())
	}
	if len(tr.GetSteps()) != 1 || tr.GetSteps()[0].GetId() != "s1" {
		t.Errorf("steps = %v, want [s1]", tr.GetSteps())
	}
}

func TestGetStepValues(t *testing.T) {
	f := newFixture(t)
	values := domain.StepValues{Frames: []domain.FrameValues{
		{
			Args: []domain.Value{{Name: "d", Type: "*apps.Deployment", ConcreteType: "*apps.Deployment", Ref: "0xc000",
				Children: []domain.Value{{Name: "Name", Type: "string", Text: `"web"`}}}},
			Locals: []domain.Value{{Name: "err", Type: "error", Unreadable: "optimized away"}},
		},
		{},
	}}
	id := addTrace(t, f.traces, deploymentHeader("web", "aaa", traceStart), []domain.Step{{ID: "s1"}}, map[domain.StepID]domain.StepValues{"s1": values}, nil, nil)
	res, err := f.traceClient().GetStepValues(t.Context(), connect.NewRequest(&uiv1.GetStepValuesRequest{TraceId: string(id), StepId: "s1"}))
	if err != nil {
		t.Fatal(err)
	}
	want := &tracev1.StepValues{Frames: []*commonv1.FrameValues{
		{
			Args: []*commonv1.Value{{Name: "d", Type: "*apps.Deployment", ConcreteType: "*apps.Deployment", Ref: "0xc000",
				Children: []*commonv1.Value{{Name: "Name", Type: "string", Text: `"web"`}}}},
			Locals: []*commonv1.Value{{Name: "err", Type: "error", Unreadable: "optimized away"}},
		},
		{},
	}}
	assertProtoEqual(t, res.Msg, &uiv1.GetStepValuesResponse{Values: want})
}

func TestTraceServiceErrors(t *testing.T) {
	f := newFixture(t)
	id := addTrace(t, f.traces, deploymentHeader("web", "aaa", traceStart), []domain.Step{{ID: "s1"}}, nil, nil, nil)
	badHeader := deploymentHeader("bad", "aaa", traceStart)
	badHeader.Object.Operation = "scale"
	bad := addTrace(t, f.traces, badHeader, nil, nil, nil, nil)
	client := f.traceClient()
	cases := []struct {
		name string
		call func(context.Context) error
		want connect.Code
	}{
		{"get without id", func(ctx context.Context) error {
			_, err := client.GetTrace(ctx, connect.NewRequest(&uiv1.GetTraceRequest{}))
			return err
		}, connect.CodeInvalidArgument},
		{"get unknown trace", func(ctx context.Context) error {
			_, err := client.GetTrace(ctx, connect.NewRequest(&uiv1.GetTraceRequest{Id: "nope"}))
			return err
		}, connect.CodeNotFound},
		{"values without step id", func(ctx context.Context) error {
			_, err := client.GetStepValues(ctx, connect.NewRequest(&uiv1.GetStepValuesRequest{TraceId: string(id)}))
			return err
		}, connect.CodeInvalidArgument},
		{"values without trace id", func(ctx context.Context) error {
			_, err := client.GetStepValues(ctx, connect.NewRequest(&uiv1.GetStepValuesRequest{StepId: "s1"}))
			return err
		}, connect.CodeInvalidArgument},
		{"values of unknown trace", func(ctx context.Context) error {
			_, err := client.GetStepValues(ctx, connect.NewRequest(&uiv1.GetStepValuesRequest{TraceId: "nope", StepId: "s1"}))
			return err
		}, connect.CodeNotFound},
		{"values of unknown step", func(ctx context.Context) error {
			_, err := client.GetStepValues(ctx, connect.NewRequest(&uiv1.GetStepValuesRequest{TraceId: string(id), StepId: "s9"}))
			return err
		}, connect.CodeNotFound},
		// 保存先が返した、送信の操作として知らない値は、UI のエラーではないので internal にする。
		{"get trace with unknown operation", func(ctx context.Context) error {
			_, err := client.GetTrace(ctx, connect.NewRequest(&uiv1.GetTraceRequest{Id: string(bad)}))
			return err
		}, connect.CodeInternal},
		{"list with unknown operation", func(ctx context.Context) error {
			_, err := client.ListTraces(ctx, connect.NewRequest(&uiv1.ListTracesRequest{Commit: "aaa"}))
			return err
		}, connect.CodeInternal},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := connect.CodeOf(c.call(t.Context())); got != c.want {
				t.Errorf("got %v, want %v", got, c.want)
			}
		})
	}
}

// 記録の途中にコンポーネントを起動し直したマークを、足した順に返す。
func TestGetTraceRestarts(t *testing.T) {
	f := newFixture(t)
	at := func(ms int) time.Time { return traceStart.Add(time.Duration(ms) * time.Millisecond) }
	id := addTrace(t, f.traces, deploymentHeader("web", "aaa", traceStart), []domain.Step{{ID: "s1", Component: "kube-scheduler", Time: traceStart}}, nil, nil, nil)
	for _, m := range []domain.RestartMark{
		{Component: "kube-scheduler", At: at(2), Reason: domain.RestartLeaderLost},
		{Component: "kube-controller-manager", At: at(3)},
	} {
		if err := f.traces.AppendRestart(t.Context(), id, m); err != nil {
			t.Fatal(err)
		}
	}
	res, err := f.traceClient().GetTrace(t.Context(), connect.NewRequest(&uiv1.GetTraceRequest{Id: string(id)}))
	if err != nil {
		t.Fatal(err)
	}
	want := []*tracev1.RestartMark{
		{Component: "kube-scheduler", At: timestamppb.New(at(2)), Reason: "leader-lost"},
		{Component: "kube-controller-manager", At: timestamppb.New(at(3))},
	}
	got := res.Msg.GetTrace().GetRestarts()
	if len(got) != len(want) {
		t.Fatalf("restarts = %v, want %v", got, want)
	}
	for i := range want {
		assertProtoEqual(t, got[i], want[i])
	}
}

// 記録の途中に観測した Service へのアクセスを、足した順に返す。id はステップと同じ ID の空間のまま返す。
func TestGetTraceAccesses(t *testing.T) {
	f := newFixture(t)
	at := func(ms int) time.Time { return traceStart.Add(time.Duration(ms) * time.Millisecond) }
	id := addTrace(t, f.traces, deploymentHeader("web", "aaa", traceStart), []domain.Step{{ID: "s1", Component: "kube-scheduler", Time: traceStart}}, nil, nil, nil)
	flow := domain.FlowFacts{
		Protocol: domain.FlowTCP,
		Hook:     domain.FlowLocalOut,
		Original: domain.FlowTuple{SrcIP: "10.244.0.5", SrcPort: 40000, DstIP: "10.96.0.100", DstPort: 80},
		Reply:    domain.FlowTuple{SrcIP: "10.244.0.9", SrcPort: 8080, DstIP: "10.244.0.5", DstPort: 40000},
	}
	for _, a := range []domain.TraceAccess{
		{ID: "a2", Access: domain.Access{Component: "pod-network", Time: at(5), Flow: flow}},
		{ID: "a1", Access: domain.Access{Component: "pod-network", Time: at(2), Flow: flow}},
	} {
		if err := f.traces.AppendAccess(t.Context(), id, a); err != nil {
			t.Fatal(err)
		}
	}
	res, err := f.traceClient().GetTrace(t.Context(), connect.NewRequest(&uiv1.GetTraceRequest{Id: string(id)}))
	if err != nil {
		t.Fatal(err)
	}
	wantFlow := &tracev1.FlowFacts{
		Protocol: "tcp",
		Hook:     "local-out",
		Original: &tracev1.FlowTuple{SrcIp: "10.244.0.5", SrcPort: 40000, DstIp: "10.96.0.100", DstPort: 80},
		Reply:    &tracev1.FlowTuple{SrcIp: "10.244.0.9", SrcPort: 8080, DstIp: "10.244.0.5", DstPort: 40000},
	}
	want := []*tracev1.Access{
		{Id: "a2", Component: "pod-network", Time: timestamppb.New(at(5)), Flow: wantFlow},
		{Id: "a1", Component: "pod-network", Time: timestamppb.New(at(2)), Flow: wantFlow},
	}
	got := res.Msg.GetTrace().GetAccesses()
	if len(got) != len(want) {
		t.Fatalf("accesses = %v, want %v", got, want)
	}
	for i := range want {
		assertProtoEqual(t, got[i], want[i])
	}
}

// keepingStub は、どのトレースにも同じ答えを返す httpapi.TraceRetention。
type keepingStub struct {
	keeping usecase.TraceKeeping
	err     error
}

func (k keepingStub) Keeping(context.Context, domain.TraceID) (usecase.TraceKeeping, error) {
	return k.keeping, k.err
}

func TestGetTraceRetention(t *testing.T) {
	const week = 7 * 24 * time.Hour
	expires := time.Date(2026, 12, 26, 2, 22, 23, 0, time.UTC)
	for _, tt := range []struct {
		name      string
		retention httpapi.TraceRetention
		want      *uiv1.TraceRetention
	}{
		{"traces are not removed", nil, nil},
		{
			"in use", keepingStub{keeping: usecase.TraceKeeping{State: usecase.TraceInUse, After: week}},
			&uiv1.TraceRetention{State: uiv1.TraceRetentionState_TRACE_RETENTION_STATE_IN_USE, After: durationpb.New(week)},
		},
		{
			"running", keepingStub{keeping: usecase.TraceKeeping{State: usecase.TraceRunning, ExpiresAt: expires, After: week}},
			&uiv1.TraceRetention{State: uiv1.TraceRetentionState_TRACE_RETENTION_STATE_RUNNING, ExpiresAt: timestamppb.New(expires), After: durationpb.New(week)},
		},
		{
			"scheduled", keepingStub{keeping: usecase.TraceKeeping{State: usecase.TraceScheduled, ExpiresAt: expires, After: week}},
			&uiv1.TraceRetention{State: uiv1.TraceRetentionState_TRACE_RETENTION_STATE_SCHEDULED, ExpiresAt: timestamppb.New(expires), After: durationpb.New(week)},
		},
		{
			"linked", keepingStub{keeping: usecase.TraceKeeping{State: usecase.TraceLinked, After: week}},
			&uiv1.TraceRetention{State: uiv1.TraceRetentionState_TRACE_RETENTION_STATE_LINKED, After: durationpb.New(week)},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			res, err := retentionClient(t, tt.retention).GetTraceRetention(t.Context(), connect.NewRequest(&uiv1.GetTraceRetentionRequest{Id: "trace-1"}))
			if err != nil {
				t.Fatal(err)
			}
			assertProtoEqual(t, res.Msg.GetRetention(), tt.want)
		})
	}
}

func TestGetTraceRetentionErrors(t *testing.T) {
	client := retentionClient(t, keepingStub{err: domain.ErrNotFound})
	for id, want := range map[string]connect.Code{"": connect.CodeInvalidArgument, "trace-404": connect.CodeNotFound} {
		if _, err := client.GetTraceRetention(t.Context(), connect.NewRequest(&uiv1.GetTraceRetentionRequest{Id: id})); connect.CodeOf(err) != want {
			t.Errorf("GetTraceRetention(%q) = %v, want %v", id, err, want)
		}
	}
}

func retentionClient(t *testing.T, retention httpapi.TraceRetention) uiv1connect.TraceServiceClient {
	t.Helper()
	return newFixtureWith(t, objectsubmitterfake.New(), func(c *httpapi.Config) { c.Recording.Retention = retention }).traceClient()
}
