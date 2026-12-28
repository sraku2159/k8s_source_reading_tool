package agent_test

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"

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

func (b *brokenBox) TraceEvents(context.Context, boxagent.TraceID) (boxagent.Feed[domain.TracerEvent], error) {
	if b.openErr != nil {
		return boxagent.Feed[domain.TracerEvent]{}, b.openErr
	}
	return boxagent.Feed[domain.TracerEvent]{C: make(chan domain.TracerEvent)}, nil
}

func (b *brokenBox) DetachTrace(context.Context, boxagent.TraceID) error {
	b.detached++
	return errBox
}

func attach(t *testing.T, b *brokenBox) (port.TraceSession, error) {
	t.Helper()
	return agent.New(map[domain.ComponentName]boxagent.API{"etcd": b}).Attach(t.Context(), domain.Process{Component: "etcd", PID: 1})
}

// デタッチに失敗したら、ストリームの続きを時間を限って待ち、すべて届いたかを確かめられないことを知らせてから Events を閉じ、エラーをそのまま返す（コンポーネントの名前は付けない）。もう一度呼ぶと、
// エージェントにもう一度デタッチさせる。
func TestDetachFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := &brokenBox{}
		s, err := attach(t, b)
		if err != nil {
			t.Fatal(err)
		}
		for range 2 {
			if got, want := s.Detach(t.Context()), errBox; got != want {
				t.Errorf("Detach = %#v, want %#v", got, want)
			}
		}
		e := <-s.Events()
		if e.Lost == nil || *e.Lost != domain.LostUncounted("etcd", e.Lost.Time) || e.Lost.Time.IsZero() {
			t.Errorf("got %+v, want a notice that the events cannot be accounted for", e)
		}
		if _, ok := <-s.Events(); ok {
			t.Error("Events must be closed after a failed Detach")
		}
		if b.detached != 2 {
			t.Errorf("the box was asked to detach %d times, want 2", b.detached)
		}
	})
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
