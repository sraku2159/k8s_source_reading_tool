package agent_test

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"

	boxagent "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/netobserver/agent"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

var errBox = errors.New("connection refused")

// brokenBox は、観測のストリームを閉じず、デタッチに失敗するエージェント。openErr があれば、観測のストリームも開けない。
type brokenBox struct {
	boxagent.API
	openErr  error
	detached int
}

func (b *brokenBox) AttachNet(context.Context, domain.ComponentName) (boxagent.NetID, error) {
	return "id-1", nil
}

func (b *brokenBox) NetEvents(context.Context, boxagent.NetID) (boxagent.Feed[domain.NetEvent], error) {
	if b.openErr != nil {
		return boxagent.Feed[domain.NetEvent]{}, b.openErr
	}
	return boxagent.Feed[domain.NetEvent]{C: make(chan domain.NetEvent)}, nil
}

func (b *brokenBox) DetachNet(context.Context, boxagent.NetID) error {
	b.detached++
	return errBox
}

func attach(t *testing.T, b *brokenBox) (port.NetSession, error) {
	t.Helper()
	return agent.New(map[domain.ComponentName]boxagent.API{"etcd": b}).Attach(t.Context(), "etcd")
}

// デタッチに失敗したら、ストリームの続きを時間を限って待ち、すべて届いたかを確かめられないことを知らせてから Events を閉じ、エラーをコンポーネントのエラーとして返す。もう一度呼ぶと、
// エージェントにもう一度デタッチさせる。
func TestDetachFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := &brokenBox{}
		s, err := attach(t, b)
		if err != nil {
			t.Fatal(err)
		}
		for range 2 {
			if got, want := s.Detach(t.Context()), error(domain.ComponentError{Component: "etcd", Err: errBox}); got != want {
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
