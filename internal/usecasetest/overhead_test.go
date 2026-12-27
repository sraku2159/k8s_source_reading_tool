package usecasetest_test

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	submitterfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/objectsubmitter/fake"
	watcherfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/objectwatcher/fake"
	tracerfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

// overheadClock は、送信を始めた時刻と変更を受け取った時刻を決める手で進める時計。
type overheadClock struct {
	mu  sync.Mutex
	cur time.Time
}

func (c *overheadClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cur
}

func (c *overheadClock) set(t time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.cur = t
}

// clusterChange は、送信のあとに起きる変更の1つ。after は送信を始めてからの時間。
type clusterChange struct {
	after time.Duration
	obj   func(uid string) domain.ObjectRef
}

// scriptKey は、フェイクのクラスタが変更を流す送信（操作と名前）。
type scriptKey struct {
	op   domain.Operation
	name string
}

func created(name string) scriptKey { return scriptKey{domain.OperationCreate, name} }
func deleted(name string) scriptKey { return scriptKey{domain.OperationDelete, name} }

// scriptedCluster は、送信を受けると、操作と名前ごとに決めた変更を時計を進めながら流すフェイクのクラスタ。
type scriptedCluster struct {
	*submitterfake.Submitter
	watcher *watcherfake.Watcher
	clock   *overheadClock
	scripts map[scriptKey][]clusterChange
}

func (s scriptedCluster) Submit(ctx context.Context, obj domain.Object, op domain.Operation) (domain.SubmitResult, error) {
	start := s.clock.now()
	res, err := s.Submitter.Submit(ctx, obj, op)
	if err != nil {
		return res, err
	}
	for _, c := range s.scripts[scriptKey{op, obj.Name}] {
		s.clock.set(start.Add(c.after))
		s.watcher.Change(c.obj(res.UID))
	}
	return res, nil
}

var overheadStart = time.Date(2026, 12, 13, 22, 0, 0, 0, time.UTC)

// deploymentChanges は、Deployment の name を作ったときの変更（Deployment、ReplicaSet、Pod の作成と binding）を、
// 最後の変更が送信から last 後になるように返す。Pod は所有者の ReplicaSet より先に届く。
func deploymentChanges(name string, last time.Duration) []clusterChange {
	rs := name + "-5d8f7"
	ref := func(n, uid, owner string) func(string) domain.ObjectRef {
		return func(string) domain.ObjectRef {
			return domain.ObjectRef{Namespace: "default", Name: n, UID: uid, OwnerUID: owner}
		}
	}
	return []clusterChange{
		{1 * time.Millisecond, func(uid string) domain.ObjectRef { return domain.ObjectRef{Namespace: "default", Name: name, UID: uid} }},
		{2 * time.Millisecond, ref("pod-a", "pod-uid-"+name, "rs-uid-"+name)},
		{3 * time.Millisecond, ref(rs, "rs-uid-"+name, "")},
		{last, ref("pod-a", "pod-uid-"+name, "rs-uid-"+name)},
	}
}

func objectNamed(name string) domain.Object {
	return domain.Object{
		GVK:       domain.GroupVersionKind{Group: "apps", Version: "v1", Kind: "Deployment"},
		Namespace: "default",
		Name:      name,
		Manifest:  []byte("kind: Deployment\nmetadata:\n  name: " + name + "\n"),
	}
}

type overheadSetup struct {
	meter   *usecase.OverheadMeter
	cluster scriptedCluster
	tracing tracingSetup
}

func newOverheadMeter(t *testing.T, scripts map[scriptKey][]clusterChange) overheadSetup {
	t.Helper()
	return newOverheadMeterWithLimits(t, scripts, time.Hour, time.Hour)
}

