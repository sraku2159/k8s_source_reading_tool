package httpapi_test

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/httpapi"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/kubeclient/kubeclienttest"
	kubesubmitter "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/objectsubmitter/kubernetes"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	uiv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1"
)

// submitterFunc は、関数1つで作る port.ObjectSubmitter。
type submitterFunc func(ctx context.Context, obj domain.Object) error

func (f submitterFunc) Submit(ctx context.Context, obj domain.Object, _ domain.Operation) (domain.SubmitResult, error) {
	return domain.SubmitResult{}, f(ctx, obj)
}

// rejecting は、名前が name のオブジェクトだけを err で断る送信先。
func rejecting(name string, err error) submitterFunc {
	return func(_ context.Context, obj domain.Object) error {
		if obj.Name == name {
			return err
		}
		return nil
	}
}

// submitConfigMap は、名前が name の ConfigMap を、ゴール goal を添えて（空ならなしで）作成で送る。
func submitConfigMap(ctx context.Context, f *fixture, name string, goal domain.GoalID) error {
	_, err := f.objectClient().SubmitObject(ctx, connect.NewRequest(&uiv1.SubmitObjectRequest{
		Operation: "create", Manifest: fmt.Sprintf("apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: %s\n", name), GoalId: string(goal),
	}))
	return err
}

func withNamespaces(n httpapi.NamespaceResolver) func(*httpapi.Config) {
	return func(c *httpapi.Config) { c.Objects.Namespaces = n }
}

// startedNames は、始めた記録の起点のオブジェクトの名前を、始めた順に返す。送信を待たずに始めた記録は空文字。
func startedNames(rec *stubRecording) []string {
	var names []string
	for _, o := range rec.started() {
		names = append(names, o.Name)
	}
	return names
}

// failedRecording は、エラー err が運ぶ、その送信のために始めた記録の ID と、どうなったかを「t1 ended」の形で返す。
// 始めた記録がなければ空。
func failedRecording(err error) string {
	var ce *connect.Error
	if !errors.As(err, &ce) {
		return ""
	}
	return strings.TrimSpace(ce.Meta().Get("Kaidoku-Failed-Recording") + " " + ce.Meta().Get("Kaidoku-Failed-Recording-State"))
}

// refused は、送信先が、作っていないことが確かだと示すエラー。
type refused struct{ error }

func (refused) Rejected() bool { return true }

// 送信を確かに断られたら、その送信のために始めた記録を終える。次の送信は、そのオブジェクトを起点にした記録に入る（Issue #944）。
func TestSubmitObjectEndsRecordingOfFailedSubmission(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		want connect.Code
	}{
		{"already exists", fmt.Errorf("a: %w", domain.ErrAlreadyExists), connect.CodeAlreadyExists},
		{"rejected by the submitter", fmt.Errorf("create a: %w", refused{errors.New("forbidden")}), connect.CodeInternal},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := &stubRecording{}
			f := newFixtureWith(t, rejecting("a", tc.err), withRecording(rec))
			err := submitConfigMap(t.Context(), f, "a", "")
			if connect.CodeOf(err) != tc.want {
				t.Fatalf("submit a = %v, want %v", err, tc.want)
			}
			if got := failedRecording(err); got != "t1 ended" {
				t.Errorf("recording = %q, want t1 ended", got)
			}
			if id, ok := rec.Current(); ok {
				t.Errorf("trace %s is still being recorded after the submission failed", id)
			}
			if err := submitConfigMap(t.Context(), f, "b", ""); err != nil {
				t.Fatal(err)
			}
			if got, want := startedNames(rec), []string{"a", "b"}; !slices.Equal(got, want) {
				t.Errorf("recordings started for %q, want %q", got, want)
			}
		})
	}
}

// 送信の前から動いていた記録は、送信に失敗しても止めない。
func TestSubmitObjectKeepsRecordingStartedBefore(t *testing.T) {
	rec := &stubRecording{}
	f := newFixtureWith(t, rejecting("a", domain.ErrAlreadyExists), withRecording(rec))
	if _, err := f.traceClient().StartRecording(t.Context(), connect.NewRequest(&uiv1.StartRecordingRequest{})); err != nil {
		t.Fatal(err)
	}
	err := submitConfigMap(t.Context(), f, "a", "")
	if connect.CodeOf(err) != connect.CodeAlreadyExists || failedRecording(err) != "" {
		t.Errorf("submit a = %v (recording %q), want already_exists without ending a recording", err, failedRecording(err))
	}
	if id, ok := rec.Current(); !ok || id != "t1" {
		t.Errorf("current = (%s, %v), want t1 still being recorded", id, ok)
	}
}

