package httpapi_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/httpapi"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
	tracev1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/trace/v1"
	uiv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1"
)

// stubRecording は httpapi.Recording の試験用の実装。始めた記録の送信したオブジェクトを覚える。
type stubRecording struct {
	mu       sync.Mutex
	current  domain.TraceID
	next     int
	starts   []domain.SubmittedObject
	startErr error
	// object と startup は、記録の途中の記録が何を記録しているか。
	object  domain.SubmittedObject
	startup []domain.ComponentName
	// stopErr は StopTrace が返すエラー。stuck なら、StopTrace で終えずに記録の途中のままにする。
	stopErr error
	stuck   bool
	// recordedStarts は RecordStart に渡ったコンポーネント。渡った順。
	recordedStarts []domain.ComponentName
	// last は、最後に終わった記録。まだなければゼロ値。
	last usecase.EndedRecording
}

func (r *stubRecording) LastEnded() (usecase.EndedRecording, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.last, r.last != usecase.EndedRecording{}
}

// RecordStart は、run のあいだだけ記録の途中にする。
func (r *stubRecording) RecordStart(ctx context.Context, component domain.ComponentName, run func(context.Context) error) error {
	r.mu.Lock()
	r.next++
	r.current = domain.TraceID("t" + strconv.Itoa(r.next))
	r.recordedStarts = append(r.recordedStarts, component)
	r.object, r.startup = domain.SubmittedObject{}, []domain.ComponentName{component}
	r.mu.Unlock()
	defer func() { _, _ = r.Stop(ctx) }()
	return run(ctx)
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
	r.object, r.startup = object, nil
	return r.current, nil
}

func (r *stubRecording) CurrentRecording() (usecase.CurrentRecording, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.current == "" {
		return usecase.CurrentRecording{}, false
	}
	return usecase.CurrentRecording{ID: r.current, Object: r.object, Startup: slices.Clone(r.startup)}, true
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

func (*stubRecording) SubmissionFailed(domain.TraceID, domain.SubmitFailure) {}

// StopTrace は、id の記録の途中なら終える。ctx が終わっていれば、終えずにそのエラーを返す。
func (r *stubRecording) StopTrace(ctx context.Context, id domain.TraceID) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.current != id {
		return domain.ErrNotFound
	}
	if !r.stuck {
		r.current = ""
	}
	return r.stopErr
}

// setStop は、StopTrace のふるまいを変える。
func (r *stubRecording) setStop(err error, stuck bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.stopErr, r.stuck = err, stuck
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

// startsRecorded は、RecordStart に渡ったコンポーネントを返す。
func (r *stubRecording) startsRecorded() []domain.ComponentName {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.recordedStarts)
}