// newOverheadMeterWithLimits は、記録（Tracing）の静かな時間と上限の時間を決めた overheadSetup を返す。
func newOverheadMeterWithLimits(t *testing.T, scripts map[scriptKey][]clusterChange, quiet, maxDuration time.Duration) overheadSetup {
	t.Helper()
	clock := &overheadClock{cur: overheadStart}
	w := watcherfake.New(clock.now)
	cluster := scriptedCluster{Submitter: submitterfake.New(), watcher: w, clock: clock, scripts: scripts}
	fake := tracerfake.New(kcmProcess)
	tr := newTracing(t, fake, fake, quiet, maxDuration)
	m, err := usecase.NewOverheadMeter(usecase.OverheadConfig{
		Submitter: cluster, Watcher: w, Recording: tr.tracing,
		Settle: 20 * time.Millisecond, Limit: 300 * time.Millisecond, Now: clock.now,
	})
	if err != nil {
		t.Fatal(err)
	}
	return overheadSetup{meter: m, cluster: cluster, tracing: tr}
}

// deploymentDeletion は、Deployment の name を消したときの変更（Deployment と Pod の削除）を返す。
func deploymentDeletion(name string) []clusterChange {
	return []clusterChange{
		{1 * time.Millisecond, func(string) domain.ObjectRef { return domain.ObjectRef{Namespace: "default", Name: name} }},
		{2 * time.Millisecond, func(string) domain.ObjectRef {
			return domain.ObjectRef{Namespace: "default", Name: "pod-a", UID: "pod-uid-" + name, OwnerUID: "rs-uid-" + name}
		}},
	}
}

// meterScripts は、組ごとの「追跡なし、追跡あり」の落ち着くまでの時間から、各組の作成と、消すオブジェクトの
// 削除の変更を作る。
func meterScripts(name string, durations ...[2]time.Duration) map[scriptKey][]clusterChange {
	scripts := map[scriptKey][]clusterChange{}
	for i, d := range durations {
		u, tr := usecase.UntracedName(i+1, name), usecase.TracedName(i+1, name)
		scripts[created(u)] = deploymentChanges(u, d[0])
		scripts[deleted(u)] = deploymentDeletion(u)
		scripts[created(tr)] = deploymentChanges(tr, d[1])
		if i > 0 {
			scripts[deleted(tr)] = deploymentDeletion(tr)
		}
	}
	return scripts
}

func request(name string, runs int) usecase.OverheadRequest {
	return usecase.OverheadRequest{
		Name: name, Runs: runs,
		Object: func(n string) (domain.Object, error) { return objectNamed(n), nil },
	}
}

func submitted(c scriptedCluster) []scriptKey {
	var got []scriptKey
	for _, sub := range c.Submissions() {
		got = append(got, scriptKey{sub.Operation, sub.Object.Name})
	}
	return got
}

// TestOverheadMeterRecordsEachRun は、追跡なしの回をまとめて測ってから追跡ありの回を記録し、i 組目どうしを組に
// した負荷がトレースに入ることを確かめる。時間は送信から関係するオブジェクトの最後の変更までで、関係しない
// オブジェクトの変更は数えず、所有者より先に届いた Pod は数える。見出しのオブジェクトだけを残して消す。
func TestOverheadMeterRecordsEachRun(t *testing.T) {
	ctx := testContext(t)
	ms := time.Millisecond
	scripts := meterScripts("web", [2]time.Duration{10 * ms, 14 * ms}, [2]time.Duration{11 * ms, 20 * ms}, [2]time.Duration{12 * ms, 13 * ms})
	unrelated := clusterChange{40 * ms, func(string) domain.ObjectRef {
		return domain.ObjectRef{Namespace: "default", Name: "other", UID: "other-uid"}
	}}
	scripts[created("untraced-1-web")] = append(scripts[created("untraced-1-web")], unrelated)
	scripts[created("web")] = append(scripts[created("web")], unrelated)
	s := newOverheadMeter(t, scripts)

	trace, err := s.meter.Measure(ctx, request("web", 3))
	if err != nil {
		t.Fatal(err)
	}
	if trace.Header.Object.Name != "web" || trace.Header.Object.Operation != domain.OperationCreate {
		t.Errorf("trace is for %+v, want the create of web", trace.Header.Object)
	}
	want := domain.NewOverhead([]domain.OverheadRun{
		{WithTracing: 14 * ms, WithoutTracing: 10 * ms},
		{WithTracing: 20 * ms, WithoutTracing: 11 * ms},
		{WithTracing: 13 * ms, WithoutTracing: 12 * ms},
	})
	if trace.Result == nil || trace.Result.Overhead == nil || !reflect.DeepEqual(*trace.Result.Overhead, want) {
		t.Fatalf("overhead = %+v, want %+v", trace.Result, want)
	}
	stored, err := s.tracing.store.Get(ctx, trace.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.Result == nil || stored.Result.Overhead == nil || !reflect.DeepEqual(*stored.Result.Overhead, want) {
		t.Errorf("stored overhead = %+v, want %+v", stored.Result, want)
	}
	wantSubmitted := []scriptKey{
		created("untraced-1-web"), deleted("untraced-1-web"),
		created("untraced-2-web"), deleted("untraced-2-web"),
		created("untraced-3-web"), deleted("untraced-3-web"),
		created("web"),
		created("traced-2-web"), deleted("traced-2-web"),
		created("traced-3-web"), deleted("traced-3-web"),
	}
	if got := submitted(s.cluster); !slices.Equal(got, wantSubmitted) {
		t.Errorf("submitted %v, want %v", got, wantSubmitted)
	}
	if _, ok := s.tracing.tracing.Current(); ok {
		t.Error("recording is still running after Measure")
	}
	for deadline := time.Now().Add(5 * time.Second); s.cluster.watcher.Watching() != 0; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("watches did not end after Measure")
		}
	}
}

