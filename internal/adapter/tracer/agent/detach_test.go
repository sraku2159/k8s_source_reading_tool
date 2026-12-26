package agent_test

import (
	"context"
	"errors"
	"testing"

	boxagent "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/agent"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

var errBox = errors.New("connection refused")

// brokenBox は、イベントのストリームを閉じず、デタッチに失敗するエージェント。openErr があれば、イベントのストリームも開けない。
type brokenBox struct {
	boxagent.API
	openErr  error
	detached int
}

func (b *brokenBox) AttachTrace(context.Context, domain.Process) (boxagent.TraceID, error) {
	return "id-1", nil
}

func (b *brokenBox) TraceEvents(context.Context, boxagent.TraceID) (<-chan domain.TracerEvent, error) {
	if b.openErr != nil {
		return nil, b.openErr
	}
	return make(chan domain.TracerEvent), nil
}

func (b *brokenBox) DetachTrace(context.Context, boxagent.TraceID) error {
	b.detached++
	return errBox
}

func attach(t *testing.T, b *brokenBox) (port.TraceSession, error) {
	t.Helper()
	return agent.New(map[domain.ComponentName]boxagent.API{"etcd": b}).Attach(t.Context(), domain.Process{Component: "etcd", PID: 1})
}

// デタッチに失敗したら、ストリームが閉じるのを待たずに Events を閉じ、エラーをそのまま返す（コンポーネントの名前は付けない）。2回目は何もしない。
func TestDetachFailure(t *testing.T) {
	b := &brokenBox{}
	s, err := attach(t, b)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := s.Detach(t.Context()), errBox; got != want {
		t.Errorf("Detach = %#v, want %#v", got, want)
	}
	if _, ok := <-s.Events(); ok {
		t.Error("Events must be closed after a failed Detach")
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
	if _, got := attach(t, b); got != error(domain.ComponentError{Component: "etcd", Err: b.openErr}) {
		t.Errorf("Attach = %#v, want %#v", got, error(domain.ComponentError{Component: "etcd", Err: b.openErr}))
	}
	if b.detached != 1 {
		t.Errorf("the box was asked to detach %d times, want 1", b.detached)
	}
}
