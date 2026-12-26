package httpapi_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"

	goalstorefake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/goalstore/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/httpapi"
	snapshotfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/snapshots/fake"
	tracestorefake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracestore/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	coreport "github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
	uiv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1"
	"github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1/uiv1connect"
)

func (f *fixture) snapshotClient() uiv1connect.SnapshotServiceClient {
	return uiv1connect.NewSnapshotServiceClient(f.httpClient(), f.srv.URL+httpapi.APIPrefix)
}

type targets []usecase.Target

func (t targets) Targets() []usecase.Target { return t }

type recordingTrace domain.TraceID

func (r recordingTrace) Current() (domain.TraceID, bool) { return domain.TraceID(r), r != "" }

// snapshotsAPI は、取るユースケースと目録のユースケースを1つにした httpapi.Snapshots（cmd/kaidoku-dev の組み立てと同じ形）。
type snapshotsAPI struct {
	*usecase.Snapshotting
	*usecase.SnapshotCatalog
}

// newSnapshotsAPI は、cfg で取り、store を目録にする httpapi.Snapshots を返す。ゴールは cfg.Goals を使う。
func newSnapshotsAPI(t *testing.T, cfg usecase.SnapshottingConfig, store coreport.SnapshotStore) snapshotsAPI {
	t.Helper()
	taking, err := usecase.NewSnapshotting(cfg)
	if err != nil {
		t.Fatal(err)
	}
	catalog, err := usecase.NewSnapshotCatalog(usecase.SnapshotCatalogConfig{Snapshots: store, Goals: cfg.Goals})
	if err != nil {
		t.Fatal(err)
	}
	return snapshotsAPI{Snapshotting: taking, SnapshotCatalog: catalog}
}