// TestOverheadMeterOutlastsRecordingLimits は、測定が記録の上限の時間と静かな時間より長くかかっても、途中で記録が終わらずに最後まで測って残すことを確かめる（#396 の
// 通しの測定で、デフォルトの15組が上限の2分で切れた）。追跡ありの3組は、落ち着くのを待つだけで記録の上限の何倍もかかる。
func TestOverheadMeterOutlastsRecordingLimits(t *testing.T) {
	ctx := testContext(t)
	ms := time.Millisecond
	const limit = 30 * time.Millisecond
	s := newOverheadMeterWithLimits(t, meterScripts("web", [2]time.Duration{10 * ms, 14 * ms}, [2]time.Duration{11 * ms, 20 * ms}, [2]time.Duration{12 * ms, 13 * ms}), limit, limit)

	start := time.Now()
	trace, err := s.meter.Measure(ctx, request("web", 3))
	if err != nil {
		t.Fatal(err)
	}
	if took := time.Since(start); took < 3*limit {
		t.Fatalf("measure took %s, want it to outlast the recording limit %s several times", took, limit)
	}
	if trace.Result == nil || trace.Result.Overhead == nil || len(trace.Result.Overhead.Runs) != 3 {
		t.Fatalf("result = %+v, want the overhead of 3 runs", trace.Result)
	}
	if r := s.tracing.waitStopped(t); r.Reason != usecase.StopRequested || r.ID != trace.ID {
		t.Errorf("recording stopped by %q (%s), want requested by the measurement (%s)", r.Reason, r.ID, trace.ID)
	}
}

// TestOverheadMeterDefaultRuns は、組の数を決めなければ DefaultOverheadRuns 組を測ることを確かめる。
func TestOverheadMeterDefaultRuns(t *testing.T) {
	durations := make([][2]time.Duration, usecase.DefaultOverheadRuns)
	for i := range durations {
		durations[i] = [2]time.Duration{10 * time.Millisecond, 12 * time.Millisecond}
	}
	s := newOverheadMeter(t, meterScripts("web", durations...))
	trace, err := s.meter.Measure(testContext(t), request("web", 0))
	if err != nil {
		t.Fatal(err)
	}
	if n := len(trace.Result.Overhead.Runs); n != usecase.DefaultOverheadRuns {
		t.Errorf("measured %d runs, want %d", n, usecase.DefaultOverheadRuns)
	}
}

