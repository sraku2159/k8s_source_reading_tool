package httpapi_test

import (
	"testing"

	"connectrpc.com/connect"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/httpapi"
	snapshotfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/snapshots/fake"
	tracestorefake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracestore/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	coreport "github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
	uiv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1"
	"github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1/uiv1connect"
)

func (f *fixture) snapshotClient() uiv1connect.SnapshotServiceClient {
	return uiv1connect.NewSnapshotServiceClient(f.httpClient(), f.srv.URL+httpapi.APIPrefix)
}

type targets []usecase.Target

func (t targets) Targets() []usecase.Target { return t }

type recordingTrace domain.TraceID

func (r recordingTrace) Current() (domain.TraceID, bool) { return domain.TraceID(r), r != "" }

// snapshotsAPI は、取るユースケースと目録を1つにした httpapi.Snapshots（cmd/kaidoku-dev の組み立てと同じ形）。
type snapshotsAPI struct {
	*usecase.Snapshotting
	coreport.SnapshotStore
}

// スナップショットは、取ると目録に並び、記録の途中ならトレースの ID を返し、消すと目録から除かれる。
func TestSnapshotService(t *testing.T) {
	etcd := domain.Process{Component: "etcd", PID: 10}
	apiserver := domain.Process{Component: "kube-apiserver", PID: 20}
	snapshots := snapshotfake.New(snapshotfake.Process{Process: etcd}, snapshotfake.Process{Process: apiserver})
	marks := tracestorefake.New()
	id, err := marks.Create(t.Context(), deploymentHeader("web", "aaa", traceStart))
	if err != nil {
		t.Fatal(err)
	}
	f := newFixtureWith(t, nil, func(c *httpapi.Config) {
		taking, err := usecase.NewSnapshotting(usecase.SnapshottingConfig{
			Snapshots: snapshots, Targets: targets{{Process: etcd}, {Process: apiserver}}, Traces: marks, Current: recordingTrace(id),
		})
		if err != nil {
			t.Fatal(err)
		}
		c.Snapshots = snapshotsAPI{Snapshotting: taking, SnapshotStore: snapshots}
	})
	client := f.snapshotClient()
	ctx := t.Context()

	taken, err := client.TakeSnapshot(ctx, connect.NewRequest(&uiv1.TakeSnapshotRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	snap := taken.Msg.GetSnapshot()
	if snap.GetId() == "" || snap.GetTakenAt() == nil || snap.GetPaused() == nil || len(snap.GetDumps()) != 2 ||
		snap.GetDumps()[0].GetComponent() != "etcd" || snap.GetDumps()[0].GetPid() != 10 {
		t.Errorf("snapshot = %v, want dumps of etcd and kube-apiserver", snap)
	}
	if taken.Msg.GetTraceId() != string(id) {
		t.Errorf("trace_id = %q, want %q", taken.Msg.GetTraceId(), id)
	}
	tr, err := marks.Get(ctx, domain.TraceID(taken.Msg.GetTraceId()))
	if err != nil {
		t.Fatal(err)
	}
	if len(tr.Snapshots) != 1 || string(tr.Snapshots[0].ID) != snap.GetId() {
		t.Errorf("trace marks = %+v, want the snapshot %s", tr.Snapshots, snap.GetId())
	}

	list, err := client.ListSnapshots(ctx, connect.NewRequest(&uiv1.ListSnapshotsRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	if got := list.Msg.GetSnapshots(); len(got) != 1 || got[0].GetId() != snap.GetId() {
		t.Errorf("ListSnapshots = %v, want [%s]", got, snap.GetId())
	}
	if _, err := client.DeleteSnapshot(ctx, connect.NewRequest(&uiv1.DeleteSnapshotRequest{Id: snap.GetId()})); err != nil {
		t.Fatal(err)
	}
	list, err = client.ListSnapshots(ctx, connect.NewRequest(&uiv1.ListSnapshotsRequest{}))
	if err != nil || len(list.Msg.GetSnapshots()) != 0 {
		t.Errorf("ListSnapshots after delete = %v, %v, want empty", list, err)
	}
	if _, err := client.DeleteSnapshot(ctx, connect.NewRequest(&uiv1.DeleteSnapshotRequest{Id: snap.GetId()})); connect.CodeOf(err) != connect.CodeNotFound {
		t.Errorf("second DeleteSnapshot = %v, want not_found", err)
	}
	if _, err := client.DeleteSnapshot(ctx, connect.NewRequest(&uiv1.DeleteSnapshotRequest{})); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("DeleteSnapshot without id = %v, want invalid_argument", err)
	}
}

// 動いているコンポーネントがなければ、取る操作は failed_precondition。
func TestTakeSnapshotWithoutRunningComponents(t *testing.T) {
	snapshots := snapshotfake.New()
	f := newFixtureWith(t, nil, func(c *httpapi.Config) {
		taking, err := usecase.NewSnapshotting(usecase.SnapshottingConfig{Snapshots: snapshots, Targets: targets{}})
		if err != nil {
			t.Fatal(err)
		}
		c.Snapshots = snapshotsAPI{Snapshotting: taking, SnapshotStore: snapshots}
	})
	if _, err := f.snapshotClient().TakeSnapshot(t.Context(), connect.NewRequest(&uiv1.TakeSnapshotRequest{})); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("TakeSnapshot = %v, want failed_precondition", err)
	}
}

// スナップショットの操作がなければ、取ると消すは failed_precondition、一覧は空。
func TestSnapshotServiceNotConfigured(t *testing.T) {
	client := newFixture(t).snapshotClient()
	ctx := t.Context()
	if _, err := client.TakeSnapshot(ctx, connect.NewRequest(&uiv1.TakeSnapshotRequest{})); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("TakeSnapshot = %v, want failed_precondition", err)
	}
	if _, err := client.DeleteSnapshot(ctx, connect.NewRequest(&uiv1.DeleteSnapshotRequest{Id: "s1"})); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("DeleteSnapshot = %v, want failed_precondition", err)
	}
	list, err := client.ListSnapshots(ctx, connect.NewRequest(&uiv1.ListSnapshotsRequest{}))
	if err != nil || len(list.Msg.GetSnapshots()) != 0 {
		t.Errorf("ListSnapshots = %v, %v, want empty", list, err)
	}
}