// スナップショットは、取ると目録に並び、記録の途中ならトレースの ID を返し、消すと目録から除かれる。
func TestSnapshotService(t *testing.T) {
	etcd := domain.Process{Component: "etcd", PID: 10}
	apiserver := domain.Process{Component: "kube-apiserver", PID: 20}
	snapshots := snapshotfake.New(snapshotfake.Process{Process: etcd}, snapshotfake.Process{Process: apiserver})
	marks := tracestorefake.New()
	id, err := marks.Create(t.Context(), deploymentHeader("web", "aaa", traceStart))
	if err != nil {
		t.Fatal(err)
	}
	f := newFixtureWith(t, nil, func(c *httpapi.Config) {
		c.Snapshots.Control = newSnapshotsAPI(t, usecase.SnapshottingConfig{
			Snapshots: snapshots, Targets: targets{{Process: etcd}, {Process: apiserver}}, Traces: marks, Current: recordingTrace(id),
		}, snapshots)
	})
	client := f.snapshotClient()
	ctx := t.Context()

	taken, err := client.TakeSnapshot(ctx, connect.NewRequest(&uiv1.TakeSnapshotRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	snap := taken.Msg.GetSnapshot()
	if snap.GetId() == "" || snap.GetTakenAt() == nil || snap.GetPaused() == nil || len(snap.GetDumps()) != 2 ||
		snap.GetDumps()[0].GetComponent() != "etcd" || snap.GetDumps()[0].GetPid() != 10 {
		t.Errorf("snapshot = %v, want dumps of etcd and kube-apiserver", snap)
	}
	if taken.Msg.GetTraceId() != string(id) {
		t.Errorf("trace_id = %q, want %q", taken.Msg.GetTraceId(), id)
	}
	tr, err := marks.Get(ctx, domain.TraceID(taken.Msg.GetTraceId()))
	if err != nil {
		t.Fatal(err)
	}
	if len(tr.Snapshots) != 1 || string(tr.Snapshots[0].ID) != snap.GetId() {
		t.Errorf("trace marks = %+v, want the snapshot %s", tr.Snapshots, snap.GetId())
	}

	list, err := client.ListSnapshots(ctx, connect.NewRequest(&uiv1.ListSnapshotsRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	if got := list.Msg.GetSnapshots(); len(got) != 1 || got[0].GetId() != snap.GetId() {
		t.Errorf("ListSnapshots = %v, want [%s]", got, snap.GetId())
	}
	if _, err := client.DeleteSnapshot(ctx, connect.NewRequest(&uiv1.DeleteSnapshotRequest{Id: snap.GetId()})); err != nil {
		t.Fatal(err)
	}
	list, err = client.ListSnapshots(ctx, connect.NewRequest(&uiv1.ListSnapshotsRequest{}))
	if err != nil || len(list.Msg.GetSnapshots()) != 0 {
		t.Errorf("ListSnapshots after delete = %v, %v, want empty", list, err)
	}
	if _, err := client.DeleteSnapshot(ctx, connect.NewRequest(&uiv1.DeleteSnapshotRequest{Id: snap.GetId()})); connect.CodeOf(err) != connect.CodeNotFound {
		t.Errorf("second DeleteSnapshot = %v, want not_found", err)
	}
	if _, err := client.DeleteSnapshot(ctx, connect.NewRequest(&uiv1.DeleteSnapshotRequest{})); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("DeleteSnapshot without id = %v, want invalid_argument", err)
	}
}

// 動いているコンポーネントがなければ、取る操作は failed_precondition。
func TestTakeSnapshotWithoutRunningComponents(t *testing.T) {
	snapshots := snapshotfake.New()
	f := newFixtureWith(t, nil, func(c *httpapi.Config) {
		c.Snapshots.Control = newSnapshotsAPI(t, usecase.SnapshottingConfig{Snapshots: snapshots, Targets: targets{}}, snapshots)
	})
	if _, err := f.snapshotClient().TakeSnapshot(t.Context(), connect.NewRequest(&uiv1.TakeSnapshotRequest{})); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("TakeSnapshot = %v, want failed_precondition", err)
	}
}

// goal_id を添えて取るとそのゴールに足され、goal_id で一覧するとそのゴールのものだけが出て、消すとゴールから外れる。
// 知らないゴールは not_found。
func TestSnapshotServiceWithGoal(t *testing.T) {
	etcd := domain.Process{Component: "etcd", PID: 10}
	snapshots := snapshotfake.New(snapshotfake.Process{Process: etcd})
	goals, err := usecase.NewGoals(usecase.GoalsConfig{Store: goalstorefake.New()})
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	goal, err := goals.Create(ctx, usecase.GoalChange{Goal: domain.Goal{Title: "Pod ができるまで"}})
	if err != nil {
		t.Fatal(err)
	}
	f := newFixtureWith(t, nil, func(c *httpapi.Config) {
		c.Snapshots.Control = newSnapshotsAPI(t, usecase.SnapshottingConfig{Snapshots: snapshots, Targets: targets{{Process: etcd}}, Goals: goals}, snapshots)
	})
	client := f.snapshotClient()

	if _, err := client.TakeSnapshot(ctx, connect.NewRequest(&uiv1.TakeSnapshotRequest{})); err != nil {
		t.Fatal(err)
	}
	taken, err := client.TakeSnapshot(ctx, connect.NewRequest(&uiv1.TakeSnapshotRequest{GoalId: string(goal)}))
	if err != nil {
		t.Fatal(err)
	}
	id := taken.Msg.GetSnapshot().GetId()
	ids := func(req *uiv1.ListSnapshotsRequest) []string {
		t.Helper()
		list, err := client.ListSnapshots(ctx, connect.NewRequest(req))
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, s := range list.Msg.GetSnapshots() {
			out = append(out, s.GetId())
		}
		return out
	}
	if got := ids(&uiv1.ListSnapshotsRequest{GoalId: string(goal)}); len(got) != 1 || got[0] != id {
		t.Errorf("ListSnapshots of the goal = %v, want [%s]", got, id)
	}
	if got := ids(&uiv1.ListSnapshotsRequest{}); len(got) != 2 {
		t.Errorf("ListSnapshots of the cluster = %v, want 2 snapshots", got)
	}
	if _, err := client.DeleteSnapshot(ctx, connect.NewRequest(&uiv1.DeleteSnapshotRequest{Id: id})); err != nil {
		t.Fatal(err)
	}
	g, err := goals.Get(ctx, goal)
	if err != nil {
		t.Fatal(err)
	}
	if len(g.Snapshots) != 0 {
		t.Errorf("goal snapshots after delete = %v, want none", g.Snapshots)
	}

	if _, err := client.TakeSnapshot(ctx, connect.NewRequest(&uiv1.TakeSnapshotRequest{GoalId: "missing"})); connect.CodeOf(err) != connect.CodeNotFound {
		t.Errorf("TakeSnapshot for an unknown goal = %v, want not_found", err)
	}
	if _, err := client.ListSnapshots(ctx, connect.NewRequest(&uiv1.ListSnapshotsRequest{GoalId: "missing"})); connect.CodeOf(err) != connect.CodeNotFound {
		t.Errorf("ListSnapshots for an unknown goal = %v, want not_found", err)
	}
}

// スナップショットの操作がなければ、取ると消すは failed_precondition、一覧は空。
func TestSnapshotServiceNotConfigured(t *testing.T) {
	client := newFixture(t).snapshotClient()
	ctx := t.Context()
	if _, err := client.TakeSnapshot(ctx, connect.NewRequest(&uiv1.TakeSnapshotRequest{})); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("TakeSnapshot = %v, want failed_precondition", err)
	}
	if _, err := client.DeleteSnapshot(ctx, connect.NewRequest(&uiv1.DeleteSnapshotRequest{Id: "s1"})); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("DeleteSnapshot = %v, want failed_precondition", err)
	}
	list, err := client.ListSnapshots(ctx, connect.NewRequest(&uiv1.ListSnapshotsRequest{}))
	if err != nil || len(list.Msg.GetSnapshots()) != 0 {
		t.Errorf("ListSnapshots = %v, %v, want empty", list, err)
	}
}