// TestOverheadMeterRejects は、測れない入力と、記録の途中には何も送らないことを確かめる。
func TestOverheadMeterRejects(t *testing.T) {
	ctx := testContext(t)
	renamed := request("web", 2)
	renamed.Object = func(n string) (domain.Object, error) { return objectNamed(n + "-x"), nil }
	moved := request("web", 2)
	moved.Object = func(n string) (domain.Object, error) {
		o := objectNamed(n)
		if n == usecase.UntracedName(2, "web") {
			o.Namespace = "kube-system"
		}
		return o, nil
	}
	cases := map[string]usecase.OverheadRequest{
		"no name":         request("", 2),
		"no object":       {Name: "web", Runs: 2},
		"negative runs":   request("web", -1),
		"too many runs":   request("web", usecase.MaxOverheadRuns+1),
		"renamed object":  renamed,
		"other namespace": moved,
	}
	for name, req := range cases {
		t.Run(name, func(t *testing.T) {
			s := newOverheadMeter(t, nil)
			if _, err := s.meter.Measure(ctx, req); !errors.Is(err, domain.ErrInvalidArgument) {
				t.Errorf("Measure = %v, want ErrInvalidArgument", err)
			}
			if n := len(s.cluster.Submissions()); n != 0 {
				t.Errorf("submitted %d objects", n)
			}
		})
	}
	t.Run("object fails", func(t *testing.T) {
		s := newOverheadMeter(t, nil)
		boom := errors.New("boom")
		req := request("web", 2)
		req.Object = func(string) (domain.Object, error) { return domain.Object{}, boom }
		if _, err := s.meter.Measure(ctx, req); !errors.Is(err, boom) {
			t.Errorf("Measure = %v, want the error of Object", err)
		}
	})
	t.Run("already recording", func(t *testing.T) {
		s := newOverheadMeter(t, nil)
		if _, err := s.tracing.tracing.Start(ctx, deploymentHeader); err != nil {
			t.Fatal(err)
		}
		if _, err := s.meter.Measure(ctx, request("web", 1)); !errors.Is(err, domain.ErrAlreadyExists) {
			t.Errorf("Measure = %v, want ErrAlreadyExists", err)
		}
		if n := len(s.cluster.Submissions()); n != 0 {
			t.Errorf("submitted %d objects", n)
		}
	})
}

// TestOverheadMeterFailsWithoutChanges は、関係する変更が来なければ、上限の時間でエラーを返し、追跡ありの回を
// 始めないことを確かめる。作ったオブジェクトは消す。
func TestOverheadMeterFailsWithoutChanges(t *testing.T) {
	s := newOverheadMeter(t, nil)
	if _, err := s.meter.Measure(testContext(t), request("web", 2)); err == nil {
		t.Fatal("Measure succeeded without any change")
	}
	if got := submitted(s.cluster); !slices.Equal(got, []scriptKey{created("untraced-1-web"), deleted("untraced-1-web")}) {
		t.Errorf("submitted %v, want only the first untraced one created and deleted", got)
	}
	if _, ok := s.tracing.tracing.Current(); ok {
		t.Error("recording started although the untraced run failed")
	}
}

// TestOverheadMeterFailsWhenCleanupDoesNotSettle は、削除が落ち着かなければエラーを返し、次の回を送らないことを
// 確かめる。
func TestOverheadMeterFailsWhenCleanupDoesNotSettle(t *testing.T) {
	scripts := meterScripts("web", [2]time.Duration{10 * time.Millisecond, 12 * time.Millisecond}, [2]time.Duration{10 * time.Millisecond, 12 * time.Millisecond})
	delete(scripts, deleted("untraced-1-web"))
	s := newOverheadMeter(t, scripts)
	_, err := s.meter.Measure(testContext(t), request("web", 2))
	if err == nil || !strings.Contains(err.Error(), "clean up") {
		t.Fatalf("Measure = %v, want an error about the clean up", err)
	}
	if got := submitted(s.cluster); !slices.Equal(got, []scriptKey{created("untraced-1-web"), deleted("untraced-1-web")}) {
		t.Errorf("submitted %v", got)
	}
}

