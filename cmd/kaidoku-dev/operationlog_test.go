package main

import (
	"net/http"
	"slices"
	"testing"
	"time"

	"connectrpc.com/connect"

	commonv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/common/v1"
	uiv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1"
	"github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1/uiv1connect"
)

// 起動の途中で git がソースを取り込むときの出力が、操作のログとして API に届く。
func TestOperationLogHasTheOutputOfGit(t *testing.T) {
	location := t.TempDir() // リポジトリではないので、取り込みは失敗する
	use := useFakes()
	use["sourcefetcher"] = "git"
	cluster := uiv1connect.NewClusterServiceClient(http.DefaultClient, startApp(t, use)+"/api")
	if _, err := cluster.StartCluster(t.Context(), connect.NewRequest(&uiv1.StartClusterRequest{
		Pins: map[string]*commonv1.SourceSpec{"kubernetes": {Location: location, Ref: "main"}},
	})); err != nil {
		t.Fatal(err)
	}
	var lines []*uiv1.OperationLogLine
	for range 200 {
		resp, err := cluster.GetOperationLog(t.Context(), connect.NewRequest(&uiv1.GetOperationLogRequest{}))
		if err != nil {
			t.Fatal(err)
		}
		if lines = resp.Msg.GetLines(); !resp.Msg.GetRunning() {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	started := slices.IndexFunc(lines, func(l *uiv1.OperationLogLine) bool {
		return l.GetProgress().GetStep() == "resolve-source" && l.GetProgress().GetStatus() == "started"
	})
	fetched := slices.IndexFunc(lines, func(l *uiv1.OperationLogLine) bool { return l.GetText() == "git fetch "+location })
	failed := slices.IndexFunc(lines, func(l *uiv1.OperationLogLine) bool { return l.GetProgress().GetStatus() == "failed" })
	if started < 0 || fetched < started || failed < fetched {
		t.Errorf("lines = %v, want the step, git fetch and the failure in this order", lines)
	}
}
