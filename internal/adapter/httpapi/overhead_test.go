package httpapi_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/durationpb"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/httpapi"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
	uiv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1"
)

// stubMeter は httpapi.OverheadMeter の試験用の実装。release を閉じるか ctx が終わるまで測り終えず、受け取った
// 要求を覚える。
type stubMeter struct {
	release chan struct{}
	trace   domain.Trace
	err     error

	mu   sync.Mutex
	reqs []usecase.OverheadRequest
}

func newStubMeter(trace domain.Trace, err error) *stubMeter {
	return &stubMeter{release: make(chan struct{}), trace: trace, err: err}
}

func (m *stubMeter) Measure(ctx context.Context, req usecase.OverheadRequest) (domain.Trace, error) {
	m.mu.Lock()
	m.reqs = append(m.reqs, req)
	m.mu.Unlock()
	select {
	case <-m.release:
		return m.trace, m.err
	case <-ctx.Done():
		return domain.Trace{}, ctx.Err()
	}
}

func (m *stubMeter) requests() []usecase.OverheadRequest {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]usecase.OverheadRequest(nil), m.reqs...)
}

func withOverhead(m httpapi.OverheadMeter) func(*httpapi.Config) {
	return func(c *httpapi.Config) { c.Recording.Overhead = m }
}

const overheadManifest = `apiVersion: apps/v1
kind: Deployment
metadata:
  name: web
  namespace: demo
  labels:
    app: web
spec:
  replicas: 1
`

