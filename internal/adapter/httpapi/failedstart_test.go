package httpapi_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"connectrpc.com/connect"

	goalstorefile "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/goalstore/file"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/httpapi"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
	uiv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1"
)

// afterStart は、記録を始めた直後に then を呼ぶ httpapi.Recording。
type afterStart struct {
	httpapi.Recording
	then func()
}

func (a afterStart) Start(ctx context.Context, object domain.SubmittedObject) (domain.TraceID, error) {
	id, err := a.Recording.Start(ctx, object)
	a.then()
	return id, err
}

// 記録を始めたあと、トレースをゴールに足せなければ、始めた記録を終えてからエラーを返す。本物の Tracing と、ファイルに保存する
// ゴールで確かめる（ゴールは、あるかを確かめてから足すまでのあいだに、ほかのタブで消えたことにする）。
func TestStartRecordingEndsTheRecordingItCannotAddToTheGoal(t *testing.T) {
	s := newTracedSubmission(t, time.Hour, time.Hour)
	root := filepath.Join(t.TempDir(), "goals")
	store, err := goalstorefile.New(root)
	if err != nil {
		t.Fatal(err)
	}
	goals, err := usecase.NewGoals(usecase.GoalsConfig{Store: store})
	if err != nil {
		t.Fatal(err)
	}
	goal, err := goals.Create(t.Context(), usecase.GoalChange{Goal: domain.Goal{Title: "Pod ができるまで"}})
	if err != nil {
		t.Fatal(err)
	}
	rec := afterStart{tracingRecording{s.tracing}, func() {
		if err := os.RemoveAll(filepath.Join(root, string(goal))); err != nil {
			t.Error(err)
		}
	}}
	f := newFixtureWith(t, nil, withRecording(rec), func(c *httpapi.Config) { c.Goals.Store = goals })

	_, err = f.traceClient().StartRecording(t.Context(), connect.NewRequest(&uiv1.StartRecordingRequest{GoalId: string(goal)}))
	if connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("StartRecording = %v, want not_found of the goal", err)
	}
	if id, ok := s.tracing.Current(); ok {
		t.Fatalf("trace %s is still being recorded after StartRecording failed", id)
	}
	r := s.ended(t)
	if r.Reason != usecase.StopByStarter || r.Err != nil {
		t.Errorf("ended = %s (%v), want by-starter", r.Reason, r.Err)
	}
	if got, want := failedRecording(err), string(r.ID)+" ended"; got != want {
		t.Errorf("recording = %q, want %q", got, want)
	}
}
