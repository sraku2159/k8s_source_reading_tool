package main

import (
	"context"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/httpapi"
	snapshotfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/snapshots/fake"
	tracestorefake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracestore/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

type fixedTargets []usecase.Target

func (t fixedTargets) Targets() []usecase.Target { return t }

type fixedRecording domain.TraceID

func (fixedRecording) Start(context.Context, domain.SubmittedObject) (domain.TraceID, error) {
	return "", nil
}
func (fixedRecording) Stop(context.Context) (domain.TraceID, error)          { return "", nil }
func (fixedRecording) SubmissionFailed(domain.TraceID, domain.SubmitFailure) {}
func (fixedRecording) StopTrace(context.Context, domain.TraceID) error       { return nil }
func (fixedRecording) RecordStart(ctx context.Context, _ domain.ComponentName, run func(context.Context) error) error {
	return run(ctx)
}
func (r fixedRecording) Current() (domain.TraceID, bool) { return domain.TraceID(r), true }
func (r fixedRecording) CurrentRecording() (usecase.CurrentRecording, bool) {
	return usecase.CurrentRecording{ID: domain.TraceID(r)}, true
}
func (fixedRecording) LastEnded() (usecase.EndedRecording, bool) {
	return usecase.EndedRecording{}, false
}

// スナップショットを取る実装がなければ組み立てず、あれば取ったものが目録に並ぶ。記録があるときだけトレースにマークを足す。
func TestNewSnapshots(t *testing.T) {
	ctx := t.Context()
	if got, err := newSnapshots(nil, fixedTargets{}, nil, nil, nil); got != nil || err != nil {
		t.Errorf("newSnapshots(nil) = %v, %v, want nil, nil", got, err)
	}

	etcd := domain.Process{Component: "etcd", PID: 10}
	for _, tc := range []struct {
		name      string
		recording bool
		wantMarks int
	}{
		{name: "without recording"},
		{name: "while recording", recording: true, wantMarks: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			traces := tracestorefake.New()
			id, err := traces.Create(ctx, domain.TraceHeader{})
			if err != nil {
				t.Fatal(err)
			}
			var recording httpapi.Recording
			if tc.recording {
				recording = fixedRecording(id)
			}
			snapshots := snapshotfake.New(snapshotfake.Process{Process: etcd})
			s, err := newSnapshots(snapshots, fixedTargets{{Process: etcd}}, traces, recording, nil)
			if err != nil {
				t.Fatal(err)
			}
			taken, err := s.Take(ctx, "")
			if err != nil {
				t.Fatal(err)
			}
			list, err := s.List(ctx, "")
			if err != nil || len(list) != 1 || list[0].ID != taken.Snapshot.ID {
				t.Errorf("List = %v, %v, want [%s]", list, err, taken.Snapshot.ID)
			}
			tr, err := traces.Get(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			if len(tr.Snapshots) != tc.wantMarks {
				t.Errorf("marks = %+v, want %d", tr.Snapshots, tc.wantMarks)
			}
			if err := s.Delete(ctx, taken.Snapshot.ID); err != nil {
				t.Errorf("Delete = %v", err)
			}
		})
	}
}
