package usecasetest_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent/agentrpc"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent/agentrpc/agentrpctest"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent/agenttest"
	probefake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/probecatalog/fake"
	traceragent "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/agent"
	tracerfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/fake"
	filestore "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracestore/file"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

var errRefused = errors.New("refused to detach")

// stubbornBox は、追跡を外せないエージェント。ほかの操作は本物のエージェントがする。
type stubbornBox struct{ agent.API }

func (stubbornBox) DetachTrace(context.Context, agent.TraceID) error { return errRefused }

// 追跡を外すのに失敗しても、記録の停止は終わり、届いたイベントはすべてトレースに入り、すべて届いたかを確かめられないことが、捨てた
// 数の通知としてトレースに残る（#946）。エージェント、mTLS の通信、トレースの保存は本物で、イベントを起こす追跡の方式だけがフェイク。
func TestRecordTellsThatDetachFailed(t *testing.T) {
	const calls = 1000
	tests := []struct {
		name string
		box  func(agent.API) agent.API
		// cut は、記録を止める前に、エージェントとの通信を切るか。
		cut bool
	}{
		{"the agent cannot detach", func(a agent.API) agent.API { return stubbornBox{a} }, false},
		{"the connection is lost", func(a agent.API) agent.API { return a }, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := t.Context()
			tracer := tracerfake.New(agenttest.Process)
			box, process := agenttest.Start(t, tracer, nil)
			boxCreds, backendCreds := agentrpctest.Credentials(t)
			srv, err := agentrpc.NewServer(tt.box(box), boxCreds, agentrpc.ServerConfig{})
			if err != nil {
				t.Fatal(err)
			}
			client := agentrpctest.Dial(t, agentrpctest.Start(t, srv), backendCreds, 0)
			store, err := filestore.New(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			rec := newRecorder(t, usecase.RecorderConfig{
				Tracer: traceragent.New(map[domain.ComponentName]*agentrpc.Client{process.Component: client}),
				Probes: probefake.New(kcmProbes...), Rules: builtinRules(t), Store: store,
			})
			recording, err := rec.Start(ctx, deploymentHeader, []usecase.Target{{Process: process, Source: deploymentHeader.Source}})
			if err != nil {
				t.Fatal(err)
			}
			for i := range calls {
				tracer.Run(process, workqueueAdd(fmt.Sprintf("default/web-%d", i)))
			}
			if tt.cut {
				if err := srv.Close(); err != nil {
					t.Fatal(err)
				}
			}
			start := time.Now()
			tr, err := recording.Stop(ctx)
			if err == nil {
				t.Error("Stop = nil, want the error of the detach")
			}
			if d := time.Since(start); d > 20*time.Second {
				t.Errorf("Stop took %v", d)
			}
			if tr.Result == nil {
				t.Fatal("the trace is not finished")
			}
			if !tt.cut && len(tr.Steps) != calls {
				t.Errorf("got %d steps, want all of the %d events", len(tr.Steps), calls)
			}
			if len(tr.Losses) != 1 || tr.Losses[0].Lost.Component != process.Component || tr.Losses[0].Lost.Count != 1 {
				t.Errorf("losses = %+v, want one notice of %s", tr.Losses, process.Component)
			}
		})
	}
}