func withRecording(r httpapi.Recording) func(*httpapi.Config) {
	return func(c *httpapi.Config) { c.Recording.Control = r }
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

// GetRecording は、記録の途中なら、送信したオブジェクトか、起動するコンポーネントを返す。
func TestGetRecordingReturnsWhatIsRecorded(t *testing.T) {
	web := domain.SubmittedObject{
		GVK:       domain.GroupVersionKind{Group: "apps", Version: "v1", Kind: "Deployment"},
		Namespace: "default", Name: "web", Operation: domain.OperationCreate,
	}
	get := func(t *testing.T, rec *stubRecording) *uiv1.GetRecordingResponse {
		t.Helper()
		res, err := newFixtureWith(t, nil, withRecording(rec)).traceClient().GetRecording(t.Context(), connect.NewRequest(&uiv1.GetRecordingRequest{}))
		if err != nil {
			t.Fatal(err)
		}
		return res.Msg
	}

	t.Run("submission", func(t *testing.T) {
		rec := &stubRecording{}
		if _, err := rec.Start(t.Context(), web); err != nil {
			t.Fatal(err)
		}
		got := get(t, rec)
		o := got.GetObject()
		if o.GetGvk().GetKind() != "Deployment" || o.GetNamespace() != "default" || o.GetName() != "web" || o.GetOperation() != tracev1.Operation_OPERATION_CREATE {
			t.Errorf("object = %v, want the created Deployment default/web", o)
		}
		if len(got.GetStartup()) != 0 {
			t.Errorf("startup = %q, want none", got.GetStartup())
		}
	})
	t.Run("without a submission", func(t *testing.T) {
		rec := &stubRecording{}
		if _, err := rec.Start(t.Context(), domain.SubmittedObject{}); err != nil {
			t.Fatal(err)
		}
		if got := get(t, rec); !got.GetRecording() || got.GetObject().GetName() != "" || len(got.GetStartup()) != 0 {
			t.Errorf("GetRecording = %v, want recording without an object and startup", got)
		}
	})
	t.Run("startup", func(t *testing.T) {
		rec := &stubRecording{}
		_ = rec.RecordStart(t.Context(), "etcd", func(context.Context) error {
			if got := get(t, rec); !slices.Equal(got.GetStartup(), []string{"etcd"}) || got.GetObject().GetName() != "" {
				t.Errorf("GetRecording = %v, want the startup of etcd without an object", got)
			}
			return nil
		})
	})
	t.Run("not recording", func(t *testing.T) {
		if got := get(t, &stubRecording{}); got.GetObject() != nil || len(got.GetStartup()) != 0 {
			t.Errorf("GetRecording = %v, want no object and startup", got)
		}
	})
}

// GetRecording は、最後に終わった記録と、終わった理由を返す。まだ終わった記録がなければ空にする。
func TestGetRecordingReturnsLastEnded(t *testing.T) {
	at := time.Date(2026, 12, 23, 9, 0, 0, 0, time.UTC)
	for reason, want := range map[usecase.StopReason]uiv1.RecordingEndReason{
		"":                       uiv1.RecordingEndReason_RECORDING_END_REASON_UNSPECIFIED,
		usecase.StopRequested:    uiv1.RecordingEndReason_RECORDING_END_REASON_REQUESTED,
		usecase.StopByStarter:    uiv1.RecordingEndReason_RECORDING_END_REASON_BY_STARTER,
		usecase.StopStartDone:    uiv1.RecordingEndReason_RECORDING_END_REASON_START_DONE,
		usecase.StopQuiet:        uiv1.RecordingEndReason_RECORDING_END_REASON_QUIET,
		usecase.StopMaxDuration:  uiv1.RecordingEndReason_RECORDING_END_REASON_MAX_DURATION,
		usecase.StopTargetsEnded: uiv1.RecordingEndReason_RECORDING_END_REASON_TARGETS_ENDED,
	} {
		rec := &stubRecording{last: usecase.EndedRecording{ID: "t1", Reason: reason, At: at, Err: errors.New("disk is full")}}
		res, err := newFixtureWith(t, nil, withRecording(rec)).traceClient().GetRecording(t.Context(), connect.NewRequest(&uiv1.GetRecordingRequest{}))
		if err != nil {
			t.Fatal(err)
		}
		last := res.Msg.GetLastEnded()
		if last.GetTraceId() != "t1" || last.GetReason() != want || !last.GetEndedAt().AsTime().Equal(at) || last.GetError() != "disk is full" {
			t.Errorf("%q: last ended = %v, want t1 with %s at %s and the error", reason, last, want, at)
		}
	}
	res, err := newFixtureWith(t, nil, withRecording(&stubRecording{})).traceClient().GetRecording(t.Context(), connect.NewRequest(&uiv1.GetRecordingRequest{}))
	if err != nil || res.Msg.GetLastEnded() != nil {
		t.Errorf("GetRecording = %v, %v, want no last recording", res, err)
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
// その記録に任せる。記録を始められなければ送らず、理由をエラーの詳細で返す。without_recording なら記録を始めずに送る
// （docs/decisions/0020-submit-when-recording-fails.md）。
func TestSubmitObjectStartsRecording(t *testing.T) {
	manifest := "apiVersion: apps/v1\nkind: Deployment\nmetadata:\n  name: web\n  namespace: default\n"
	web := domain.SubmittedObject{GVK: deployment, Namespace: "default", Name: "web", Operation: domain.OperationCreate}
	inAPIServer := func(err error) error {
		return fmt.Errorf("attach to kube-apiserver (pid 7): %w", domain.ComponentError{Component: "kube-apiserver", Err: err})
	}
	cases := []struct {
		name        string
		recording   bool
		startErr    error
		without     bool
		wantStarts  []domain.SubmittedObject
		wantFailure *uiv1.RecordingStartFailure // 空でなければ failed_precondition と、この理由（message は除く）を待つ
		wantSubmit  int
	}{
		{name: "not recording", wantStarts: []domain.SubmittedObject{web}, wantSubmit: 1},
		{name: "already recording", recording: true, wantStarts: []domain.SubmittedObject{{}}, wantSubmit: 1},
		{
			name: "no running components", startErr: fmt.Errorf("no running components: %w", domain.ErrNotReady),
			wantFailure: &uiv1.RecordingStartFailure{Reason: uiv1.RecordingFailureReason_RECORDING_FAILURE_REASON_OTHER},
		},
		{
			name: "tracefs missing", startErr: inAPIServer(fmt.Errorf("agent: ebpf: uprobe: no tracefs: %w", domain.ErrTracefsMissing)),
			wantFailure: &uiv1.RecordingStartFailure{Component: "kube-apiserver", Reason: uiv1.RecordingFailureReason_RECORDING_FAILURE_REASON_TRACEFS_MISSING},
		},
		{
			name: "permission denied", startErr: inAPIServer(fmt.Errorf("agent: ebpf: load: %w", domain.ErrTracingPermission)),
			wantFailure: &uiv1.RecordingStartFailure{Component: "kube-apiserver", Reason: uiv1.RecordingFailureReason_RECORDING_FAILURE_REASON_PERMISSION_DENIED},
		},
		{
			name: "agent unreachable", startErr: inAPIServer(fmt.Errorf("agent: dial tcp: connection refused: %w", domain.ErrAgentUnreachable)),
			wantFailure: &uiv1.RecordingStartFailure{Component: "kube-apiserver", Reason: uiv1.RecordingFailureReason_RECORDING_FAILURE_REASON_AGENT_UNREACHABLE},
		},
		{
			name: "other error in a component", startErr: inAPIServer(errors.New("agent: ebpf: read the debug information")),
			wantFailure: &uiv1.RecordingStartFailure{Component: "kube-apiserver", Reason: uiv1.RecordingFailureReason_RECORDING_FAILURE_REASON_OTHER},
		},
		{name: "without recording", without: true, wantSubmit: 1},
		{name: "without recording when it cannot start", without: true, startErr: domain.ErrNotReady, wantSubmit: 1},
		{name: "without recording while recording", recording: true, without: true, wantStarts: []domain.SubmittedObject{{}}, wantSubmit: 1},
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
			_, err := f.objectClient().SubmitObject(t.Context(), connect.NewRequest(&uiv1.SubmitObjectRequest{Operation: "create", Manifest: manifest, WithoutRecording: c.without}))
			if c.wantFailure != nil {
				checkRecordingStartFailure(t, err, c.wantFailure, c.startErr)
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

// checkRecordingStartFailure は、err が failed_precondition で、エラーの詳細に want の理由を1つ持ち、その message に
// 記録を始めたときのエラー startErr の文を含むことを確かめる。
func checkRecordingStartFailure(t *testing.T, err error, want *uiv1.RecordingStartFailure, startErr error) {
	t.Helper()
	var ce *connect.Error
	if !errors.As(err, &ce) || ce.Code() != connect.CodeFailedPrecondition {
		t.Fatalf("SubmitObject = %v, want failed_precondition", err)
	}
	var got []*uiv1.RecordingStartFailure
	for _, d := range ce.Details() {
		v, derr := d.Value()
		if derr != nil {
			t.Fatalf("detail %s: %v", d.Type(), derr)
		}
		if f, ok := v.(*uiv1.RecordingStartFailure); ok {
			got = append(got, f)
		}
	}
	if len(got) != 1 {
		t.Fatalf("details = %v, want one RecordingStartFailure", ce.Details())
	}
	if got[0].GetComponent() != want.GetComponent() || got[0].GetReason() != want.GetReason() {
		t.Errorf("failure = %v, want component %q, reason %v", got[0], want.GetComponent(), want.GetReason())
	}
	if !strings.Contains(got[0].GetMessage(), startErr.Error()) {
		t.Errorf("message = %q, want it to contain %q", got[0].GetMessage(), startErr.Error())
	}
}

// 送信が取り消されたときは、記録の失敗ではないので、理由を付けずに canceled を返す。
func TestSubmitObjectCanceledWhileStartingRecording(t *testing.T) {
	rec := &stubRecording{startErr: context.Canceled}
	f := newFixtureWith(t, nil, withRecording(rec))
	f.addKinds()
	_, err := f.objectClient().SubmitObject(t.Context(), connect.NewRequest(&uiv1.SubmitObjectRequest{Operation: "create", Manifest: "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: a\n"}))
	var ce *connect.Error
	if !errors.As(err, &ce) || ce.Code() == connect.CodeFailedPrecondition || len(ce.Details()) != 0 {
		t.Errorf("SubmitObject = %v, want an error other than failed_precondition, without details", err)
	}
	if got := len(f.submitter.Submissions()); got != 0 {
		t.Errorf("submissions = %d, want 0", got)
	}
}

// GetTrace は、デフォルトで送信したデータに関係しない処理のステップと、それを指す関連付けとまとまりを除く。
// include_unrelated で含める（TestGetTraceReturnsStepsLinksMergesAndRepetitions）。
func TestGetTraceHidesUnrelatedByDefault(t *testing.T) {
	f := newFixture(t)
	at := func(s int) time.Time { return traceStart.Add(time.Duration(s) * time.Second) }
	wq := domain.CorrelationKey{Kind: "workqueue-key", Value: "default/web"}
	other := domain.CorrelationKey{Kind: "workqueue-key", Value: "default/other"}
	syncStep := func(id domain.StepID, s int, k domain.CorrelationKey) domain.Step {
		return domain.Step{ID: id, Probe: "sync", Component: "kube-controller-manager", Function: "syncDeployment", Time: at(s), Keys: []domain.CorrelationKey{k}}
	}
	steps := []domain.Step{syncStep("s1", 1, wq), syncStep("s2", 2, other), syncStep("s3", 3, other), syncStep("s4", 4, wq), {ID: "s5", Component: "etcd", Function: "put", Time: at(5)}}
	result := &domain.TraceResult{
		Links:        []domain.Link{{From: "s2", To: "s3", Rule: "workqueue"}},
		Merges:       []domain.MergeGroup{{Steps: []domain.StepID{"s1", "s4"}, Key: wq}, {Steps: []domain.StepID{"s2", "s3"}, Key: other}},
		Uncorrelated: []domain.StepID{"s5"},
		Unrelated:    []domain.StepID{"s2", "s3"},
		Captures: []domain.CaptureMark{
			{Capture: "cap-1", Component: "kube-controller-manager", Function: "syncDeployment", At: at(1), Step: "s1"},
			{Capture: "cap-2", Component: "kube-controller-manager", Function: "syncDeployment", At: at(2), Step: "s2"},
		},
		CaptureSkips: []domain.CaptureSkipMark{{Component: "kube-controller-manager", Function: "syncDeployment", At: at(3), Reason: domain.CaptureBusy, Step: "s3"}},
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
	// コピーのマークは残し、除いたステップとの結びつきだけを空にする。
	var captureSteps []string
	for _, c := range r.GetCaptures() {
		captureSteps = append(captureSteps, c.GetCapture()+"="+c.GetStep())
	}
	if !slices.Equal(captureSteps, []string{"cap-1=s1", "cap-2="}) {
		t.Errorf("captures = %v, want [cap-1=s1 cap-2=]", captureSteps)
	}
	if skips := r.GetCaptureSkips(); len(skips) != 1 || skips[0].GetStep() != "" || skips[0].GetReason() != "busy" {
		t.Errorf("capture skips = %v, want one busy skip without its hidden step", skips)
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
	if stored.Result.Captures[1].Step != "s2" || stored.Result.CaptureSkips[0].Step != "s3" {
		t.Errorf("stored capture marks changed: %+v %+v", stored.Result.Captures, stored.Result.CaptureSkips)
	}
}

// recordableOps は、起動を最初から記録できる操作。call は record を添えて要求を送り、began は、裏で操作が
// timeout のうちに始まったかを返す。
// component は、記録の操作に渡るはずのコンポーネント（空ならクラスタのすべて）。
var recordableOps = []struct {
	name      string
	component domain.ComponentName
	call      func(ctx context.Context, f *fixture, record bool) error
	began     func(f *fixture, timeout time.Duration) bool
}{
	{
		name: "start the cluster",
		call: func(ctx context.Context, f *fixture, record bool) error {
			_, err := f.clusterClient().StartCluster(ctx, connect.NewRequest(&uiv1.StartClusterRequest{Record: record}))
			return err
		},
		began: func(f *fixture, timeout time.Duration) bool { return received(f.cluster.started, timeout) },
	},
	{
		name:      "rebuild a component",
		component: "kube-scheduler",
		call: func(ctx context.Context, f *fixture, record bool) error {
			_, err := f.clusterClient().RebuildComponent(ctx, connect.NewRequest(&uiv1.RebuildComponentRequest{Component: "kube-scheduler", Record: record}))
			return err
		},
		began: func(f *fixture, timeout time.Duration) bool { return received(f.cluster.rebuilt, timeout) },
	},
}

// received は、timeout のうちに ch に値が届いたかを返す。
func received[T any](ch <-chan T, timeout time.Duration) bool {
	select {
	case <-ch:
		return true
	case <-time.After(timeout):
		return false
	}
}

// 起動を最初から記録する要求は、記録の操作の中で起動する。記録しない要求では、記録の操作を呼ばない。
func TestRecordsTheStart(t *testing.T) {
	for _, op := range recordableOps {
		for _, record := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, record=%v", op.name, record), func(t *testing.T) {
				rec := &stubRecording{}
				f := newFixtureWith(t, nil, withRecording(rec))
				f.built("kube-scheduler")
				if err := op.call(t.Context(), f, record); err != nil {
					t.Fatal(err)
				}
				if !op.began(f, 5*time.Second) {
					t.Fatal("the operation did not begin")
				}
				if _, ok := rec.Current(); ok != record {
					t.Errorf("recording during the operation = %v, want %v", ok, record)
				}
				var want []domain.ComponentName
				if record {
					want = []domain.ComponentName{op.component}
				}
				if got := rec.startsRecorded(); !slices.Equal(got, want) {
					t.Errorf("recorded starts = %q, want %q", got, want)
				}
			})
		}
	}
}

// 記録できない要求は、起動せずに断る。
func TestRefusesToRecordTheStart(t *testing.T) {
	cases := []struct {
		name string
		opts []func(*httpapi.Config)
		want connect.Code
	}{
		{name: "no recording", want: connect.CodeFailedPrecondition},
		{name: "another trace is being recorded", opts: []func(*httpapi.Config){withRecording(&stubRecording{current: "t9"})}, want: connect.CodeAlreadyExists},
	}
	for _, op := range recordableOps {
		for _, c := range cases {
			t.Run(op.name+", "+c.name, func(t *testing.T) {
				f := newFixtureWith(t, nil, c.opts...)
				f.built("kube-scheduler")
				if err := op.call(t.Context(), f, true); connect.CodeOf(err) != c.want {
					t.Errorf("err = %v, want %v", err, c.want)
				}
				if op.began(f, 50*time.Millisecond) {
					t.Error("the operation began")
				}
			})
		}
	}
}
