package httpapi_test

import (
	"context"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/httpapi"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	uiv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1"
)

// stubRecording は httpapi.Recording の試験用の実装。始めた記録の送信したオブジェクトを覚える。
type stubRecording struct {
	mu       sync.Mutex
	current  domain.TraceID
	next     int
	starts   []domain.SubmittedObject
	startErr error
}

func (r *stubRecording) Start(_ context.Context, object domain.SubmittedObject) (domain.TraceID, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.startErr != nil {
		return "", r.startErr
	}
	if r.current != "" {
		return "", domain.ErrAlreadyExists
	}
	r.next++
	r.current = domain.TraceID("t" + strconv.Itoa(r.next))
	r.starts = append(r.starts, object)
	return r.current, nil
}

func (r *stubRecording) Stop(context.Context) (domain.TraceID, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.current == "" {
		return "", domain.ErrNotFound
	}
	id := r.current
	r.current = ""
	return id, nil
}

func (r *stubRecording) Current() (domain.TraceID, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.current, r.current != ""
}

func (r *stubRecording) started() []domain.SubmittedObject {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.starts)
}

func withRecording(r httpapi.Recording) func(*httpapi.Config) {
	return func(c *httpapi.Config) { c.Recording = r }
}

// 記録は、送信を待たずに始めて、終えられる（kubectl など UI 以外から送るとき）。
func TestRecordingStartStop(t *testing.T) {
	rec := &stubRecording{}
	f := newFixtureWith(t, nil, withRecording(rec))
	client := f.traceClient()
	ctx := t.Context()

	started, err := client.StartRecording(ctx, connect.NewRequest(&uiv1.StartRecordingRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	if got := rec.started(); len(got) != 1 || got[0] != (domain.SubmittedObject{}) {
		t.Errorf("starts = %+v, want one without an object", got)
	}
	state, err := client.GetRecording(ctx, connect.NewRequest(&uiv1.GetRecordingRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	if !state.Msg.GetRecording() || state.Msg.GetTraceId() != started.Msg.GetTraceId() {
		t.Errorf("GetRecording = %v, want recording %q", state.Msg, started.Msg.GetTraceId())
	}
	if _, err := client.StartRecording(ctx, connect.NewRequest(&uiv1.StartRecordingRequest{})); connect.CodeOf(err) != connect.CodeAlreadyExists {
		t.Errorf("second StartRecording = %v, want already_exists", err)
	}
	stopped, err := client.StopRecording(ctx, connect.NewRequest(&uiv1.StopRecordingRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	if stopped.Msg.GetTraceId() != started.Msg.GetTraceId() {
		t.Errorf("StopRecording = %q, want %q", stopped.Msg.GetTraceId(), started.Msg.GetTraceId())
	}
	if _, err := client.StopRecording(ctx, connect.NewRequest(&uiv1.StopRecordingRequest{})); connect.CodeOf(err) != connect.CodeNotFound {
		t.Errorf("second StopRecording = %v, want not_found", err)
	}
	state, err = client.GetRecording(ctx, connect.NewRequest(&uiv1.GetRecordingRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	if state.Msg.GetRecording() || state.Msg.GetTraceId() != "" {
		t.Errorf("GetRecording after stop = %v, want not recording", state.Msg)
	}
}

// 記録の操作がなければ、開始と停止は failed_precondition、状態は記録していないと答える。
func TestRecordingNotConfigured(t *testing.T) {
	client := newFixture(t).traceClient()
	ctx := t.Context()
	if _, err := client.StartRecording(ctx, connect.NewRequest(&uiv1.StartRecordingRequest{})); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("StartRecording = %v, want failed_precondition", err)
	}
	if _, err := client.StopRecording(ctx, connect.NewRequest(&uiv1.StopRecordingRequest{})); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("StopRecording = %v, want failed_precondition", err)
	}
	state, err := client.GetRecording(ctx, connect.NewRequest(&uiv1.GetRecordingRequest{}))
	if err != nil || state.Msg.GetRecording() {
		t.Errorf("GetRecording = %v, %v, want not recording", state, err)
	}
}

// UI から送信したとき、記録の途中でなければ、送信したオブジェクトを起点に記録を始めてから送る。記録の途中なら
// その記録に任せる。記録を始められなければ送らない。
func TestSubmitObjectStartsRecording(t *testing.T) {
	manifest := "apiVersion: apps/v1\nkind: Deployment\nmetadata:\n  name: web\n  namespace: default\n"
	web := domain.SubmittedObject{GVK: deployment, Namespace: "default", Name: "web", Operation: domain.OperationCreate}
	cases := []struct {
		name       string
		recording  bool
		startErr   error
		wantStarts []domain.SubmittedObject
		wantCode   connect.Code
		wantSubmit int
	}{
		{name: "not recording", wantStarts: []domain.SubmittedObject{web}, wantSubmit: 1},
		{name: "already recording", recording: true, wantStarts: []domain.SubmittedObject{{}}, wantSubmit: 1},
		{name: "cannot start", startErr: domain.ErrNotReady, wantCode: connect.CodeFailedPrecondition},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rec := &stubRecording{}
			f := newFixtureWith(t, nil, withRecording(rec))
			f.addKinds()
			if c.recording {
				if _, err := f.traceClient().StartRecording(t.Context(), connect.NewRequest(&uiv1.StartRecordingRequest{})); err != nil {
					t.Fatal(err)
				}
			}
			rec.startErr = c.startErr
			_, err := f.objectClient().SubmitObject(t.Context(), connect.NewRequest(&uiv1.SubmitObjectRequest{Operation: "create", Manifest: manifest}))
			if c.wantCode != 0 {
				if connect.CodeOf(err) != c.wantCode {
					t.Fatalf("SubmitObject = %v, want %v", err, c.wantCode)
				}
			} else if err != nil {
				t.Fatal(err)
			}
			if got := rec.started(); !slices.Equal(got, c.wantStarts) {
				t.Errorf("starts = %+v, want %+v", got, c.wantStarts)
			}
			if got := len(f.submitter.Submissions()); got != c.wantSubmit {
				t.Errorf("submissions = %d, want %d", got, c.wantSubmit)
			}
		})
	}
}

// GetTrace は、既定で送信したデータに関係しない処理のステップと、それを指す関連付けとまとまりを除く。
// include_unrelated で含める（TestGetTraceReturnsStepsLinksMergesAndRepetitions）。
func TestGetTraceHidesUnrelatedByDefault(t *testing.T) {
	f := newFixture(t)
	at := func(s int) time.Time { return traceStart.Add(time.Duration(s) * time.Second) }
	wq := domain.CorrelationKey{Kind: "workqueue-key", Value: "default/web"}
	other := domain.CorrelationKey{Kind: "workqueue-key", Value: "default/other"}
	syncStep := func(id domain.StepID, s int, k domain.CorrelationKey) domain.Step {
		return domain.Step{ID: id, Probe: "sync", Component: "kube-controller-manager", Function: "syncDeployment", Time: at(s), Keys: []domain.CorrelationKey{k}}
	}
	steps := []domain.Step{syncStep("s1", 1, wq), syncStep("s2", 2, other), syncStep("s3", 3, other), syncStep("s4", 4, wq), {ID: "s5", Component: "etcd", Time: at(5), Lost: 1}}
	result := &domain.TraceResult{
		Links:        []domain.Link{{From: "s2", To: "s3", Rule: "workqueue"}},
		Merges:       []domain.MergeGroup{{Steps: []domain.StepID{"s1", "s4"}, Key: wq}, {Steps: []domain.StepID{"s2", "s3"}, Key: other}},
		Uncorrelated: []domain.StepID{"s5"},
		Unrelated:    []domain.StepID{"s2", "s3"},
		FinishedAt:   at(10),
	}
	id := addTrace(t, f.traces, deploymentHeader("web", "aaa", traceStart), steps, nil, nil, result)

	res, err := f.traceClient().GetTrace(t.Context(), connect.NewRequest(&uiv1.GetTraceRequest{Id: string(id)}))
	if err != nil {
		t.Fatal(err)
	}
	tr := res.Msg.GetTrace()
	var ids []string
	for _, s := range tr.GetSteps() {
		ids = append(ids, s.GetId())
	}
	if !slices.Equal(ids, []string{"s1", "s4", "s5"}) {
		t.Errorf("steps = %v, want [s1 s4 s5]", ids)
	}
	r := tr.GetResult()
	if len(r.GetLinks()) != 0 || len(r.GetMerges()) != 1 || !slices.Equal(r.GetMerges()[0].GetSteps(), []string{"s1", "s4"}) ||
		!slices.Equal(r.GetUncorrelated(), []string{"s5"}) || len(r.GetUnrelated()) != 0 {
		t.Errorf("result = %v, want only the merge of s1 and s4, s5 uncorrelated and no unrelated", r)
	}
	if reps := tr.GetRepetitions(); len(reps) != 1 || reps[0].GetKey() != wq.Value {
		t.Errorf("repetitions = %v, want only %s", reps, wq.Value)
	}
	// 保存先のトレースは変わらない。
	stored, err := f.traces.Get(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	if len(stored.Steps) != 5 || !slices.Equal(stored.Result.Unrelated, result.Unrelated) {
		t.Errorf("stored trace changed: %d steps, unrelated %v", len(stored.Steps), stored.Result.Unrelated)
	}
}
