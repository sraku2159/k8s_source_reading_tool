package httpapi_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	debuggerfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/debugger/fake"
	publisherfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/eventpublisher/fake"
	goalstorefake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/goalstore/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/httpapi"
	tracestorefake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracestore/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
	uiv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1"
	"github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1/uiv1connect"
)

func (f *fixture) goalClient() uiv1connect.GoalServiceClient {
	return uiv1connect.NewGoalServiceClient(f.httpClient(), f.srv.URL+httpapi.APIPrefix)
}

// newGoalClient は、フェイクの保存先の上の usecase.Goals を持つ API の GoalService を返す。時刻はいつも now。
func newGoalClient(t *testing.T, now time.Time) uiv1connect.GoalServiceClient {
	t.Helper()
	store := goalstorefake.New()
	store.Now = func() time.Time { return now }
	goals, err := usecase.NewGoals(usecase.GoalsConfig{Store: store, Now: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	return newFixtureWith(t, nil, func(c *httpapi.Config) { c.Goals.Store = goals }).goalClient()
}

// 作ったゴールが、すべての項目を保ったまま読め、一覧に出て、閉じて書き換えられ、消せる。
func TestGoalService(t *testing.T) {
	now := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	client := newGoalClient(t, now)
	ctx := t.Context()

	goal := &uiv1.Goal{
		Id: "ignored", Title: "Deployment から Pod ができるまで", Object: "kind: Deployment\n",
		Subgoals: []*uiv1.GoalSubgoal{
			{Title: "ReplicaSet を作るところ", Done: true, Note: "syncDeployment", Steps: &uiv1.GoalStepRange{Trace: "t1", From: "s2", To: "s4", StepIds: []string{"s2", "s1", "s4"}}},
			{Title: "手で足したサブゴール"},
		},
		Note:        "# メモ",
		Traces:      []string{"t1"},
		StepNotes:   []*uiv1.GoalStepNote{{Trace: "t1", Step: "s1", Note: "ここで作る"}},
		Breakpoints: []*uiv1.GoalBreakpoint{{Component: "kube-controller-manager", Location: &uiv1.BreakpointLocation{File: "pkg/controller/deployment/sync.go", Line: 42}}},
		Snapshots:   []string{"snap1"},
		CreatedAt:   timestamppb.New(now.Add(-time.Hour)),
	}
	created, err := client.CreateGoal(ctx, connect.NewRequest(&uiv1.CreateGoalRequest{Goal: goal}))
	if err != nil {
		t.Fatal(err)
	}
	id := created.Msg.GetId()
	if id == "" || id == "ignored" {
		t.Fatalf("CreateGoal id = %q, want a new ID", id)
	}

	want := proto.CloneOf(goal)
	want.Id = id
	want.CreatedAt = timestamppb.New(now)
	want.UpdatedAt = timestamppb.New(now)
	got, err := client.GetGoal(ctx, connect.NewRequest(&uiv1.GetGoalRequest{Id: id}))
	if err != nil {
		t.Fatal(err)
	}
	read := got.Msg.GetGoal().GetRevision()
	if read == "" {
		t.Fatal("GetGoal: revision is empty")
	}
	want.Revision = read
	// サブゴールには、それぞれ新しい ID が付く。
	ids := map[string]bool{"": true}
	for i, s := range got.Msg.GetGoal().GetSubgoals() {
		if ids[s.GetId()] {
			t.Errorf("subgoal %d has the ID %q, want a new one", i, s.GetId())
		}
		ids[s.GetId()] = true
		want.Subgoals[i].Id = s.GetId()
	}
	if !proto.Equal(got.Msg.GetGoal(), want) {
		t.Errorf("GetGoal = %v, want %v", got.Msg.GetGoal(), want)
	}
	list, err := client.ListGoals(ctx, connect.NewRequest(&uiv1.ListGoalsRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	if w := (&uiv1.ListGoalsResponse{Goals: []*uiv1.Goal{want}}); !proto.Equal(list.Msg, w) {
		t.Errorf("ListGoals = %v, want %v", list.Msg, w)
	}

	closing := proto.CloneOf(want)
	closing.Closed = true
	closing.Conclusion = "ReplicaSet のコントローラーが作る"
	if _, err := client.UpdateGoal(ctx, connect.NewRequest(&uiv1.UpdateGoalRequest{Goal: closing, Revision: read})); err != nil {
		t.Fatal(err)
	}
	got, err = client.GetGoal(ctx, connect.NewRequest(&uiv1.GetGoalRequest{Id: id}))
	if err != nil {
		t.Fatal(err)
	}
	closing.ClosedAt = timestamppb.New(now)
	closing.Revision = got.Msg.GetGoal().GetRevision()
	if closing.Revision == read {
		t.Error("revision did not change after closing")
	}
	if !proto.Equal(got.Msg.GetGoal(), closing) {
		t.Errorf("GetGoal after closing = %v, want %v", got.Msg.GetGoal(), closing)
	}
	// 閉じる前に読んだバージョンで書き換えると（別のタブのつもり）、書き換えずに aborted を返す。
	stale := proto.CloneOf(want)
	stale.Note = "別のタブのメモ"
	_, err = client.UpdateGoal(ctx, connect.NewRequest(&uiv1.UpdateGoalRequest{Goal: stale, Revision: read}))
	if connect.CodeOf(err) != connect.CodeAborted {
		t.Errorf("UpdateGoal with a stale revision: err = %v, want aborted", err)
	}

	if _, err := client.DeleteGoal(ctx, connect.NewRequest(&uiv1.DeleteGoalRequest{Id: id})); err != nil {
		t.Fatal(err)
	}
	if _, err := client.GetGoal(ctx, connect.NewRequest(&uiv1.GetGoalRequest{Id: id})); connect.CodeOf(err) != connect.CodeNotFound {
		t.Errorf("GetGoal after DeleteGoal: err = %v, want not_found", err)
	}
}

// 指定のエラーと、知らない ID は、その種類の code で返る。
func TestGoalServiceErrors(t *testing.T) {
	client := newGoalClient(t, time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC))
	ctx := t.Context()
	for _, tc := range []struct {
		name string
		call func() error
		want connect.Code
	}{
		{"create without title", func() error {
			_, err := client.CreateGoal(ctx, connect.NewRequest(&uiv1.CreateGoalRequest{Goal: &uiv1.Goal{Title: " "}}))
			return err
		}, connect.CodeInvalidArgument},
		{"create without goal", func() error {
			_, err := client.CreateGoal(ctx, connect.NewRequest(&uiv1.CreateGoalRequest{}))
			return err
		}, connect.CodeInvalidArgument},
		{"get without id", func() error {
			_, err := client.GetGoal(ctx, connect.NewRequest(&uiv1.GetGoalRequest{}))
			return err
		}, connect.CodeInvalidArgument},
		{"update without id", func() error {
			_, err := client.UpdateGoal(ctx, connect.NewRequest(&uiv1.UpdateGoalRequest{Goal: &uiv1.Goal{Title: "t"}, Revision: "r"}))
			return err
		}, connect.CodeInvalidArgument},
		{"update without revision", func() error {
			_, err := client.UpdateGoal(ctx, connect.NewRequest(&uiv1.UpdateGoalRequest{Goal: &uiv1.Goal{Id: "nope", Title: "t"}}))
			return err
		}, connect.CodeInvalidArgument},
		{"delete without id", func() error {
			_, err := client.DeleteGoal(ctx, connect.NewRequest(&uiv1.DeleteGoalRequest{}))
			return err
		}, connect.CodeInvalidArgument},
		{"get unknown", func() error {
			_, err := client.GetGoal(ctx, connect.NewRequest(&uiv1.GetGoalRequest{Id: "nope"}))
			return err
		}, connect.CodeNotFound},
		{"update unknown", func() error {
			_, err := client.UpdateGoal(ctx, connect.NewRequest(&uiv1.UpdateGoalRequest{Goal: &uiv1.Goal{Id: "nope", Title: "t"}, Revision: "r"}))
			return err
		}, connect.CodeNotFound},
		{"delete unknown", func() error {
			_, err := client.DeleteGoal(ctx, connect.NewRequest(&uiv1.DeleteGoalRequest{Id: "nope"}))
			return err
		}, connect.CodeNotFound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.call(); connect.CodeOf(err) != tc.want {
				t.Errorf("err = %v, want %v", err, tc.want)
			}
		})
	}
}

// ゴールの保存先がなければ、GoalService は failed_precondition を返す。
func TestGoalsNotConfigured(t *testing.T) {
	client := newFixture(t).goalClient()
	ctx := t.Context()
	_, errCreate := client.CreateGoal(ctx, connect.NewRequest(&uiv1.CreateGoalRequest{Goal: &uiv1.Goal{Title: "t"}}))
	_, errGet := client.GetGoal(ctx, connect.NewRequest(&uiv1.GetGoalRequest{Id: "g1"}))
	_, errList := client.ListGoals(ctx, connect.NewRequest(&uiv1.ListGoalsRequest{}))
	_, errUpdate := client.UpdateGoal(ctx, connect.NewRequest(&uiv1.UpdateGoalRequest{Goal: &uiv1.Goal{Id: "g1", Title: "t"}}))
	_, errDelete := client.DeleteGoal(ctx, connect.NewRequest(&uiv1.DeleteGoalRequest{Id: "g1"}))
	for name, err := range map[string]error{"create": errCreate, "get": errGet, "list": errList, "update": errUpdate, "delete": errDelete} {
		if connect.CodeOf(err) != connect.CodeFailedPrecondition {
			t.Errorf("%s: err = %v, want failed_precondition", name, err)
		}
	}
}

// ゴールを開くと、ブレークポイントがそのゴールの場所に置き直され、今のゴールとして返り、置く・外すがゴールに残る。
// ブレークポイントを使えないときは開けず、今のゴールもない。
func TestGoalServiceOpenGoal(t *testing.T) {
	kcm := domain.Process{Component: "kube-controller-manager", PID: 10}
	breakpoints, err := usecase.NewBreakpoints(usecase.BreakpointsConfig{
		// etcd のプロセスはデバッガが知らないので、アタッチできない。
		Debugger: debuggerfake.New(kcm), Targets: targets{{Process: kcm}, {Process: domain.Process{Component: "etcd", PID: 99}}}, Events: publisherfake.New(),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = breakpoints.Close(context.Background()) })
	goals, err := usecase.NewGoals(usecase.GoalsConfig{Store: goalstorefake.New()})
	if err != nil {
		t.Fatal(err)
	}
	current, err := usecase.NewGoalBreakpoints(usecase.GoalBreakpointsConfig{Goals: goals, Breakpoints: breakpoints})
	if err != nil {
		t.Fatal(err)
	}
	f := newFixtureWith(t, nil, func(c *httpapi.Config) {
		c.Goals.Store = goals
		c.Breakpoints = current
		c.Goals.Current = current
	})
	client, bps := f.goalClient(), f.breakpointClient()
	ctx := t.Context()

	if got, err := client.GetCurrentGoal(ctx, connect.NewRequest(&uiv1.GetCurrentGoalRequest{})); err != nil || got.Msg.GetGoal() != nil {
		t.Fatalf("GetCurrentGoal before opening = %v, %v; want no goal", got.Msg.GetGoal(), err)
	}
	syncBP := &uiv1.GoalBreakpoint{Component: string(kcm.Component), Location: &uiv1.BreakpointLocation{File: "pkg/controller/deployment/sync.go", Line: 42}}
	bad := &uiv1.GoalBreakpoint{Component: "etcd", Location: &uiv1.BreakpointLocation{Function: "put"}}
	created, err := client.CreateGoal(ctx, connect.NewRequest(&uiv1.CreateGoalRequest{Goal: &uiv1.Goal{
		Title: "Deployment から Pod ができるまで", Breakpoints: []*uiv1.GoalBreakpoint{syncBP},
	}}))
	if err != nil {
		t.Fatal(err)
	}
	id := created.Msg.GetId()
	opened, err := client.OpenGoal(ctx, connect.NewRequest(&uiv1.OpenGoalRequest{Id: id}))
	if err != nil {
		t.Fatal(err)
	}
	if got := opened.Msg.GetBreakpoints(); len(got) != 1 || got[0].GetComponent() != syncBP.GetComponent() || got[0].GetLocation().GetLine() != 42 {
		t.Errorf("opened breakpoints = %v, want one at sync.go:42", got)
	}
	// 開いたゴールにもバージョンが入り、画面はそれを UpdateGoal に添える。
	if opened.Msg.GetGoal().GetId() != id || opened.Msg.GetGoal().GetRevision() == "" || len(opened.Msg.GetFailures()) != 0 {
		t.Errorf("opened = %v, want goal %s with a revision and no failures", opened.Msg, id)
	}
	if got, err := client.GetCurrentGoal(ctx, connect.NewRequest(&uiv1.GetCurrentGoalRequest{})); err != nil || got.Msg.GetGoal().GetId() != id {
		t.Errorf("GetCurrentGoal = %v, %v; want %s", got.Msg.GetGoal(), err, id)
	}
	if _, err := bps.SetBreakpoint(ctx, connect.NewRequest(&uiv1.SetBreakpointRequest{
		Component: string(kcm.Component), Location: &uiv1.BreakpointLocation{Function: "syncDeployment"},
	})); err != nil {
		t.Fatal(err)
	}
	got, err := client.GetGoal(ctx, connect.NewRequest(&uiv1.GetGoalRequest{Id: id}))
	if err != nil {
		t.Fatal(err)
	}
	if n := len(got.Msg.GetGoal().GetBreakpoints()); n != 2 {
		t.Errorf("goal breakpoints after SetBreakpoint = %d, want 2", n)
	}
	// UpdateGoal は breakpoints を使わない。
	if _, err := client.UpdateGoal(ctx, connect.NewRequest(&uiv1.UpdateGoalRequest{Goal: &uiv1.Goal{
		Id: id, Title: "直したゴール", Breakpoints: []*uiv1.GoalBreakpoint{bad},
	}, Revision: got.Msg.GetGoal().GetRevision()})); err != nil {
		t.Fatal(err)
	}
	got, err = client.GetGoal(ctx, connect.NewRequest(&uiv1.GetGoalRequest{Id: id}))
	if err != nil {
		t.Fatal(err)
	}
	if n := len(got.Msg.GetGoal().GetBreakpoints()); n != 2 {
		t.Errorf("goal breakpoints after UpdateGoal = %d, want 2 (kept)", n)
	}
	// やめると今のゴールがなくなり、ブレークポイントは外れるが、ゴールには残る。
	if _, err := client.LeaveGoal(ctx, connect.NewRequest(&uiv1.LeaveGoalRequest{})); err != nil {
		t.Fatalf("LeaveGoal = %v", err)
	}
	if got, err := client.GetCurrentGoal(ctx, connect.NewRequest(&uiv1.GetCurrentGoalRequest{})); err != nil || got.Msg.GetGoal() != nil {
		t.Errorf("GetCurrentGoal after LeaveGoal = %v, %v; want no goal", got.Msg.GetGoal(), err)
	}
	if got, err := bps.ListBreakpoints(ctx, connect.NewRequest(&uiv1.ListBreakpointsRequest{})); err != nil || len(got.Msg.GetBreakpoints()) != 0 {
		t.Errorf("breakpoints after LeaveGoal = %v, %v; want none", got.Msg.GetBreakpoints(), err)
	}
	if got, err := client.GetGoal(ctx, connect.NewRequest(&uiv1.GetGoalRequest{Id: id})); err != nil || len(got.Msg.GetGoal().GetBreakpoints()) == 0 {
		t.Errorf("goal breakpoints after LeaveGoal = %v, %v; want them kept", got.Msg.GetGoal().GetBreakpoints(), err)
	}
	if _, err := client.OpenGoal(ctx, connect.NewRequest(&uiv1.OpenGoalRequest{Id: "goal-404"})); connect.CodeOf(err) != connect.CodeNotFound {
		t.Errorf("OpenGoal(unknown) = %v, want not_found", err)
	}
	if _, err := client.OpenGoal(ctx, connect.NewRequest(&uiv1.OpenGoalRequest{})); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("OpenGoal without id = %v, want invalid_argument", err)
	}

	// 置けない場所は failures に入る。
	other, err := client.CreateGoal(ctx, connect.NewRequest(&uiv1.CreateGoalRequest{Goal: &uiv1.Goal{
		Title: "etcd に書くところ", Breakpoints: []*uiv1.GoalBreakpoint{bad},
	}}))
	if err != nil {
		t.Fatal(err)
	}
	failed, err := client.OpenGoal(ctx, connect.NewRequest(&uiv1.OpenGoalRequest{Id: other.Msg.GetId()}))
	if err != nil {
		t.Fatal(err)
	}
	if f := failed.Msg.GetFailures(); len(f) != 1 || !proto.Equal(f[0].GetBreakpoint(), bad) || f[0].GetMessage() == "" {
		t.Errorf("failures = %v, want one for %v with a message", f, bad)
	}
	if got := failed.Msg.GetBreakpoints(); len(got) != 1 || got[0].GetComponent() != "etcd" {
		t.Errorf("breakpoints after opening a goal that cannot be placed = %v, want the etcd one remembered", got)
	}

	noBreakpoints := newGoalClient(t, time.Now())
	if _, err := noBreakpoints.OpenGoal(ctx, connect.NewRequest(&uiv1.OpenGoalRequest{Id: id})); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("OpenGoal without breakpoints = %v, want failed_precondition", err)
	}
	if _, err := noBreakpoints.LeaveGoal(ctx, connect.NewRequest(&uiv1.LeaveGoalRequest{})); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("LeaveGoal without breakpoints = %v, want failed_precondition", err)
	}
	if got, err := noBreakpoints.GetCurrentGoal(ctx, connect.NewRequest(&uiv1.GetCurrentGoalRequest{})); err != nil || got.Msg.GetGoal() != nil {
		t.Errorf("GetCurrentGoal without breakpoints = %v, %v; want no goal", got.Msg.GetGoal(), err)
	}
}