// countingReader は、ダンプを開いた回数と閉じた回数を数える port.SnapshotReader。
type countingReader struct {
	coreport.SnapshotReader
	mu             sync.Mutex
	opened, closed int
	// closeDelay は、閉じるのにかかる時間。
	closeDelay time.Duration
}

func (r *countingReader) Open(ctx context.Context, id domain.SnapshotID, c domain.ComponentName) (coreport.SnapshotView, error) {
	v, err := r.SnapshotReader.Open(ctx, id, c)
	if err != nil {
		return nil, err
	}
	r.mu.Lock()
	r.opened++
	r.mu.Unlock()
	return countingView{SnapshotView: v, r: r}, nil
}

func (r *countingReader) counts() (opened, closed int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.opened, r.closed
}

type countingView struct {
	coreport.SnapshotView
	r *countingReader
}

func (v countingView) Close(ctx context.Context) error {
	time.Sleep(v.r.closeDelay)
	v.r.mu.Lock()
	v.r.closed++
	v.r.mu.Unlock()
	return v.SnapshotView.Close(ctx)
}

// snapshotWithDump は、kube-apiserver の goroutine を2つコピーしたスナップショットを取り、その ID を返す。
func snapshotWithDump(t *testing.T) (*snapshotfake.Snapshots, domain.SnapshotID) {
	t.Helper()
	apiserver := domain.Process{Component: "kube-apiserver", PID: 20}
	main := domain.Frame{Function: "main.main", File: "cmd/kube-apiserver/apiserver.go", Line: 33}
	handler := domain.Frame{Function: "k8s.io/apiserver/pkg/endpoints/handlers.createHandler", File: "staging/src/k8s.io/apiserver/pkg/endpoints/handlers/create.go", Line: 120}
	obj := domain.Value{Name: "obj", Type: "runtime.Object", ConcreteType: "*apps.Deployment", Ref: "r1"}
	snapshots := snapshotfake.New(snapshotfake.Process{Process: apiserver, Goroutines: []snapshotfake.Goroutine{
		{Goroutine: domain.Goroutine{ID: 7, Current: handler, Start: "net/http.(*conn).serve"}, Stack: []domain.Frame{handler, main},
			Values: []domain.FrameValues{{Args: []domain.Value{obj}}, {}},
			Refs:   map[domain.ValueRef]domain.Value{"r1": {Name: "obj", Type: "*apps.Deployment", Children: []domain.Value{{Name: "Name", Type: "string", Text: `"web"`}}}}},
		{Goroutine: domain.Goroutine{ID: 1, Current: main, Start: "runtime.main"}, Stack: []domain.Frame{main}},
	}})
	snap, err := snapshots.Take(t.Context(), []domain.Process{apiserver})
	if err != nil {
		t.Fatal(err)
	}
	return snapshots, snap.ID
}

