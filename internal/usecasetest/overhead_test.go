package usecasetest_test

import (
	"context"
	"errors"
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

// scriptedCluster は、作成を受けると、名前ごとに決めた変更を時計を進めながら流す偽のクラスタ。
type scriptedCluster struct {
	*submitterfake.Submitter
	watcher *watcherfake.Watcher
	clock   *overheadClock
	scripts map[string][]clusterChange
}

func (s scriptedCluster) Submit(ctx context.Context, obj domain.Object, op domain.Operation) (domain.SubmitResult, error) {
	start := s.clock.now()
	res, err := s.Submitter.Submit(ctx, obj, op)
	if err != nil {
		return res, err
	}
	for _, c := range s.scripts[obj.Name] {
		s.clock.set(start.Add(c.after))
		s.watcher.Change(c.obj(res.UID))
	}
	return res, nil
}

var overheadStart = time.Date(2026, 12, 13, 22, 0, 0, 0, time.UTC)

// deploymentChanges は、Deployment の name を作ったときの変更（Deployment、ReplicaSet、Pod の作成と binding）を、
// 最後の変更が送信から last 後になるように返す。Pod は持ち主の ReplicaSet より先に届く。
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

func newOverheadMeter(t *testing.T, scripts map[string][]clusterChange) overheadSetup {
	t.Helper()
	clock := &overheadClock{cur: overheadStart}
	w := watcherfake.New(clock.now)
	cluster := scriptedCluster{Submitter: submitterfake.New(), watcher: w, clock: clock, scripts: scripts}
	fake := tracerfake.New(kcmProcess)
	tr := newTracing(t, fake, fake, time.Hour, time.Hour)
	m, err := usecase.NewOverheadMeter(usecase.OverheadConfig{
		Submitter: cluster, Watcher: w, Recording: tr.tracing,
		Settle: 50 * time.Millisecond, Limit: 300 * time.Millisecond, Now: clock.now,
	})
	if err != nil {
		t.Fatal(err)
	}
	return overheadSetup{meter: m, cluster: cluster, tracing: tr}
}

// TestOverheadMeterRecordsBothDurations は、追跡なしと追跡ありの回の、送信から関係するオブジェクトの最後の変更
// までの時間がトレースに入ることを確かめる。関係しないオブジェクトの変更は数えず、持ち主より先に届いた Pod も数える。
func TestOverheadMeterRecordsBothDurations(t *testing.T) {
	ctx := testContext(t)
	unrelated := clusterChange{40 * time.Millisecond, func(string) domain.ObjectRef {
		return domain.ObjectRef{Namespace: "default", Name: "other", UID: "other-uid"}
	}}
	s := newOverheadMeter(t, map[string][]clusterChange{
		"untraced-web": append(deploymentChanges("untraced-web", 10*time.Millisecond), unrelated),
		"web":          append(deploymentChanges("web", 14*time.Millisecond), unrelated),
	})

	trace, err := s.meter.Measure(ctx, objectNamed("untraced-web"), objectNamed("web"))
	if err != nil {
		t.Fatal(err)
	}
	if trace.Header.Object.Name != "web" || trace.Header.Object.Operation != domain.OperationCreate {
		t.Errorf("trace is for %+v, want the create of web", trace.Header.Object)
	}
	want := domain.Overhead{WithTracing: 14 * time.Millisecond, WithoutTracing: 10 * time.Millisecond}
	if trace.Result == nil || trace.Result.Overhead == nil || *trace.Result.Overhead != want {
		t.Fatalf("overhead = %+v, want %+v", trace.Result, want)
	}
	stored, err := s.tracing.store.Get(ctx, trace.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.Result == nil || stored.Result.Overhead == nil || *stored.Result.Overhead != want {
		t.Errorf("stored overhead = %+v, want %+v", stored.Result, want)
	}
	var names []string
	for _, sub := range s.cluster.Submissions() {
		names = append(names, sub.Object.Name)
	}
	if len(names) != 2 || names[0] != "untraced-web" || names[1] != "web" {
		t.Errorf("submitted %v, want untraced-web then web", names)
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

// TestOverheadMeterRejects は、比べられない組と、記録の途中には何も送らないことを確かめる。
func TestOverheadMeterRejects(t *testing.T) {
	ctx := testContext(t)
	other := objectNamed("untraced-web")
	other.Namespace = "kube-system"
	cases := map[string][2]domain.Object{
		"no name":          {objectNamed(""), objectNamed("web")},
		"same name":        {objectNamed("web"), objectNamed("web")},
		"related name":     {objectNamed("web-untraced"), objectNamed("web")},
		"other namespace":  {other, objectNamed("web")},
		"related reversed": {objectNamed("web"), objectNamed("web-traced")},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			s := newOverheadMeter(t, nil)
			_, err := s.meter.Measure(ctx, c[0], c[1])
			if !errors.Is(err, domain.ErrInvalidArgument) {
				t.Errorf("Measure = %v, want ErrInvalidArgument", err)
			}
			if n := len(s.cluster.Submissions()); n != 0 {
				t.Errorf("submitted %d objects", n)
			}
		})
	}
	t.Run("already recording", func(t *testing.T) {
		s := newOverheadMeter(t, nil)
		if _, err := s.tracing.tracing.Start(ctx, deploymentHeader); err != nil {
			t.Fatal(err)
		}
		_, err := s.meter.Measure(ctx, objectNamed("untraced-web"), objectNamed("web"))
		if !errors.Is(err, domain.ErrAlreadyExists) {
			t.Errorf("Measure = %v, want ErrAlreadyExists", err)
		}
		if n := len(s.cluster.Submissions()); n != 0 {
			t.Errorf("submitted %d objects", n)
		}
	})
}

// TestOverheadMeterFailsWithoutChanges は、関係する変更が来なければ、上限の時間で誤りを返し、追跡ありの回を
// 始めないことを確かめる。
func TestOverheadMeterFailsWithoutChanges(t *testing.T) {
	ctx := testContext(t)
	s := newOverheadMeter(t, nil)
	if _, err := s.meter.Measure(ctx, objectNamed("untraced-web"), objectNamed("web")); err == nil {
		t.Fatal("Measure succeeded without any change")
	}
	if n := len(s.cluster.Submissions()); n != 1 {
		t.Errorf("submitted %d objects, want only the untraced one", n)
	}
	if _, ok := s.tracing.tracing.Current(); ok {
		t.Error("recording started although the untraced run failed")
	}
}

// TestOverheadMeterStopsRecordingWhenTracedRunFails は、追跡ありの回が測れなくても記録を終え、負荷のない
// トレースと誤りを返すことを確かめる。
func TestOverheadMeterStopsRecordingWhenTracedRunFails(t *testing.T) {
	ctx := testContext(t)
	s := newOverheadMeter(t, map[string][]clusterChange{
		"untraced-web": deploymentChanges("untraced-web", 10*time.Millisecond),
	})
	trace, err := s.meter.Measure(ctx, objectNamed("untraced-web"), objectNamed("web"))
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
