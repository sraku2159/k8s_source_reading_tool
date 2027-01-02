package httpapi_test

import (
	"errors"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/httpapi"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
	uiv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1"
)

func TestGetOperationLog(t *testing.T) {
	now := time.Date(2027, 1, 2, 22, 0, 0, 0, time.UTC)
	log := usecase.NewOperationLog(func() time.Time { return now })
	f := newFixtureWith(t, nil, func(c *httpapi.Config) { c.Cluster.OperationLog = log })
	get := func() *uiv1.GetOperationLogResponse {
		t.Helper()
		resp, err := f.clusterClient().GetOperationLog(t.Context(), connect.NewRequest(&uiv1.GetOperationLogRequest{}))
		if err != nil {
			t.Fatal(err)
		}
		return resp.Msg
	}
	if got := get(); !proto.Equal(got, &uiv1.GetOperationLogResponse{}) {
		t.Errorf("before any operation: got %v, want empty", got)
	}

	if _, err := f.clusterClient().StartCluster(t.Context(), connect.NewRequest(&uiv1.StartClusterRequest{})); err != nil {
		t.Fatal(err)
	}
	<-f.cluster.started
	began := timestamppb.New(now)
	log.Step(usecase.ProgressEvent{Step: usecase.StepResolveSource, Target: "kubernetes", Status: usecase.StatusStarted})
	log.Output(domain.CommandOutput{Text: "git fetch \xfc"}) // UTF-8 でない文字が混ざっていても、ログを読める
	log.Output(domain.CommandOutput{Text: "Receiving objects:   0%", Transient: true, Phase: domain.PhaseReceiving, Percent: new(0)})
	now = now.Add(40 * time.Second)
	step := &uiv1.ClusterProgress{Step: "resolve-source", Target: "kubernetes", Status: "started"}
	want := &uiv1.GetOperationLogResponse{
		Operation: "start", Running: true,
		Step: &uiv1.OperationStep{
			Progress: step, Elapsed: durationpb.New(40 * time.Second),
			Output: &uiv1.CommandOutput{Text: "Receiving objects:   0%", Phase: "receiving", Percent: proto.Int32(0)}, Idle: durationpb.New(40 * time.Second),
		},
		Lines: []*uiv1.OperationLogLine{
			{Time: began, Entry: &uiv1.OperationLogLine_Progress{Progress: step}},
			{Time: began, Entry: &uiv1.OperationLogLine_Text{Text: "git fetch \uFFFD"}},
		},
	}
	if got := get(); !proto.Equal(got, want) {
		t.Errorf("in the start: got %v, want %v", got, want)
	}
}

func TestGetOperationLogHasTheDownloadsOfTheHistory(t *testing.T) {
	histories := &usecase.HistoryDownloads{}
	f := newFixtureWith(t, nil, func(c *httpapi.Config) { c.Cluster.Histories = histories })
	retryAt := time.Date(2027, 1, 2, 22, 0, 0, 0, time.UTC)
	histories.Report(domain.HistoryDownload{Location: "e", State: domain.HistoryRetrying, Error: "no route", RetryAt: retryAt})
	histories.Report(domain.HistoryDownload{Location: "k", State: domain.HistoryDownloading, Output: &domain.CommandOutput{Text: "Receiving objects:  45%", Phase: domain.PhaseReceiving, Percent: new(45)}})
	resp, err := f.clusterClient().GetOperationLog(t.Context(), connect.NewRequest(&uiv1.GetOperationLogRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	want := &uiv1.GetOperationLogResponse{Histories: []*uiv1.HistoryDownload{
		{Location: "e", State: "retrying", Error: "no route", RetryAt: timestamppb.New(retryAt)},
		{Location: "k", State: "downloading", Output: &uiv1.CommandOutput{Text: "Receiving objects:  45%", Phase: "receiving", Percent: proto.Int32(45)}},
	}}
	if !proto.Equal(resp.Msg, want) {
		t.Errorf("got %v, want %v", resp.Msg, want)
	}
}

// 操作の失敗は、終わったあともログに残る。
func TestFailedOperationStaysInTheLog(t *testing.T) {
	f := newFixture(t)
	f.cluster.stopErr = errors.New("boom")
	if _, err := f.clusterClient().StopCluster(t.Context(), connect.NewRequest(&uiv1.StopClusterRequest{})); err != nil {
		t.Fatal(err)
	}
	f.server.Wait()
	resp, err := f.clusterClient().GetOperationLog(t.Context(), connect.NewRequest(&uiv1.GetOperationLogRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	lines := resp.Msg.GetLines()
	if resp.Msg.GetRunning() || resp.Msg.GetOperation() != "stop" || len(lines) != 1 || lines[0].GetProgress().GetError() != "boom" {
		t.Errorf("got %v, want the finished stop with its failure", resp.Msg)
	}
}
