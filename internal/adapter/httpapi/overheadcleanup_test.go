package httpapi_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/httpapi"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/kubeclient/kubeclienttest"
	kubesubmitter "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/objectsubmitter/kubernetes"
	watcherfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/objectwatcher/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	coreport "github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
	uiv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1"
)

// noRecording は、追跡ありの回に進まない測定に渡す usecase.OverheadRecording。
type noRecording struct{ usecase.OverheadRecording }

func (noRecording) Current() (domain.TraceID, bool) { return "", false }

// signaling は、送ったあとで sent に知らせる送信先。
type signaling struct {
	coreport.ObjectSubmitter
	sent chan domain.Operation
}

func (s signaling) Submit(ctx context.Context, obj domain.Object, op domain.Operation) (domain.SubmitResult, error) {
	res, err := s.ObjectSubmitter.Submit(ctx, obj, op)
	s.sent <- op
	return res, err
}

// 測定が途中で失敗しても、バックエンドを終えて取り消されても、測るために作ったオブジェクトを消すので、同じ名前でもう一度測れる。
// 本物の送信先を HTTP のサーバーにつないで確かめる。変更を知らせるところだけは、落ち着かないクラスタの代わりに、何も流さない
// フェイクを使う。
func TestMeasureOverheadRemovesWhatItMadeWhenItFails(t *testing.T) {
	const manifest = "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: web\n  namespace: default\n"
	left := domain.Object{GVK: kubeclienttest.ConfigMap, Namespace: "default", Name: "untraced-1-web"}
	for name, tc := range map[string]struct {
		limit  time.Duration
		cancel bool
		want   string
	}{
		"does not settle": {limit: 50 * time.Millisecond, want: "no related change"},
		"canceled":        {limit: time.Minute, cancel: true, want: context.Canceled.Error()},
	} {
		t.Run(name, func(t *testing.T) {
			submitter, err := kubesubmitter.NewSubmitter(kubesubmitter.Config{Kubeconfig: kubeclienttest.NewFakeAPIServer(t).Kubeconfig(t)})
			if err != nil {
				t.Fatal(err)
			}
			sent := make(chan domain.Operation, 8)
			meter, err := usecase.NewOverheadMeter(usecase.OverheadConfig{
				Submitter: signaling{submitter, sent}, Watcher: watcherfake.New(nil), Recording: noRecording{}, Settle: time.Millisecond, Limit: tc.limit,
			})
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			f := newFixtureWith(t, nil, withOverhead(meter), func(c *httpapi.Config) { c.Context = ctx })
			client := f.traceClient()
			if _, err := client.MeasureOverhead(t.Context(), connect.NewRequest(&uiv1.MeasureOverheadRequest{Manifest: manifest, Runs: 1})); err != nil {
				t.Fatal(err)
			}
			if op := <-sent; op != domain.OperationCreate {
				t.Fatalf("the first submission is %s, want create", op)
			}
			if tc.cancel {
				cancel()
			}
			res := waitOverhead(t, client, uiv1.OverheadMeasurementState_OVERHEAD_MEASUREMENT_STATE_FAILED)
			if !strings.Contains(res.GetError(), tc.want) || strings.Contains(res.GetError(), "may be left") {
				t.Errorf("error = %q, want only %q", res.GetError(), tc.want)
			}
			if _, err := submitter.Submit(t.Context(), left, domain.OperationCreate); err != nil {
				t.Errorf("create %s again = %v, want it gone", left.Name, err)
			}
		})
	}
}
