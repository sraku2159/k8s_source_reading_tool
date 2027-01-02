package main

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"connectrpc.com/connect"

	uiv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1"
	"github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1/uiv1connect"
)

// 指定がなければゴールの保存先はファイル（goalstore/file）で、API の GoalService から作ったゴールが一覧に出る。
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

// 起動すると、前のバージョンのツールがゴールの中に保存したメモが、独立したメモとして読める。起動し直しても、2件にならない。
func TestAppMovesTheNotesInGoals(t *testing.T) {
	workDir := t.TempDir()
	dir := filepath.Join(workDir, "goals", "goal-1")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	saved := `{"format": "kaidoku-dev/goal", "version": 1, "id": "goal-1", "title": "だれが増やすか", "note": "controller が増やす",
  "createdAt": "2026-12-22T10:00:00Z", "updatedAt": "2026-12-22T10:00:00Z", "seq": "1"}`
	if err := os.WriteFile(filepath.Join(dir, "goal.json"), []byte(saved), 0o600); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		client := uiv1connect.NewNoteServiceClient(http.DefaultClient, startAppWith(t, options{workDir: workDir})+"/api")
		res, err := client.ListNotes(t.Context(), connect.NewRequest(&uiv1.ListNotesRequest{}))
		if err != nil {
			t.Fatal(err)
		}
		if ns := res.Msg.GetNotes(); len(ns) != 1 || ns[0].GetBody() != "controller が増やす" || ns[0].GetLinks()[0].GetGoal().GetGoalId() != "goal-1" {
			t.Errorf("ListNotes = %v, want the note of goal-1", ns)
		}
	}
}
