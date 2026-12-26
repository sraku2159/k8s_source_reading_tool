package main

import (
	"errors"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/laststart"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
	commonv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/common/v1"
	uiv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1"
	"github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1/uiv1connect"
)

// 同じ作業用のディレクトリでバックエンドを作り直すと、前のバックエンドの最後の起動が ListSources に出て、同じソースでビルドし直せる。
func TestLastStartReachesTheNextBackend(t *testing.T) {
	const ref = "last-start"
	fakeRepository().Commit(domain.Commit{Hash: "1a57", Subject: "for the last start"}, map[string]string{".go-version": "1.26.2\n"}, ref)
	at := &commonv1.SourceSpec{Location: "fake", Ref: ref}
	workDir := t.TempDir()
	client := func() uiv1connect.ClusterServiceClient {
		base := startAppWith(t, options{workDir: workDir, use: useFakes()})
		return uiv1connect.NewClusterServiceClient(http.DefaultClient, base+"/api")
	}
	if _, err := client().StartCluster(t.Context(), connect.NewRequest(&uiv1.StartClusterRequest{
		Pins: map[string]*commonv1.SourceSpec{"kubernetes": at, "etcd": at},
	})); err != nil {
		t.Fatal(err)
	}
	file := string(lastStartFile(Env{WorkDir: workDir}))
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if _, err := os.Stat(file); err == nil {
			break
		} else if !errors.Is(err, fs.ErrNotExist) || time.Now().After(deadline) {
			t.Fatalf("the last start was not saved: %v", err)
		}
	}
	next := client()
	resp, err := next.ListSources(t.Context(), connect.NewRequest(&uiv1.ListSourcesRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	if n := len(resp.Msg.GetLastStarted()); n == 0 || len(resp.Msg.GetSources()) != n || len(resp.Msg.GetNotRestored()) != 0 || resp.Msg.GetLastLaunchMode() != uiv1.LaunchMode_LAUNCH_MODE_FITTED {
		t.Errorf("ListSources = %v, want the last start of the other backend", resp.Msg)
	}
	if _, err := next.RebuildComponent(t.Context(), connect.NewRequest(&uiv1.RebuildComponentRequest{Component: "kube-scheduler"})); err != nil {
		t.Errorf("RebuildComponent: %v", err)
	}
}

// 残せなければ、エラーを返し、ログにも書く。
func TestSaveLastStartLogsTheFailure(t *testing.T) {
	var log strings.Builder
	save := saveLastStart(laststart.File(t.TempDir()), slog.New(slog.NewTextHandler(&log, nil)))
	if err := save(usecase.LastStart{}); err == nil {
		t.Error("saving over a directory succeeded")
	}
	if !strings.Contains(log.String(), "last start") {
		t.Errorf("log = %q, want the failure", log.String())
	}
}