// waitOverhead は、測定の状態が want になるまで問い合わせる。
func waitOverhead(t *testing.T, client interface {
	GetOverheadMeasurement(context.Context, *connect.Request[uiv1.GetOverheadMeasurementRequest]) (*connect.Response[uiv1.GetOverheadMeasurementResponse], error)
}, want uiv1.OverheadMeasurementState) *uiv1.GetOverheadMeasurementResponse {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		res, err := client.GetOverheadMeasurement(t.Context(), connect.NewRequest(&uiv1.GetOverheadMeasurementRequest{}))
		if err != nil {
			t.Fatal(err)
		}
		if res.Msg.GetState() == want {
			return res.Msg
		}
		if time.Now().After(deadline) {
			t.Fatalf("state = %s, want %s", res.Msg.GetState(), want)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// placedIn は、いつも同じ namespace に置かれると答える httpapi.NamespaceResolver。
type placedIn string

func (p placedIn) ResolveNamespace(context.Context, domain.Object) (string, error) {
	return string(p), nil
}

// 測るために送るオブジェクトの namespace も、送信した先にそろえる（Issue #948）。
func TestMeasureOverheadUsesTheNamespaceItSubmitsTo(t *testing.T) {
	meter := newStubMeter(domain.Trace{ID: "t1"}, nil)
	close(meter.release)
	f := newFixtureWith(t, nil, withOverhead(meter), withNamespaces(placedIn("default")))
	client := f.traceClient()
	manifest := "apiVersion: apps/v1\nkind: Deployment\nmetadata:\n  name: web\n"
	if _, err := client.MeasureOverhead(t.Context(), connect.NewRequest(&uiv1.MeasureOverheadRequest{Manifest: manifest})); err != nil {
		t.Fatal(err)
	}
	waitOverhead(t, client, uiv1.OverheadMeasurementState_OVERHEAD_MEASUREMENT_STATE_SUCCEEDED)
	obj, err := meter.requests()[0].Object("traced-1-web")
	if err != nil {
		t.Fatal(err)
	}
	if obj.Name != "traced-1-web" || obj.Namespace != "default" {
		t.Errorf("object = %s/%s, want default/traced-1-web", obj.Namespace, obj.Name)
	}
}

// 測定は待たずに返し、進み具合と結果を問い合わせで読める。測っている途中は重ねて始めない。
func TestMeasureOverheadRunsInBackground(t *testing.T) {
	meter := newStubMeter(domain.Trace{ID: "t1"}, nil)
	f := newFixtureWith(t, nil, withOverhead(meter))
	client := f.traceClient()
	ctx := t.Context()

	idle := waitOverhead(t, client, uiv1.OverheadMeasurementState_OVERHEAD_MEASUREMENT_STATE_IDLE)
	if idle.GetStartedAt() != nil {
		t.Errorf("idle started_at = %v", idle.GetStartedAt())
	}
	res, err := client.MeasureOverhead(ctx, connect.NewRequest(&uiv1.MeasureOverheadRequest{Manifest: overheadManifest}))
	if err != nil {
		t.Fatal(err)
	}
	if res.Msg.GetRuns() != usecase.DefaultOverheadRuns {
		t.Errorf("runs = %d, want the default %d", res.Msg.GetRuns(), usecase.DefaultOverheadRuns)
	}
	running := waitOverhead(t, client, uiv1.OverheadMeasurementState_OVERHEAD_MEASUREMENT_STATE_RUNNING)
	if running.GetName() != "web" || running.GetRuns() != usecase.DefaultOverheadRuns || running.GetStartedAt() == nil || running.GetFinishedAt() != nil || running.GetTraceId() != "" {
		t.Errorf("running = %v", running)
	}
	_, err = client.MeasureOverhead(ctx, connect.NewRequest(&uiv1.MeasureOverheadRequest{Manifest: overheadManifest, Runs: 3}))
	if got := connect.CodeOf(err); got != connect.CodeAlreadyExists {
		t.Errorf("second measure: code = %v (%v), want already_exists", got, err)
	}

	close(meter.release)
	done := waitOverhead(t, client, uiv1.OverheadMeasurementState_OVERHEAD_MEASUREMENT_STATE_SUCCEEDED)
	if done.GetTraceId() != "t1" || done.GetError() != "" || done.GetFinishedAt() == nil {
		t.Errorf("done = %v", done)
	}

	reqs := meter.requests()
	if len(reqs) != 1 {
		t.Fatalf("measure was called %d times, want 1", len(reqs))
	}
	req := reqs[0]
	if req.Name != "web" || req.Runs != usecase.DefaultOverheadRuns {
		t.Errorf("request = name %q, runs %d", req.Name, req.Runs)
	}
	obj, err := req.Object("untraced-2-web")
	if err != nil {
		t.Fatal(err)
	}
	if obj.Name != "untraced-2-web" || obj.Namespace != "demo" || obj.GVK != (domain.GroupVersionKind{Group: "apps", Version: "v1", Kind: "Deployment"}) {
		t.Errorf("renamed object = %+v", obj)
	}
	// 名前のほかはそのまま送る。
	for _, want := range []string{`"name":"untraced-2-web"`, `"replicas":1`, `"app":"web"`} {
		if !strings.Contains(string(obj.Manifest), want) {
			t.Errorf("manifest %s lacks %s", obj.Manifest, want)
		}
	}

	// 終わったあとは、また始められる。
	if _, err := client.MeasureOverhead(ctx, connect.NewRequest(&uiv1.MeasureOverheadRequest{Manifest: overheadManifest, Runs: 3})); err != nil {
		t.Fatal(err)
	}
	if got := waitOverhead(t, client, uiv1.OverheadMeasurementState_OVERHEAD_MEASUREMENT_STATE_SUCCEEDED).GetRuns(); got != 3 {
		t.Errorf("runs of the second measurement = %d, want 3", got)
	}
}

// 測り終えられなかったときは、理由と、記録できたトレースを返す。
func TestMeasureOverheadReportsFailure(t *testing.T) {
	meter := newStubMeter(domain.Trace{ID: "t9"}, errors.New("cleanup did not settle"))
	close(meter.release)
	f := newFixtureWith(t, nil, withOverhead(meter))
	client := f.traceClient()

	if _, err := client.MeasureOverhead(t.Context(), connect.NewRequest(&uiv1.MeasureOverheadRequest{Manifest: overheadManifest, Runs: 1})); err != nil {
		t.Fatal(err)
	}
	failed := waitOverhead(t, client, uiv1.OverheadMeasurementState_OVERHEAD_MEASUREMENT_STATE_FAILED)
	if failed.GetError() != "cleanup did not settle" || failed.GetTraceId() != "t9" || failed.GetFinishedAt() == nil {
		t.Errorf("failed = %v", failed)
	}
}

// 測れない要求は、測り始めずにエラーを返す。
func TestMeasureOverheadRejects(t *testing.T) {
	meter := newStubMeter(domain.Trace{}, nil)
	rec := &stubRecording{}
	f := newFixtureWith(t, nil, withOverhead(meter), withRecording(rec))
	client := f.traceClient()
	ctx := t.Context()

	for _, tc := range []struct {
		name string
		req  *uiv1.MeasureOverheadRequest
		want connect.Code
	}{
		{"no manifest", &uiv1.MeasureOverheadRequest{}, connect.CodeInvalidArgument},
		{"no name", &uiv1.MeasureOverheadRequest{Manifest: "apiVersion: v1\nkind: ConfigMap\n"}, connect.CodeInvalidArgument},
		{"broken yaml", &uiv1.MeasureOverheadRequest{Manifest: "a: [b"}, connect.CodeInvalidArgument},
		{"negative runs", &uiv1.MeasureOverheadRequest{Manifest: overheadManifest, Runs: -1}, connect.CodeInvalidArgument},
		{"too many runs", &uiv1.MeasureOverheadRequest{Manifest: overheadManifest, Runs: usecase.MaxOverheadRuns + 1}, connect.CodeInvalidArgument},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := client.MeasureOverhead(ctx, connect.NewRequest(tc.req))
			if got := connect.CodeOf(err); got != tc.want {
				t.Errorf("code = %v (%v), want %v", got, err, tc.want)
			}
		})
	}

	t.Run("recording", func(t *testing.T) {
		if _, err := rec.Start(ctx, domain.SubmittedObject{}); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _, _ = rec.Stop(ctx) })
		_, err := client.MeasureOverhead(ctx, connect.NewRequest(&uiv1.MeasureOverheadRequest{Manifest: overheadManifest}))
		if got := connect.CodeOf(err); got != connect.CodeAlreadyExists {
			t.Errorf("code = %v (%v), want already_exists", got, err)
		}
	})

	if n := len(meter.requests()); n != 0 {
		t.Errorf("measure was called %d times, want 0", n)
	}
	waitOverhead(t, client, uiv1.OverheadMeasurementState_OVERHEAD_MEASUREMENT_STATE_IDLE)
}

