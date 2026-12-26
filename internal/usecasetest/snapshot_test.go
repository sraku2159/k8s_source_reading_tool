package usecasetest_test

import (
	"context"
	"errors"
	"testing"

	snapshotfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/snapshots/fake"
	storefake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracestore/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

// currentTrace は、決まったトレースを記録の途中として返す。空なら記録していない。
type currentTrace domain.TraceID

func (c currentTrace) Current() (domain.TraceID, bool) { return domain.TraceID(c), c != "" }

// failingMarks は、マークを足すと err を返す保存先。
type failingMarks struct {
	port.TraceStore
	err error
}

func (f failingMarks) AppendSnapshot(context.Context, domain.TraceID, domain.SnapshotMark) error {
	return f.err
}

// スナップショットは、動いているすべてのコンポーネントを1度に取り、記録の途中ならそのトレースにマークを足す。
func TestSnapshottingTake(t *testing.T) {
	etcd := domain.Process{Component: "etcd", PID: 10}
	apiserver := domain.Process{Component: "kube-apiserver", PID: 20}
	targets := fixedTargets{{Process: etcd}, {Process: apiserver}}
	boom := errors.New("disk full")
	cases := []struct {
		name      string
		targets   fixedTargets
		running   []domain.Process
		recording bool
		finished  bool
		markErr   error
		wantErr   error
		wantSnap  bool
		wantMark  bool
	}{
		{name: "not recording", targets: targets, running: []domain.Process{etcd, apiserver}, wantSnap: true},
		{name: "recording", targets: targets, running: []domain.Process{etcd, apiserver}, recording: true, wantSnap: true, wantMark: true},
		{name: "trace finished meanwhile", targets: targets, running: []domain.Process{etcd, apiserver}, recording: true, finished: true, wantSnap: true},
		{name: "mark fails", targets: targets, running: []domain.Process{etcd, apiserver}, recording: true, markErr: boom, wantErr: boom, wantSnap: true},
		{name: "no running components", recording: true, wantErr: domain.ErrNotReady},
		{name: "a process is gone", targets: targets, running: []domain.Process{etcd}, recording: true, wantErr: domain.ErrNotFound},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ctx := t.Context()
			var processes []snapshotfake.Process
			for _, p := range c.running {
				processes = append(processes, snapshotfake.Process{Process: p})
			}
			snapshots := snapshotfake.New(processes...)
			store := storefake.New()
			id, err := store.Create(ctx, deploymentHeader)
			if err != nil {
				t.Fatal(err)
			}
			if c.finished {
				if err := store.Finish(ctx, id, domain.TraceResult{FinishedAt: deploymentHeader.StartedAt}); err != nil {
					t.Fatal(err)
				}
			}
			var traces port.TraceStore = store
			if c.markErr != nil {
				traces = failingMarks{TraceStore: store, err: c.markErr}
			}
			var current currentTrace
			if c.recording {
				current = currentTrace(id)
			}
			s, err := usecase.NewSnapshotting(usecase.SnapshottingConfig{Snapshots: snapshots, Targets: c.targets, Traces: traces, Current: current})
			if err != nil {
				t.Fatal(err)
			}

			got, err := s.Take(ctx, "")
			if !errors.Is(err, c.wantErr) || (c.wantErr == nil) != (err == nil) {
				t.Fatalf("Take error = %v, want %v", err, c.wantErr)
			}
			if (got.Snapshot.ID != "") != c.wantSnap {
				t.Fatalf("snapshot = %+v, want one: %v", got.Snapshot, c.wantSnap)
			}
			if c.wantSnap {
				if err := got.Snapshot.Validate(); err != nil {
					t.Errorf("snapshot is invalid: %v", err)
				}
				if len(got.Snapshot.Dumps) != len(c.targets) {
					t.Errorf("dumps = %d, want one per running component (%d)", len(got.Snapshot.Dumps), len(c.targets))
				}
			}
			for _, p := range c.running {
				if !snapshots.Running(p) {
					t.Errorf("%s is left stopped", p.Component)
				}
			}
			tr, err := store.Get(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			if c.wantMark {
				want := domain.SnapshotMark{ID: got.Snapshot.ID, TakenAt: got.Snapshot.TakenAt}
				if got.Trace != id || len(tr.Snapshots) != 1 || tr.Snapshots[0] != want {
					t.Errorf("trace %q marks = %+v, want [%+v] on %q", got.Trace, tr.Snapshots, want, id)
				}
			} else if got.Trace != "" || len(tr.Snapshots) != 0 {
				t.Errorf("trace %q marks = %+v, want none", got.Trace, tr.Snapshots)
			}
		})
	}
}

func TestNewSnapshottingErrors(t *testing.T) {
	if _, err := usecase.NewSnapshotting(usecase.SnapshottingConfig{Targets: fixedTargets{}}); err == nil {
		t.Error("NewSnapshotting without Snapshots succeeded")
	}
	if _, err := usecase.NewSnapshotting(usecase.SnapshottingConfig{Snapshots: snapshotfake.New()}); err == nil {
		t.Error("NewSnapshotting without Targets succeeded")
	}
}
