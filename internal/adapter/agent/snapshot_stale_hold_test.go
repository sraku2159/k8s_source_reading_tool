package agent_test

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent/agenttest"
	debuggerfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/debugger/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// slowHoldDebugger は、最初の2回の HoldForDump を、unblock を閉じるまで待たせるデバッガ。始まったら entered を閉じる。
type slowHoldDebugger struct {
	port.Debugger
	calls   atomic.Int32
	entered [2]chan struct{}
	unblock [2]chan struct{}
}

func (d *slowHoldDebugger) Attach(ctx context.Context, p domain.Process) (port.DebugSession, error) {
	s, err := d.Debugger.Attach(ctx, p)
	if err != nil {
		return nil, err
	}
	return slowHoldSession{DebugSession: s, d: d}, nil
}

type slowHoldSession struct {
	port.DebugSession
	d *slowHoldDebugger
}

func (s slowHoldSession) HoldForDump(context.Context) (func(context.Context, string) error, func(), error) {
	if i := int(s.d.calls.Add(1)) - 1; i < 2 {
		close(s.d.entered[i])
		<-s.d.unblock[i]
	}
	return func(context.Context, string) error { return nil }, func() {}, nil
}

// デバッガが止めるのに時間がかかり、そのあいだに MaxFreeze が過ぎて次の1組が始まっていたら、遅れて止まった分は次の1組に入れず、
// 遅れた方の FreezeForSnapshot は「動かした」（domain.ErrNotReady）と返す。
func TestStaleHoldDoesNotJoinTheNextFreeze(t *testing.T) {
	d := &slowHoldDebugger{Debugger: debuggerfake.New(agenttest.Process)}
	for i := range 2 {
		d.entered[i], d.unblock[i] = make(chan struct{}), make(chan struct{})
	}
	f := debuggedFixture(t, 500*time.Millisecond, transports[0], d)
	var api agent.SnapshotAPI = f.agent
	ctx := t.Context()
	first := make(chan error, 1)
	go func() { first <- api.FreezeForSnapshot(ctx, []domain.Process{f.p}) }()
	<-d.entered[0]
	second := make(chan error, 1)
	go func() {
		for {
			err := api.FreezeForSnapshot(ctx, []domain.Process{f.p})
			if !errors.Is(err, domain.ErrAlreadyExists) {
				second <- err
				return
			}
			time.Sleep(time.Millisecond)
		}
	}()
	select {
	case <-d.entered[1]:
	case <-time.After(10 * time.Second):
		t.Fatal("the second freeze did not start")
	}
	close(d.unblock[0])
	err := <-first
	close(d.unblock[1])
	<-second
	if !errors.Is(err, domain.ErrNotReady) {
		t.Errorf("first FreezeForSnapshot = %v, want ErrNotReady because it was thawed", err)
	}
}
