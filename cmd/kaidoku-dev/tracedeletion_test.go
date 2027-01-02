package main

import (
	"net/http"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"connectrpc.com/connect"

	tracestorefile "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracestore/file"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	uiv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1"
	"github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1/uiv1connect"
)

// デフォルトの保存先（ファイル）のトレースを、API で確かめてから消す。ゴールに結んだものと、記録を終えていないものは残る。
func TestAppDeletesTraces(t *testing.T) {
	ctx := t.Context()
	workDir := t.TempDir()
	store, err := tracestorefile.New(filepath.Join(workDir, "traces"))
	if err != nil {
		t.Fatal(err)
	}
	day := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	create := func(hour int, finish bool) string {
		t.Helper()
		id, err := store.Create(ctx, domain.TraceHeader{StartedAt: day.Add(time.Duration(hour) * time.Hour)})
		if err != nil {
			t.Fatal(err)
		}
		if finish {
			if err := store.Finish(ctx, id, domain.TraceResult{}); err != nil {
				t.Fatal(err)
			}
		}
		return string(id)
	}
	base := startAppWith(t, options{workDir: workDir}) + "/api"
	linked, free, unfinished := create(0, true), create(1, true), create(2, false)
	goals := uiv1connect.NewGoalServiceClient(http.DefaultClient, base)
	if _, err := goals.CreateGoal(ctx, connect.NewRequest(&uiv1.CreateGoalRequest{Goal: &uiv1.Goal{Title: "Pod ができるまで", Traces: []string{linked}}})); err != nil {
		t.Fatal(err)
	}
	traces := uiv1connect.NewTraceServiceClient(http.DefaultClient, base)

	p, err := traces.PreviewTraceDeletion(ctx, connect.NewRequest(&uiv1.PreviewTraceDeletionRequest{Ids: []string{linked, free, unfinished, "trace-404"}}))
	if err != nil {
		t.Fatal(err)
	}
	if got := p.Msg.GetDeletable(); !slices.Equal(got, []string{free}) {
		t.Errorf("deletable = %v, want [%s]", got, free)
	}
	kept := p.Msg.GetKept()
	if len(kept) != 2 || kept[0].GetId() != unfinished || kept[0].GetReason() != uiv1.TraceKeepReason_TRACE_KEEP_REASON_UNFINISHED ||
		kept[1].GetId() != linked || kept[1].GetReason() != uiv1.TraceKeepReason_TRACE_KEEP_REASON_LINKED || !slices.Equal(kept[1].GetGoalTitles(), []string{"Pod ができるまで"}) {
		t.Errorf("kept = %v, want %s (unfinished) and %s (linked)", kept, unfinished, linked)
	}
	for _, tt := range []struct {
		id   string
		want connect.Code
	}{{"", connect.CodeInvalidArgument}, {"trace-404", connect.CodeNotFound}, {linked, connect.CodeAborted}, {unfinished, connect.CodeFailedPrecondition}, {free, 0}, {free, connect.CodeNotFound}} {
		_, err := traces.DeleteTrace(ctx, connect.NewRequest(&uiv1.DeleteTraceRequest{Id: tt.id}))
		if tt.want == 0 && err != nil || tt.want != 0 && connect.CodeOf(err) != tt.want {
			t.Errorf("DeleteTrace(%q) = %v, want %v", tt.id, err, tt.want)
		}
	}
	list, err := traces.ListTraces(ctx, connect.NewRequest(&uiv1.ListTracesRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	if got := list.Msg.GetTraces(); len(got) != 2 || got[0].GetId() != unfinished || got[1].GetId() != linked {
		t.Errorf("traces after deleting = %v, want %s and %s", got, unfinished, linked)
	}
	if _, err := traces.PreviewTraceDeletion(ctx, connect.NewRequest(&uiv1.PreviewTraceDeletionRequest{})); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("PreviewTraceDeletion(no ids) = %v, want invalid_argument", err)
	}
}
