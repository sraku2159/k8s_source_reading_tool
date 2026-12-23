package httpapi_test

import (
	"fmt"
	"slices"
	"testing"

	"connectrpc.com/connect"

	goalstorefake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/goalstore/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/httpapi"
	tracestorefake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracestore/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
	uiv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1"
)

// newGoalWithFixture は、usecase.Goals と rec を組み込んだ fixture と、ゴールを1つ作ってその ID を返す。
func newGoalWithFixture(t *testing.T, rec httpapi.Recording) (*fixture, *usecase.Goals, domain.GoalID) {
	t.Helper()
	goals, err := usecase.NewGoals(usecase.GoalsConfig{Store: goalstorefake.New()})
	if err != nil {
		t.Fatal(err)
	}
	id, err := goals.Create(t.Context(), usecase.GoalChange{Goal: domain.Goal{Title: "Pod ができるまで"}})
	if err != nil {
		t.Fatal(err)
	}
	f := newFixtureWith(t, nil, withRecording(rec), func(c *httpapi.Config) { c.Goals.Store = goals })
	f.addKinds()
	return f, goals, id
}

func goalTraces(t *testing.T, goals *usecase.Goals, id domain.GoalID) []domain.TraceID {
	t.Helper()
	g, err := goals.Get(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	return g.Traces
}

// goal_id を添えて送ると、記録を始めたトレースか記録の途中のトレースがゴールに入る。記録しなかった送信は入らない。
func TestSubmitObjectAddsTraceToGoal(t *testing.T) {
	rec := &stubRecording{}
	f, goals, id := newGoalWithFixture(t, rec)
	ctx := t.Context()
	sent := 0
	submit := func(goal domain.GoalID, without bool) error {
		sent++
		manifest := fmt.Sprintf("apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: c%d\n", sent)
		_, err := f.objectClient().SubmitObject(ctx, connect.NewRequest(&uiv1.SubmitObjectRequest{
			Operation: "create", Manifest: manifest, WithoutRecording: without, GoalId: string(goal),
		}))
		return err
	}

	if err := submit(id, false); err != nil {
		t.Fatal(err)
	}
	// 記録の途中に続けて送ると、同じトレースのまま（1回だけ入る）。
	if err := submit(id, false); err != nil {
		t.Fatal(err)
	}
	if got, want := goalTraces(t, goals, id), []domain.TraceID{"t1"}; !slices.Equal(got, want) {
		t.Errorf("traces after submitting twice = %v, want %v", got, want)
	}
	if _, err := rec.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	if err := submit(id, true); err != nil {
		t.Fatal(err)
	}
	if err := submit("", false); err != nil {
		t.Fatal(err)
	}
	if got, want := goalTraces(t, goals, id), []domain.TraceID{"t1"}; !slices.Equal(got, want) {
		t.Errorf("traces after submitting without recording or without a goal = %v, want %v", got, want)
	}

	// 知らないゴールでは、記録も送信もしない。
	if _, err := rec.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	starts, submissions := len(rec.started()), len(f.submitter.Submissions())
	if err := submit("goal-404", false); connect.CodeOf(err) != connect.CodeNotFound {
		t.Errorf("submit to an unknown goal = %v, want not_found", err)
	}
	if len(rec.started()) != starts || len(f.submitter.Submissions()) != submissions {
		t.Error("submitting to an unknown goal started a recording or submitted the object")
	}
}

// goal_id を添えて記録を始めると、始めたトレースがゴールに入る。知らないゴールでは記録を始めない。
func TestStartRecordingAddsTraceToGoal(t *testing.T) {
	rec := &stubRecording{}
	f, goals, id := newGoalWithFixture(t, rec)
	ctx := t.Context()
	client := f.traceClient()

	if _, err := client.StartRecording(ctx, connect.NewRequest(&uiv1.StartRecordingRequest{GoalId: "goal-404"})); connect.CodeOf(err) != connect.CodeNotFound {
		t.Errorf("StartRecording for an unknown goal = %v, want not_found", err)
	}
	if _, ok := rec.Current(); ok {
		t.Fatal("StartRecording for an unknown goal started a recording")
	}
	started, err := client.StartRecording(ctx, connect.NewRequest(&uiv1.StartRecordingRequest{GoalId: string(id)}))
	if err != nil {
		t.Fatal(err)
	}
	if got, want := goalTraces(t, goals, id), []domain.TraceID{domain.TraceID(started.Msg.GetTraceId())}; !slices.Equal(got, want) {
		t.Errorf("traces = %v, want %v", got, want)
	}
}

// ゴールを組み込んでいなければ、goal_id を添えた送信と記録の開始は failed_precondition になる。
func TestGoalTracesNotConfigured(t *testing.T) {
	rec := &stubRecording{}
	f := newFixtureWith(t, nil, withRecording(rec))
	f.addKinds()
	ctx := t.Context()
	_, err := f.objectClient().SubmitObject(ctx, connect.NewRequest(&uiv1.SubmitObjectRequest{
		Operation: "create", Manifest: "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: c\n", GoalId: "goal-1",
	}))
	if connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("SubmitObject with a goal = %v, want failed_precondition", err)
	}
	if _, err := f.traceClient().StartRecording(ctx, connect.NewRequest(&uiv1.StartRecordingRequest{GoalId: "goal-1"})); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("StartRecording with a goal = %v, want failed_precondition", err)
	}
	if len(rec.started()) != 0 || len(f.submitter.Submissions()) != 0 {
		t.Error("a request with a goal started a recording or submitted the object")
	}
}