// ダンプの中は、goroutine の一覧、スタックと値、まだ開いていない値の順に見られ、そのあいだダンプは1回だけ開く。
// スナップショットを消すと、開いたダンプを閉じ、そのあとの要求は not_found。
func TestSnapshotDumpContents(t *testing.T) {
	snapshots, id := snapshotWithDump(t)
	reader := &countingReader{SnapshotReader: snapshots}
	f := newFixtureWith(t, nil, func(c *httpapi.Config) {
		c.Snapshots.Control = newSnapshotsAPI(t, usecase.SnapshottingConfig{Snapshots: snapshots, Targets: targets{}}, snapshots)
		c.Snapshots.Reader = reader
	})
	client := f.snapshotClient()
	ctx := t.Context()
	dump := func() (string, string) { return string(id), "kube-apiserver" }

	sid, comp := dump()
	gs, err := client.ListSnapshotGoroutines(ctx, connect.NewRequest(&uiv1.ListSnapshotGoroutinesRequest{SnapshotId: sid, Component: comp}))
	if err != nil {
		t.Fatal(err)
	}
	if got := gs.Msg.GetGoroutines(); len(got) != 2 || got[0].GetId() != 1 || got[1].GetId() != 7 ||
		got[1].GetStart() != "net/http.(*conn).serve" || got[1].GetCurrent().GetLine() != 120 {
		t.Errorf("goroutines = %v, want 1 and 7 in order with their positions", got)
	}

	stack, err := client.GetSnapshotStack(ctx, connect.NewRequest(&uiv1.GetSnapshotStackRequest{SnapshotId: sid, Component: comp, Goroutine: 7}))
	if err != nil {
		t.Fatal(err)
	}
	if fr := stack.Msg.GetFrames(); len(fr) != 2 || fr[0].GetFunction() != "k8s.io/apiserver/pkg/endpoints/handlers.createHandler" || fr[1].GetFunction() != "main.main" {
		t.Errorf("frames = %v, want the handler then main", fr)
	}
	vals := stack.Msg.GetValues()
	if len(vals) != 2 || len(vals[0].GetArgs()) != 1 || vals[0].GetArgs()[0].GetRef() != "r1" || vals[0].GetArgs()[0].GetConcreteType() != "*apps.Deployment" {
		t.Fatalf("values = %v, want obj with ref r1 in the first frame", vals)
	}

	loaded, err := client.LoadSnapshotValue(ctx, connect.NewRequest(&uiv1.LoadSnapshotValueRequest{SnapshotId: sid, Component: comp, Ref: "r1"}))
	if err != nil {
		t.Fatal(err)
	}
	if ch := loaded.Msg.GetValue().GetChildren(); len(ch) != 1 || ch[0].GetText() != `"web"` {
		t.Errorf("loaded value = %v, want Name \"web\"", loaded.Msg.GetValue())
	}
	if opened, _ := reader.counts(); opened != 1 {
		t.Errorf("opened the dump %d times, want once", opened)
	}

	for name, call := range map[string]func() error{
		"unknown goroutine": func() error {
			_, err := client.GetSnapshotStack(ctx, connect.NewRequest(&uiv1.GetSnapshotStackRequest{SnapshotId: sid, Component: comp, Goroutine: 99}))
			return err
		},
		"unknown ref": func() error {
			_, err := client.LoadSnapshotValue(ctx, connect.NewRequest(&uiv1.LoadSnapshotValueRequest{SnapshotId: sid, Component: comp, Ref: "nope"}))
			return err
		},
		"component not in the snapshot": func() error {
			_, err := client.ListSnapshotGoroutines(ctx, connect.NewRequest(&uiv1.ListSnapshotGoroutinesRequest{SnapshotId: sid, Component: "etcd"}))
			return err
		},
	} {
		if err := call(); connect.CodeOf(err) != connect.CodeNotFound {
			t.Errorf("%s: %v, want not_found", name, err)
		}
	}

	if _, err := client.DeleteSnapshot(ctx, connect.NewRequest(&uiv1.DeleteSnapshotRequest{Id: sid})); err != nil {
		t.Fatal(err)
	}
	if _, closed := reader.counts(); closed != 1 {
		t.Errorf("closed %d dumps after deleting the snapshot, want 1", closed)
	}
	if _, err := client.ListSnapshotGoroutines(ctx, connect.NewRequest(&uiv1.ListSnapshotGoroutinesRequest{SnapshotId: sid, Component: comp})); connect.CodeOf(err) != connect.CodeNotFound {
		t.Errorf("ListSnapshotGoroutines after delete = %v, want not_found", err)
	}
}

