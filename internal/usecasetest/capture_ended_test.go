package usecasetest_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent"
	capturesagent "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/captures/agent"
	probefake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/probecatalog/fake"
	tracerfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/fake"
	storefake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracestore/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

// slowCaptureBox は、最初のアタッチを外すとき、もう取ったスナップショットの保存に saving だけかかるエージェント。エージェントと同じく、
// 外し始めたら ID を忘れ、呼び出し側が待つのをやめても保存は続ける。detachErr があれば、最初のデタッチはそれを返し、保存したことは届かない。
type slowCaptureBox struct {
	capturesagent.Agent
	saving    time.Duration
	detachErr error

	mu       sync.Mutex
	attached int
	sessions map[agent.CaptureSessionID]chan domain.CaptureEvent
}

func (b *slowCaptureBox) AttachCapture(context.Context, domain.Process) (agent.CaptureSessionID, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.attached++
	id := agent.CaptureSessionID(fmt.Sprint(b.attached))
	b.sessions[id] = make(chan domain.CaptureEvent, 1)
	return id, nil
}

func (b *slowCaptureBox) SetCapturePlan(context.Context, agent.CaptureSessionID, domain.CapturePlan) error {
	return nil
}

func (b *slowCaptureBox) ListCaptures(context.Context) ([]domain.Capture, error) { return nil, nil }

func (b *slowCaptureBox) CaptureEvents(_ context.Context, id agent.CaptureSessionID) (agent.Feed[domain.CaptureEvent], error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return agent.Feed[domain.CaptureEvent]{C: b.sessions[id]}, nil
}

func (b *slowCaptureBox) DetachCapture(ctx context.Context, id agent.CaptureSessionID) error {
	b.mu.Lock()
	events, ok := b.sessions[id]
	delete(b.sessions, id)
	b.mu.Unlock()
	switch {
	case !ok:
		return fmt.Errorf("capture session %q: %w", id, domain.ErrNotFound)
	case id != "1":
		close(events)
		return nil
	case b.detachErr != nil:
		return b.detachErr
	}
	saved := make(chan struct{})
	go func() {
		defer close(saved)
		time.Sleep(b.saving)
		events <- domain.CaptureEvent{Kind: domain.CaptureTaken, At: time.Now(), Capture: domain.Capture{
			ID: "late", Component: kcm, PID: kcmProcess.PID, Function: fnSyncDeployment, Goroutine: 7, At: time.Now(),
		}}
		close(events)
	}()
	select {
	case <-saved:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// 起動し直しのときに、終わったプロセスのスナップショットの保存が待つ上限（5秒）までに終わらなくても、起動し直しは先に進み、あとから
// 保存されたスナップショットもトレースに残る。外せなくて、届いたか分からないときは、記録を終えるときのエラーで知らせる。
func TestCaptureSavedAfterTheRestartIsMarked(t *testing.T) {
	broken := errors.New("the agent did not answer")
	for _, tt := range []struct {
		name string
		box  *slowCaptureBox
		want []domain.CaptureID
		err  error
	}{
		{"saved soon", &slowCaptureBox{saving: time.Second}, []domain.CaptureID{"late"}, nil},
		{"saved after the limit", &slowCaptureBox{saving: 20 * time.Second}, []domain.CaptureID{"late"}, nil},
		{"unknown", &slowCaptureBox{detachErr: broken}, nil, broken},
	} {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				tt.box.sessions = map[agent.CaptureSessionID]chan domain.CaptureEvent{}
				detailed := usecase.NewDetailedFunctions()
				if err := detailed.Set(t.Context(), domain.DetailedFunction{Component: kcm, Function: fnSyncDeployment, Limit: 3}); err != nil {
					t.Fatal(err)
				}
				tracing, err := usecase.NewTracing(usecase.TracingConfig{
					Recorder: newRecorder(t, usecase.RecorderConfig{
						Tracer: tracerfake.New(kcmProcess, restartedKCM), Probes: probefake.New(kcmProbes...), Rules: builtinRules(t), Store: storefake.New(),
						Captures: capturesagent.New(map[domain.ComponentName]*slowCaptureBox{kcm: tt.box}), DetailedFunctions: detailed,
					}),
					Targets:     fixedTargets{{Process: kcmProcess, Source: deploymentHeader.Source}},
					QuietPeriod: time.Hour, MaxDuration: time.Hour,
				})
				if err != nil {
					t.Fatal(err)
				}
				if _, err := tracing.Start(t.Context(), deploymentHeader); err != nil {
					t.Fatal(err)
				}
				restarting := time.Now()
				if err := tracing.Starting(t.Context(), usecase.Launch{Target: usecase.Target{Process: restartedKCM, Source: deploymentHeader.Source}, Again: true}); err != nil {
					t.Fatal(err)
				}
				if waited := time.Since(restarting); waited > 5*time.Second {
					t.Errorf("the restart waited %v for the capture, want at most 5s", waited)
				}
				trace, err := tracing.Stop(t.Context())
				if !errors.Is(err, tt.err) {
					t.Errorf("Stop = %v, want %v", err, tt.err)
				}
				if trace.Result == nil {
					t.Fatal("the trace is not finished")
				}
				var got []domain.CaptureID
				for _, m := range trace.Result.Captures {
					got = append(got, m.Capture)
				}
				if fmt.Sprint(got) != fmt.Sprint(tt.want) {
					t.Errorf("captures %v, want %v", got, tt.want)
				}
			})
		})
	}
}
