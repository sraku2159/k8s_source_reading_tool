package httpapi_test

import (
	"context"
	"errors"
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

// evictedOf は、エラー err が運ぶ、記録の前に消したスナップショットの ID を返す。
func evictedOf(err error) string {
	var ce *connect.Error
	if !errors.As(err, &ce) {
		return ""
	}
	return ce.Meta().Get("Kaidoku-Evicted-Captures")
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

// 空きを作るために古いスナップショットを消したあとで、記録か送信に失敗しても、何を消したかをエラーで知らせる。
func TestFailureAfterEvictionTellsWhatWasEvicted(t *testing.T) {
	const manifest = "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: a\n"
	submit := func(f *fixture, evict bool) error {
		_, err := f.objectClient().SubmitObject(t.Context(), connect.NewRequest(&uiv1.SubmitObjectRequest{Operation: "create", Manifest: manifest, EvictCaptures: evict}))
		return err
	}
	start := func(f *fixture, evict bool) error {
		_, err := f.traceClient().StartRecording(t.Context(), connect.NewRequest(&uiv1.StartRecordingRequest{EvictCaptures: evict}))
		return err
	}
	for _, tc := range []struct {
		name     string
		startErr error
		do       func(*fixture, bool) error
	}{
		{"submission cannot start the recording", domain.ErrTracefsMissing, submit},
		{"submission is refused", nil, submit},
		{"recording cannot start", domain.ErrTracefsMissing, start},
	} {
		for _, evict := range []bool{true, false} {
			t.Run(tc.name+map[bool]string{true: "", false: " without eviction"}[evict], func(t *testing.T) {
				rec := &stubRecording{startErr: tc.startErr}
				f := newFixtureWith(t, rejecting("a", domain.ErrAlreadyExists), withRecording(rec),
					withCaptureSpace(&stubCaptureSpace{estimate: shortEstimate(), rec: rec}))
				err := tc.do(f, evict)
				if err == nil {
					t.Fatal("got no error")
				}
				if got, want := evictedOf(err), map[bool]string{true: "old", false: ""}[evict]; got != want {
					t.Errorf("evicted = %q (%v), want %q", got, err, want)
				}
			})
		}
	}
}
