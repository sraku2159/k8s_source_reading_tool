package httpapi_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"connectrpc.com/connect"

	goalstorefile "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/goalstore/file"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/httpapi"
	sourceeditsfile "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/sourceedits/file"
	tracestorefile "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracestore/file"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
	uiv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1"
)

// storedEdits は、保存先の kubernetes のバージョンを、どのコンポーネントのものとしても返す。
type storedEdits struct {
	httpapi.SourceEdits
	store *sourceeditsfile.Store
}

func (e storedEdits) List(ctx context.Context, _ domain.ComponentName) ([]domain.EditVersion, error) {
	return e.store.List(ctx, "kubernetes")
}

// ファイルに置いたゴール、トレース、書き換えのバージョンの1つが読めなくても、一覧の API は、読めたものと、読めなかったものの種類、ID、
// 場所、理由を返す。
func TestListsReturnWhatTheyCouldNotRead(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	goalStore, err := goalstorefile.New(filepath.Join(root, "goals"))
	must(err)
	goals, err := usecase.NewGoals(usecase.GoalsConfig{Store: goalStore})
	must(err)
	traces, err := tracestorefile.New(filepath.Join(root, "traces"))
	must(err)
	edits, err := sourceeditsfile.New(filepath.Join(root, "edits"))
	must(err)

	// どれも2つずつ作り、1つ目を壊す。
	var goalIDs, traceIDs, editIDs []string
	for _, name := range []string{"broken", "kept"} {
		g, err := goals.Create(ctx, usecase.GoalChange{Goal: domain.Goal{Title: name}})
		must(err)
		goalIDs = append(goalIDs, string(g))
		id, err := traces.Create(ctx, domain.TraceHeader{Object: domain.SubmittedObject{Name: name, Operation: domain.OperationCreate}})
		must(err)
		traceIDs = append(traceIDs, string(id))
		e, err := edits.Save(ctx, domain.EditVersion{
			Source: "kubernetes", Commit: "0123456789abcdef0123456789abcdef01234567", Author: domain.EditByHuman,
			Files: []domain.EditedFile{{Path: "main.go", Content: []byte(name)}},
		})
		must(err)
		editIDs = append(editIDs, string(e))
	}
	goalDir, traceDir := filepath.Join(root, "goals", goalIDs[0]), filepath.Join(root, "traces", traceIDs[0])
	editFile := filepath.Join(root, "edits", "kubernetes", "versions", editIDs[0]+".json")
	for _, path := range []string{filepath.Join(goalDir, "goal.json"), filepath.Join(traceDir, "meta.json"), editFile} {
		must(os.WriteFile(path, []byte("{"), 0o600))
	}

	f := newFixtureWith(t, nil, func(c *httpapi.Config) {
		c.Goals.Store, c.Recording.Traces, c.Sources.Edits = goals, traces, storedEdits{store: edits}
	})
	check := func(what string, got []string, want string, unreadable []*uiv1.Unreadable, kind, id, path string) {
		t.Helper()
		if len(got) != 1 || got[0] != want {
			t.Errorf("%s = %v, want [%s]", what, got, want)
		}
		if len(unreadable) != 1 || unreadable[0].GetKind() != kind || unreadable[0].GetId() != id || unreadable[0].GetPath() != path || unreadable[0].GetError() == "" {
			t.Errorf("%s: unreadable = %v, want the %s %s at %s with its reason", what, unreadable, kind, id, path)
		}
	}

	gs, err := f.goalClient().ListGoals(ctx, connect.NewRequest(&uiv1.ListGoalsRequest{}))
	must(err)
	check("ListGoals", idsOf(gs.Msg.GetGoals()), goalIDs[1], gs.Msg.GetUnreadable(), "goal", goalIDs[0], goalDir)
	ts, err := f.traceClient().ListTraces(ctx, connect.NewRequest(&uiv1.ListTracesRequest{}))
	must(err)
	check("ListTraces", idsOf(ts.Msg.GetTraces()), traceIDs[1], ts.Msg.GetUnreadable(), "trace", traceIDs[0], traceDir)
	es, err := f.sourceEditClient().ListSourceEdits(ctx, connect.NewRequest(&uiv1.ListSourceEditsRequest{Component: "kube-scheduler"}))
	must(err)
	check("ListSourceEdits", idsOf(es.Msg.GetEdits()), editIDs[1], es.Msg.GetUnreadable(), "edit", editIDs[0], editFile)
}

func idsOf[T interface{ GetId() string }](xs []T) []string {
	out := make([]string, len(xs))
	for i, x := range xs {
		out[i] = x.GetId()
	}
	return out
}
