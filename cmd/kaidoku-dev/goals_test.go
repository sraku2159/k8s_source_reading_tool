package main

import (
	"net/http"
	"testing"

	"connectrpc.com/connect"

	uiv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1"
	"github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1/uiv1connect"
)

// 指定がなければゴールの置き場はファイル（goalstore/file）で、API の GoalService から作ったゴールが一覧に出る。
func TestAppServesGoals(t *testing.T) {
	if got, err := goalStores.defaultName(); err != nil || got != "file" {
		t.Errorf("default goalstore = %q, %v; want file", got, err)
	}
	client := uiv1connect.NewGoalServiceClient(http.DefaultClient, startApp(t, nil)+"/api")
	ctx := t.Context()
	created, err := client.CreateGoal(ctx, connect.NewRequest(&uiv1.CreateGoalRequest{Goal: &uiv1.Goal{Title: "Pod ができるまで"}}))
	if err != nil {
		t.Fatal(err)
	}
	list, err := client.ListGoals(ctx, connect.NewRequest(&uiv1.ListGoalsRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	if gs := list.Msg.GetGoals(); len(gs) != 1 || gs[0].GetId() != created.Msg.GetId() || gs[0].GetTitle() != "Pod ができるまで" {
		t.Errorf("ListGoals = %v, want the created goal %s", gs, created.Msg.GetId())
	}
}