// 記録済みのトレースを、あとからゴールに足せる。足しても revision は変わらないので、その前に読んだ画面はそのまま保存できる。
func TestAddGoalTrace(t *testing.T) {
	ctx := t.Context()
	goals, err := usecase.NewGoals(usecase.GoalsConfig{Store: goalstorefake.New()})
	if err != nil {
		t.Fatal(err)
	}
	traces := tracestorefake.New()
	trace, err := traces.Create(ctx, domain.TraceHeader{})
	if err != nil {
		t.Fatal(err)
	}
	client := newFixtureWith(t, nil, func(c *httpapi.Config) {
		c.Goals.Store = goals
		c.Recording.Traces = traces
	}).goalClient()
	created, err := client.CreateGoal(ctx, connect.NewRequest(&uiv1.CreateGoalRequest{Goal: &uiv1.Goal{Title: "g", Traces: []string{"t0"}}}))
	if err != nil {
		t.Fatal(err)
	}
	id := created.Msg.GetId()
	get := func() *uiv1.Goal {
		t.Helper()
		got, err := client.GetGoal(ctx, connect.NewRequest(&uiv1.GetGoalRequest{Id: id}))
		if err != nil {
			t.Fatal(err)
		}
		return got.Msg.GetGoal()
	}
	before := get()
	for range 2 { // 2回目は何も変わらない。
		if _, err := client.AddGoalTrace(ctx, connect.NewRequest(&uiv1.AddGoalTraceRequest{GoalId: id, TraceId: string(trace)})); err != nil {
			t.Fatal(err)
		}
	}
	after := get()
	if want := []string{"t0", string(trace)}; !slices.Equal(after.GetTraces(), want) {
		t.Errorf("traces = %v, want %v", after.GetTraces(), want)
	}
	if after.GetRevision() != before.GetRevision() {
		t.Error("revision changed by adding a trace")
	}

	for name, tc := range map[string]struct {
		goal, trace string
		want        connect.Code
	}{
		"知らないゴール":  {"goal-404", string(trace), connect.CodeNotFound},
		"知らないトレース": {id, "trace-404", connect.CodeNotFound},
		"ゴールが空":    {"", string(trace), connect.CodeInvalidArgument},
		"トレースが空":   {id, "", connect.CodeInvalidArgument},
	} {
		_, err := client.AddGoalTrace(ctx, connect.NewRequest(&uiv1.AddGoalTraceRequest{GoalId: tc.goal, TraceId: tc.trace}))
		if got := connect.CodeOf(err); got != tc.want {
			t.Errorf("%s: code = %v (%v), want %v", name, got, err, tc.want)
		}
	}
	if got := get().GetTraces(); len(got) != 2 {
		t.Errorf("traces after errors = %v, want 2", got)
	}
}
