package httpapi_test

import (
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	goalstorefake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/goalstore/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/httpapi"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
	uiv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1"
	"github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1/uiv1connect"
)

func (f *fixture) goalClient() uiv1connect.GoalServiceClient {
	return uiv1connect.NewGoalServiceClient(f.httpClient(), f.srv.URL+httpapi.APIPrefix)
}

// newGoalClient は、偽の置き場の上の usecase.Goals を持つ API の GoalService を返す。時刻はいつも now。
func newGoalClient(t *testing.T, now time.Time) uiv1connect.GoalServiceClient {
	t.Helper()
	store := goalstorefake.New()
	store.Now = func() time.Time { return now }
	goals, err := usecase.NewGoals(usecase.GoalsConfig{Store: store, Now: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	return newFixtureWith(t, nil, func(c *httpapi.Config) { c.Goals = goals }).goalClient()
}

// 作ったゴールが、すべての項目を保ったまま読め、一覧に出て、閉じて書き換えられ、消せる。
func TestGoalService(t *testing.T) {
	now := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	client := newGoalClient(t, now)
	ctx := t.Context()

	goal := &uiv1.Goal{
		Id: "ignored", Title: "Deployment から Pod ができるまで", Object: "kind: Deployment\n",
		Subgoals:    []*uiv1.GoalSubgoal{{Title: "ReplicaSet を作るところ", Done: true, Note: "syncDeployment"}},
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
	if _, err := client.UpdateGoal(ctx, connect.NewRequest(&uiv1.UpdateGoalRequest{Goal: closing})); err != nil {
		t.Fatal(err)
	}
	got, err = client.GetGoal(ctx, connect.NewRequest(&uiv1.GetGoalRequest{Id: id}))
	if err != nil {
		t.Fatal(err)
	}
	closing.ClosedAt = timestamppb.New(now)
	if !proto.Equal(got.Msg.GetGoal(), closing) {
		t.Errorf("GetGoal after closing = %v, want %v", got.Msg.GetGoal(), closing)
	}

	if _, err := client.DeleteGoal(ctx, connect.NewRequest(&uiv1.DeleteGoalRequest{Id: id})); err != nil {
		t.Fatal(err)
	}
	if _, err := client.GetGoal(ctx, connect.NewRequest(&uiv1.GetGoalRequest{Id: id})); connect.CodeOf(err) != connect.CodeNotFound {
		t.Errorf("GetGoal after DeleteGoal: err = %v, want not_found", err)
	}
}

// 指定の誤りと、知らない ID は、その種類の code で返る。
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
			_, err := client.UpdateGoal(ctx, connect.NewRequest(&uiv1.UpdateGoalRequest{Goal: &uiv1.Goal{Title: "t"}}))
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
			_, err := client.UpdateGoal(ctx, connect.NewRequest(&uiv1.UpdateGoalRequest{Goal: &uiv1.Goal{Id: "nope", Title: "t"}}))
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

// ゴールの置き場がなければ、GoalService は failed_precondition を返す。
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