// goal_id を添えた ListCaptures は、そのゴールに結んだトレースに付いたスナップショットだけを返す。
func TestListCapturesOfGoal(t *testing.T) {
	ctx := t.Context()
	captures := takenCaptures(t)
	all, err := captures.List(ctx)
	if err != nil || len(all) != 2 {
		t.Fatalf("captures = %v, %v, want 2", all, err)
	}
	goals, err := usecase.NewGoals(usecase.GoalsConfig{Store: goalstorefake.New()})
	if err != nil {
		t.Fatal(err)
	}
	id, err := goals.Create(ctx, usecase.GoalChange{Goal: domain.Goal{Title: "Deployment の同期"}})
	if err != nil {
		t.Fatal(err)
	}
	traces := tracestorefake.New()
	trace, err := traces.Create(ctx, domain.TraceHeader{})
	if err != nil {
		t.Fatal(err)
	}
	if err := traces.Finish(ctx, trace, domain.TraceResult{Captures: []domain.CaptureMark{{Capture: all[1].ID}}}); err != nil {
		t.Fatal(err)
	}
	if err := goals.AddTrace(ctx, id, trace); err != nil {
		t.Fatal(err)
	}
	gc, err := usecase.NewGoalCaptures(usecase.GoalCapturesConfig{Goals: goals, Traces: traces, Captures: captures})
	if err != nil {
		t.Fatal(err)
	}
	client := newFixtureWith(t, nil, func(c *httpapi.Config) { c.Snapshots.Captures, c.Goals.Captures = captures, gc }).captureClient()

	list, err := client.ListCaptures(ctx, connect.NewRequest(&uiv1.ListCapturesRequest{GoalId: string(id)}))
	if err != nil {
		t.Fatal(err)
	}
	if cs := list.Msg.GetCaptures(); len(cs) != 1 || cs[0].GetId() != string(all[1].ID) {
		t.Errorf("captures of the goal = %v, want only %s", cs, all[1].ID)
	}
	if _, err := client.ListCaptures(ctx, connect.NewRequest(&uiv1.ListCapturesRequest{GoalId: "goal-404"})); connect.CodeOf(err) != connect.CodeNotFound {
		t.Errorf("captures of an unknown goal = %v, want not_found", err)
	}

	// ゴールの集め方を組み込んでいなければ、ゴールを添えた一覧は空になる。
	plain := newFixtureWith(t, nil, func(c *httpapi.Config) { c.Snapshots.Captures = captures }).captureClient()
	list, err = plain.ListCaptures(ctx, connect.NewRequest(&uiv1.ListCapturesRequest{GoalId: string(id)}))
	if err != nil || len(list.Msg.GetCaptures()) != 0 {
		t.Errorf("captures of a goal without GoalCaptures = %v, %v, want none", list.Msg.GetCaptures(), err)
	}
}