// 測る準備がなければ、測る要求は failed_precondition、状態は一度も測っていないと答える。
func TestMeasureOverheadWithoutMeter(t *testing.T) {
	f := newFixture(t)
	client := f.traceClient()

	_, err := client.MeasureOverhead(t.Context(), connect.NewRequest(&uiv1.MeasureOverheadRequest{Manifest: overheadManifest}))
	if got := connect.CodeOf(err); got != connect.CodeFailedPrecondition {
		t.Errorf("code = %v (%v), want failed_precondition", got, err)
	}
	waitOverhead(t, client, uiv1.OverheadMeasurementState_OVERHEAD_MEASUREMENT_STATE_IDLE)
}

// トレースに組ごとの重さがあれば、差の中央値と2つの範囲を計算して返す。
func TestGetTraceOverheadSummary(t *testing.T) {
	f := newFixture(t)
	ms := func(n int) time.Duration { return time.Duration(n) * time.Millisecond }
	runs := make([]domain.OverheadRun, 0, 6)
	for i := range 6 {
		runs = append(runs, domain.OverheadRun{WithTracing: ms(100 + 10*i), WithoutTracing: ms(100)})
	}
	o := domain.NewOverhead(runs)
	want, ok := o.GapSummary()
	if !ok || !want.HasMedianRange {
		t.Fatalf("summary of 6 runs = %+v, %v", want, ok)
	}
	withRuns := addTrace(t, f.traces, domain.TraceHeader{StartedAt: time.Unix(1, 0)}, nil, nil, nil, &domain.TraceResult{Overhead: &o, FinishedAt: time.Unix(2, 0)})
	old := domain.Overhead{WithTracing: ms(120), WithoutTracing: ms(100)}
	withoutRuns := addTrace(t, f.traces, domain.TraceHeader{StartedAt: time.Unix(3, 0)}, nil, nil, nil, &domain.TraceResult{Overhead: &old, FinishedAt: time.Unix(4, 0)})
	client := f.traceClient()

	got, err := client.GetTrace(t.Context(), connect.NewRequest(&uiv1.GetTraceRequest{Id: string(withRuns)}))
	if err != nil {
		t.Fatal(err)
	}
	assertProtoEqual(t, got.Msg.GetTrace().GetOverheadSummary(), &uiv1.OverheadSummary{
		Median:         durationpb.New(want.Median),
		Q1:             durationpb.New(want.Q1),
		Q3:             durationpb.New(want.Q3),
		MedianLow:      durationpb.New(want.MedianLow),
		MedianHigh:     durationpb.New(want.MedianHigh),
		HasMedianRange: true,
	})

	// 組ごとの値を持たない前のバージョンのトレースには、まとめを付けない。
	got, err = client.GetTrace(t.Context(), connect.NewRequest(&uiv1.GetTraceRequest{Id: string(withoutRuns)}))
	if err != nil {
		t.Fatal(err)
	}
	if s := got.Msg.GetTrace().GetOverheadSummary(); s != nil {
		t.Errorf("summary without runs = %v", s)
	}
}