// ダンプを指す項目が欠けていれば invalid_argument、ダンプを開く操作が組み立てられていなければ failed_precondition。
func TestSnapshotDumpContentsInvalid(t *testing.T) {
	_, id := snapshotWithDump(t)
	ctx := t.Context()
	sid := string(id)
	client := newFixture(t).snapshotClient()
	type call struct {
		name string
		do   func() error
		want connect.Code
	}
	calls := []call{
		{"goroutines without snapshot_id", func() error {
			_, err := client.ListSnapshotGoroutines(ctx, connect.NewRequest(&uiv1.ListSnapshotGoroutinesRequest{Component: "kube-apiserver"}))
			return err
		}, connect.CodeInvalidArgument},
		{"stack without component", func() error {
			_, err := client.GetSnapshotStack(ctx, connect.NewRequest(&uiv1.GetSnapshotStackRequest{SnapshotId: sid, Goroutine: 1}))
			return err
		}, connect.CodeInvalidArgument},
		{"stack of goroutine 0", func() error {
			_, err := client.GetSnapshotStack(ctx, connect.NewRequest(&uiv1.GetSnapshotStackRequest{SnapshotId: sid, Component: "kube-apiserver"}))
			return err
		}, connect.CodeInvalidArgument},
		{"value without ref", func() error {
			_, err := client.LoadSnapshotValue(ctx, connect.NewRequest(&uiv1.LoadSnapshotValueRequest{SnapshotId: sid, Component: "kube-apiserver"}))
			return err
		}, connect.CodeInvalidArgument},
		{"goroutines without a reader", func() error {
			_, err := client.ListSnapshotGoroutines(ctx, connect.NewRequest(&uiv1.ListSnapshotGoroutinesRequest{SnapshotId: sid, Component: "kube-apiserver"}))
			return err
		}, connect.CodeFailedPrecondition},
	}
	for _, c := range calls {
		if err := c.do(); connect.CodeOf(err) != c.want {
			t.Errorf("%s: %v, want %v", c.name, err, c.want)
		}
	}
}

// コンポーネントを止めて取ったスナップショットも、バックエンドを終えるとき、閉じ終えるまで Wait が待つ（#975）。
func TestWaitClosesOpenSnapshots(t *testing.T) {
	snapshots, id := snapshotWithDump(t)
	reader := &countingReader{SnapshotReader: snapshots, closeDelay: 50 * time.Millisecond}
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	f := newFixtureWith(t, nil, func(c *httpapi.Config) { c.Context, c.Snapshots.Reader = ctx, reader })
	req := connect.NewRequest(&uiv1.ListSnapshotGoroutinesRequest{SnapshotId: string(id), Component: "kube-apiserver"})
	if _, err := f.snapshotClient().ListSnapshotGoroutines(t.Context(), req); err != nil {
		t.Fatal(err)
	}
	stop()
	f.server.Wait()
	if opened, closed := reader.counts(); opened != 1 || closed != 1 {
		t.Errorf("after Wait: opened %d and closed %d dumps, want 1 and 1", opened, closed)
	}
}