// 送っているあいだに本人が記録を止めて別の記録を始めたら、送信に失敗しても、別の記録は止めない。
func TestSubmitObjectKeepsRecordingStartedDuringSubmission(t *testing.T) {
	rec := &stubRecording{}
	f := newFixtureWith(t, submitterFunc(func(ctx context.Context, _ domain.Object) error {
		if _, err := rec.Stop(ctx); err != nil {
			return err
		}
		if _, err := rec.Start(ctx, domain.SubmittedObject{}); err != nil {
			return err
		}
		return domain.ErrAlreadyExists
	}), withRecording(rec))
	if err := submitConfigMap(t.Context(), f, "a", ""); connect.CodeOf(err) != connect.CodeAlreadyExists {
		t.Fatalf("submit a = %v, want already_exists", err)
	}
	if id, ok := rec.Current(); !ok || id != "t2" {
		t.Errorf("current = (%s, %v), want t2 still being recorded", id, ok)
	}
}

// 作られたかどうかが分からない失敗では、始めた記録を続ける（ブレークポイントで長く止めたときなど、続きの処理を記録に
// 入れるため）。次の送信は、続けていた記録を終えてから、そのオブジェクトを起点にした記録に入る。
func TestSubmitObjectContinuesRecordingWhenTheOutcomeIsUnknown(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		want connect.Code
	}{
		{"timeout", fmt.Errorf("create a: %w", context.DeadlineExceeded), connect.CodeDeadlineExceeded},
		{"other error", errors.New("connection reset by peer"), connect.CodeInternal},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := &stubRecording{}
			f := newFixtureWith(t, rejecting("a", tc.err), withRecording(rec))
			err := submitConfigMap(t.Context(), f, "a", "")
			if connect.CodeOf(err) != tc.want || failedRecording(err) != "t1 continuing" {
				t.Errorf("submit a = %v (recording %q), want %v with t1 continuing", err, failedRecording(err), tc.want)
			}
			if id, ok := rec.Current(); !ok || id != "t1" {
				t.Errorf("current = (%s, %v), want t1 still being recorded", id, ok)
			}
			if err := submitConfigMap(t.Context(), f, "b", ""); err != nil {
				t.Fatal(err)
			}
			if got, want := startedNames(rec), []string{"a", "b"}; !slices.Equal(got, want) {
				t.Errorf("recordings started for %q, want %q", got, want)
			}
		})
	}
}

