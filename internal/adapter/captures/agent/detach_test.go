package agent_test

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"

	boxagent "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/captures/agent"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

var errBox = errors.New("connection refused")

// brokenBox は、通知のストリームを閉じず、デタッチに失敗するエージェント。openErr があれば、通知のストリームも開けない。
type brokenBox struct {
	boxagent.API
	openErr  error
	detached int
}

func (b *brokenBox) AttachCapture(context.Context, domain.Process) (boxagent.CaptureSessionID, error) {
	return "id-1", nil
}

func (b *brokenBox) CaptureEvents(context.Context, boxagent.CaptureSessionID) (boxagent.Feed[domain.CaptureEvent], error) {
	if b.openErr != nil {
		return boxagent.Feed[domain.CaptureEvent]{}, b.openErr
	}
	return boxagent.Feed[domain.CaptureEvent]{C: make(chan domain.CaptureEvent)}, nil
}

func (b *brokenBox) DetachCapture(context.Context, boxagent.CaptureSessionID) error {
	b.detached++
	return errBox
}

func attach(t *testing.T, b *brokenBox) (port.CaptureSession, error) {
	t.Helper()
	return agent.New(map[domain.ComponentName]boxagent.API{"etcd": b}).Capture(t.Context(), domain.Process{Component: "etcd", PID: 1})
}

// デタッチに失敗したら、ストリームの続きを時間を限って待ってから Events を閉じ、エラーをコンポーネントのエラーとして返す。もう一度呼ぶと、
// エージェントにもう一度デタッチさせる。
func TestCloseFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := &brokenBox{}
		s, err := attach(t, b)
		if err != nil {
			t.Fatal(err)
		}
		for range 2 {
			if got, want := s.Close(t.Context()), error(domain.ComponentError{Component: "etcd", Err: errBox}); got != want {
				t.Errorf("Close = %#v, want %#v", got, want)
			}
		}
		if _, ok := <-s.Events(); ok {
			t.Error("Events must be closed after a failed Close")
		}
		if b.detached != 2 {
			t.Errorf("the box was asked to detach %d times, want 2", b.detached)
		}
	})
}

// ストリームを開けなければ、デタッチしてから、開けなかったエラーを返す。
func TestCaptureWithoutStream(t *testing.T) {
	b := &brokenBox{openErr: errors.New("no stream")}
	if _, got := attach(t, b); got != error(domain.ComponentError{Component: "etcd", Err: b.openErr}) {
		t.Errorf("Capture = %#v, want %#v", got, error(domain.ComponentError{Component: "etcd", Err: b.openErr}))
	}
	if b.detached != 1 {
		t.Errorf("the box was asked to detach %d times, want 1", b.detached)
	}
}
