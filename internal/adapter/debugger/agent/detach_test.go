package agent_test

import (
	"context"
	"errors"
	"testing"

	boxagent "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/debugger/agent"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

var errBox = errors.New("connection refused")

// brokenBox は、止まった通知のストリームを閉じず、デタッチに失敗するエージェント。openErr があれば、止まった通知のストリームも開けない。
type brokenBox struct {
	boxagent.API
	openErr  error
	detached int
}

func (b *brokenBox) AttachDebug(context.Context, domain.Process) (boxagent.DebugID, error) {
	return "id-1", nil
}

func (b *brokenBox) Stopped(context.Context, boxagent.DebugID) (<-chan domain.StopEvent, error) {
	if b.openErr != nil {
		return nil, b.openErr
	}
	return make(chan domain.StopEvent), nil
}

func (b *brokenBox) DetachDebug(context.Context, boxagent.DebugID) error {
	b.detached++
	return errBox
}

func attach(t *testing.T, b *brokenBox) (port.DebugSession, error) {
	t.Helper()
	return agent.New(map[domain.ComponentName]boxagent.API{"etcd": b}).Attach(t.Context(), domain.Process{Component: "etcd", PID: 1})
}

// デタッチに失敗したら、ストリームが閉じるのを待たずに Stopped を閉じ、エラーをそのまま返す（コンポーネントの名前は付けない）。2回目は何もしない。
func TestDetachFailure(t *testing.T) {
	b := &brokenBox{}
	s, err := attach(t, b)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := s.Detach(t.Context()), errBox; got != want {
		t.Errorf("Detach = %#v, want %#v", got, want)
	}
	if _, ok := <-s.Stopped(); ok {
		t.Error("Stopped must be closed after a failed Detach")
	}
	if err := s.Detach(t.Context()); err != nil {
		t.Errorf("second Detach = %v, want nil", err)
	}
	if b.detached != 1 {
		t.Errorf("the box was asked to detach %d times, want 1", b.detached)
	}
}

// ストリームを開けなければ、デタッチしてから、開けなかったエラーを返す。
func TestAttachWithoutStream(t *testing.T) {
	b := &brokenBox{openErr: errors.New("no stream")}
	if _, got := attach(t, b); got != b.openErr {
		t.Errorf("Attach = %#v, want %#v", got, b.openErr)
	}
	if b.detached != 1 {
		t.Errorf("the box was asked to detach %d times, want 1", b.detached)
	}
}