// TestOverheadMeterStopsRecordingWhenTracedRunFails は、追跡ありの回が測れなくても記録を終え、負荷のない
// トレースとエラーを返すことを確かめる。
func TestOverheadMeterStopsRecordingWhenTracedRunFails(t *testing.T) {
	scripts := meterScripts("web", [2]time.Duration{10 * time.Millisecond, 12 * time.Millisecond})
	delete(scripts, created("web"))
	s := newOverheadMeter(t, scripts)
	trace, err := s.meter.Measure(testContext(t), request("web", 1))
	if err == nil {
		t.Fatal("Measure succeeded without changes in the traced run")
	}
	if trace.Result == nil || trace.Result.Overhead != nil {
		t.Errorf("trace result = %+v, want a finished trace without overhead", trace.Result)
	}
	if _, ok := s.tracing.tracing.Current(); ok {
		t.Error("recording is still running after Measure failed")
	}
}

// TestOverheadMeterRemovesTheHeadWhenALaterRunFails は、追跡ありの2組目で失敗したら、見出しにした1組目のオブジェクトも消すことを
// 確かめる。消すのは記録を終えてからで、作る送信を断られたもの（同じ名前の別のオブジェクト）は消さない。
func TestOverheadMeterRemovesTheHeadWhenALaterRunFails(t *testing.T) {
	runs := [2]time.Duration{10 * time.Millisecond, 12 * time.Millisecond}
	s := newOverheadMeter(t, meterScripts("web", runs, runs))
	ctx := testContext(t)
	if _, err := s.cluster.Submitter.Submit(ctx, objectNamed("traced-2-web"), domain.OperationCreate); err != nil {
		t.Fatal(err)
	}
	if _, err := s.meter.Measure(ctx, request("web", 2)); !errors.Is(err, domain.ErrAlreadyExists) {
		t.Fatalf("Measure = %v, want ErrAlreadyExists of traced-2-web", err)
	}
	got := submitted(s.cluster)
	if last := got[len(got)-1]; last != deleted("web") || slices.Contains(got, deleted("traced-2-web")) {
		t.Errorf("submitted %v, want web deleted at the end and traced-2-web kept", got)
	}
	if r := s.tracing.waitStopped(t); r.Err != nil || r.Trace.Result.Interrupted {
		t.Errorf("OnStop = %+v, want the recording finished", r)
	}
}

// TestTracingSetOverheadNeedsTheCurrentTrace は、記録していないトレースには負荷を入れられないことを確かめる。
func TestTracingSetOverheadNeedsTheCurrentTrace(t *testing.T) {
	ctx := testContext(t)
	fake := tracerfake.New(kcmProcess)
	s := newTracing(t, fake, fake, time.Hour, time.Hour)
	o := domain.Overhead{WithTracing: time.Second, WithoutTracing: time.Second}
	if err := s.tracing.SetOverhead("nothing", o); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("SetOverhead without recording = %v, want ErrNotFound", err)
	}
	id, err := s.tracing.Start(ctx, deploymentHeader)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.tracing.SetOverhead("other", o); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("SetOverhead of another trace = %v, want ErrNotFound", err)
	}
	if err := s.tracing.SetOverhead(id, o); err != nil {
		t.Fatal(err)
	}
	if _, err := s.tracing.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	if err := s.tracing.SetOverhead(id, o); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("SetOverhead after Stop = %v, want ErrNotFound", err)
	}
}

func TestNewOverheadMeterRequiresInputs(t *testing.T) {
	w := watcherfake.New(nil)
	fake := tracerfake.New(kcmProcess)
	tr := newTracing(t, fake, fake, time.Hour, time.Hour)
	full := usecase.OverheadConfig{Submitter: submitterfake.New(), Watcher: w, Recording: tr.tracing}
	if _, err := usecase.NewOverheadMeter(full); err != nil {
		t.Fatalf("NewOverheadMeter(full) = %v", err)
	}
	for name, mutate := range map[string]func(*usecase.OverheadConfig){
		"submitter": func(c *usecase.OverheadConfig) { c.Submitter = nil },
		"watcher":   func(c *usecase.OverheadConfig) { c.Watcher = nil },
		"recording": func(c *usecase.OverheadConfig) { c.Recording = nil },
		"settle":    func(c *usecase.OverheadConfig) { c.Settle = -time.Second },
	} {
		cfg := full
		mutate(&cfg)
		if _, err := usecase.NewOverheadMeter(cfg); err == nil {
			t.Errorf("NewOverheadMeter without %s succeeded", name)
		}
	}
}