// 続けていた記録が終わったあとに本人が始めた記録は、次の送信でも止めない。
func TestSubmitObjectKeepsRecordingStartedAfterAnUnknownOutcome(t *testing.T) {
	rec := &stubRecording{}
	f := newFixtureWith(t, rejecting("a", context.DeadlineExceeded), withRecording(rec))
	if err := submitConfigMap(t.Context(), f, "a", ""); connect.CodeOf(err) != connect.CodeDeadlineExceeded {
		t.Fatalf("submit a = %v, want deadline_exceeded", err)
	}
	if _, err := rec.Stop(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := rec.Start(t.Context(), domain.SubmittedObject{}); err != nil {
		t.Fatal(err)
	}
	if err := submitConfigMap(t.Context(), f, "b", ""); err != nil {
		t.Fatal(err)
	}
	if id, ok := rec.Current(); !ok || id != "t2" {
		t.Errorf("current = (%s, %v), want t2 still being recorded", id, ok)
	}
}

// 送信が途中で取り消されたら（画面を閉じたなど）、作られたかどうかが分からないので記録を続ける。次の送信は、取り消した送信の
// 記録に入らない。
func TestSubmitObjectContinuesRecordingOfCanceledSubmission(t *testing.T) {
	rec := &stubRecording{}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	f := newFixtureWith(t, submitterFunc(func(ctx context.Context, obj domain.Object) error {
		if obj.Name != "a" {
			return nil
		}
		cancel()
		<-ctx.Done()
		return ctx.Err()
	}), withRecording(rec))
	if err := submitConfigMap(ctx, f, "a", ""); connect.CodeOf(err) != connect.CodeCanceled {
		t.Fatalf("submit a = %v, want canceled", err)
	}
	if err := submitConfigMap(t.Context(), f, "b", ""); err != nil {
		t.Fatal(err)
	}
	if got, want := startedNames(rec), []string{"a", "b"}; !slices.Equal(got, want) {
		t.Errorf("recordings started for %q, want %q", got, want)
	}
}

// 記録を終えられなければ、送信のエラーの種類を変えずに、終えられなかったことを文に足す。まだ終わっていなければ、次の送信は、
// 失敗した送信の記録に入れずに断る。終われば、次の送信は自分の記録に入る。
func TestSubmitObjectWhenEndingTheRecordingFails(t *testing.T) {
	rec := &stubRecording{}
	f := newFixtureWith(t, rejecting("a", domain.ErrAlreadyExists), withRecording(rec))
	rec.setStop(errors.New("took too long"), true)
	err := submitConfigMap(t.Context(), f, "a", "")
	if connect.CodeOf(err) != connect.CodeAlreadyExists || !strings.Contains(fmt.Sprint(err), "took too long") || failedRecording(err) != "t1 ending" {
		t.Errorf("submit a = %v (recording %q), want already_exists that says why t1 has not ended", err, failedRecording(err))
	}
	if err := submitConfigMap(t.Context(), f, "b", ""); connect.CodeOf(err) != connect.CodeAborted || !strings.Contains(fmt.Sprint(err), "t1") {
		t.Errorf("submit b while t1 is ending = %v, want aborted that names t1", err)
	}
	rec.setStop(nil, false)
	if err := submitConfigMap(t.Context(), f, "b", ""); err != nil {
		t.Fatal(err)
	}
	if got, want := startedNames(rec), []string{"a", "b"}; !slices.Equal(got, want) {
		t.Errorf("recordings started for %q, want %q", got, want)
	}
}

// 記録は終わったがトレースを保存できなかったときも、その理由を文に足す。次の送信は自分の記録に入る。
func TestSubmitObjectWhenTheEndedTraceIsNotSaved(t *testing.T) {
	rec := &stubRecording{}
	f := newFixtureWith(t, rejecting("a", domain.ErrAlreadyExists), withRecording(rec))
	rec.setStop(errors.New("disk is full"), false)
	err := submitConfigMap(t.Context(), f, "a", "")
	if connect.CodeOf(err) != connect.CodeAlreadyExists || !strings.Contains(fmt.Sprint(err), "disk is full") || failedRecording(err) != "t1 incomplete" {
		t.Errorf("submit a = %v (recording %q), want already_exists that says why t1 was not saved", err, failedRecording(err))
	}
	if err := submitConfigMap(t.Context(), f, "b", ""); err != nil {
		t.Fatal(err)
	}
	if got, want := startedNames(rec), []string{"a", "b"}; !slices.Equal(got, want) {
		t.Errorf("recordings started for %q, want %q", got, want)
	}
}

// 送信は1つずつ進める。先の送信が失敗したら、待っていた送信は自分の記録に入る。
func TestSubmitObjectTakesTurns(t *testing.T) {
	rec := &stubRecording{}
	sending, release := make(chan struct{}), make(chan struct{})
	f := newFixtureWith(t, submitterFunc(func(_ context.Context, obj domain.Object) error {
		if obj.Name != "a" {
			return nil
		}
		close(sending)
		<-release
		return domain.ErrAlreadyExists
	}), withRecording(rec))
	submit := func(name string) <-chan error {
		done := make(chan error, 1)
		go func() { done <- submitConfigMap(t.Context(), f, name, "") }()
		return done
	}
	a := submit("a")
	<-sending
	b := submit("b")
	select {
	case err := <-b:
		t.Fatalf("submit b while a is being sent = %v, want it to wait", err)
	case <-time.After(50 * time.Millisecond):
	}
	close(release)
	if err := <-a; connect.CodeOf(err) != connect.CodeAlreadyExists {
		t.Errorf("submit a = %v, want already_exists", err)
	}
	if err := <-b; err != nil {
		t.Errorf("submit b = %v", err)
	}
	if got, want := startedNames(rec), []string{"a", "b"}; !slices.Equal(got, want) {
		t.Errorf("recordings started for %q, want %q", got, want)
	}
}

// 失敗した送信のトレースも、ゴールに残す（断られるまでの処理を読めるように）。
func TestSubmitObjectKeepsTraceOfFailedSubmissionInGoal(t *testing.T) {
	rec := &stubRecording{}
	f, goals, id := newGoalWithFixture(t, rec)
	if err := submitConfigMap(t.Context(), f, "a", id); err != nil {
		t.Fatal(err)
	}
	if _, err := rec.Stop(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := submitConfigMap(t.Context(), f, "a", id); connect.CodeOf(err) != connect.CodeAlreadyExists {
		t.Fatalf("submit a twice = %v, want already_exists", err)
	}
	if got, want := goalTraces(t, goals, id), []domain.TraceID{"t1", "t2"}; !slices.Equal(got, want) {
		t.Errorf("traces = %v, want %v", got, want)
	}
}

// goalsRefusingTraces は、トレースを足すのを断るゴールの操作。
type goalsRefusingTraces struct{ httpapi.Goals }

func (goalsRefusingTraces) AddTrace(context.Context, domain.GoalID, domain.TraceID) error {
	return errors.New("disk is full")
}

// 送信の前にトレースをゴールに足せなければ、送らずに、始めた記録を終える。
func TestSubmitObjectEndsRecordingWhenTheGoalRefusesTheTrace(t *testing.T) {
	rec := &stubRecording{}
	_, goals, id := newGoalWithFixture(t, rec)
	f := newFixtureWith(t, nil, withRecording(rec), func(c *httpapi.Config) { c.Goals.Store = goalsRefusingTraces{goals} })
	err := submitConfigMap(t.Context(), f, "a", id)
	if err == nil || failedRecording(err) != "t1 ended" {
		t.Errorf("submit a = %v (recording %q), want an error that ends t1", err, failedRecording(err))
	}
	if _, ok := rec.Current(); ok || len(f.submitter.Submissions()) != 0 {
		t.Error("the recording goes on or the object was submitted")
	}
}

// 記録の起点と応答の namespace は、送信した先と同じになる。省いたら default、namespace のない種類なら、マニフェストに
// 書いてあっても空（Issue #948）。
func TestSubmitObjectRecordsTheNamespaceItSubmitsTo(t *testing.T) {
	for _, tc := range []struct{ name, manifest, want string }{
		{"omitted", "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: a\n", "default"},
		{"written", "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: a\n  namespace: demo\n", "demo"},
		{"cluster scoped", "apiVersion: example.com/v1alpha1\nkind: Widget\nmetadata:\n  name: a\n", ""},
		{"cluster scoped with a namespace", "apiVersion: example.com/v1alpha1\nkind: Widget\nmetadata:\n  name: a\n  namespace: demo\n", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			api := kubeclienttest.NewFakeAPIServer(t)
			submitter, err := kubesubmitter.NewSubmitter(kubesubmitter.Config{Kubeconfig: api.Kubeconfig(t)})
			if err != nil {
				t.Fatal(err)
			}
			rec := &stubRecording{}
			f := newFixtureWith(t, submitter, withRecording(rec), withNamespaces(submitter))
			res, err := f.objectClient().SubmitObject(t.Context(), connect.NewRequest(&uiv1.SubmitObjectRequest{Operation: "create", Manifest: tc.manifest}))
			if err != nil {
				t.Fatal(err)
			}
			if got := rec.started(); len(got) != 1 || got[0].Namespace != tc.want {
				t.Errorf("origin of the recording = %+v, want namespace %q", got, tc.want)
			}
			if got := res.Msg.GetNamespace(); got != tc.want {
				t.Errorf("namespace of the response = %q, want %q", got, tc.want)
			}
		})
	}
}

// クラスタが動いていないので namespace を決められなければ、記録も送信もせず、クラスタの準備ができていないと返す。
func TestSubmitObjectWithoutACluster(t *testing.T) {
	submitter, err := kubesubmitter.NewSubmitter(kubesubmitter.Config{Kubeconfig: filepath.Join(t.TempDir(), "missing")})
	if err != nil {
		t.Fatal(err)
	}
	rec := &stubRecording{}
	f := newFixtureWith(t, submitter, withRecording(rec), withNamespaces(submitter))
	if err := submitConfigMap(t.Context(), f, "a", ""); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("submit without a cluster = %v, want failed_precondition", err)
	}
	if got := rec.started(); len(got) != 0 {
		t.Errorf("recordings started = %+v, want none", got)
	}
}
