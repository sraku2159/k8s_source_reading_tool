package agent_test

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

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
	// silent なら、デタッチの要求に答えない。
	silent bool
}

func (b *brokenBox) AttachDebug(context.Context, domain.Process) (boxagent.DebugID, error) {
	return "id-1", nil
}

func (b *brokenBox) Stopped(context.Context, boxagent.DebugID) (boxagent.Feed[domain.StopEvent], error) {
	if b.openErr != nil {
		return boxagent.Feed[domain.StopEvent]{}, b.openErr
	}
	return boxagent.Feed[domain.StopEvent]{C: make(chan domain.StopEvent)}, nil
}

func (b *brokenBox) DetachDebug(ctx context.Context, _ boxagent.DebugID) error {
	b.detached++
	if b.silent {
		<-ctx.Done()
		return ctx.Err()
	}
	return errBox
}

func attach(t *testing.T, b *brokenBox) (port.DebugSession, error) {
	t.Helper()
	return agent.New(map[domain.ComponentName]boxagent.API{"etcd": b}).Attach(t.Context(), domain.Process{Component: "etcd", PID: 1})
}

// デタッチに失敗したら、ストリームの続きを時間を限って待ってから Stopped を閉じ、エラーをそのまま返す（コンポーネントの名前は付けない）。もう一度呼ぶと、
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
		if _, ok := <-s.Stopped(); ok {
			t.Error("Stopped must be closed after a failed Detach")
		}
		if b.detached != 2 {
			t.Errorf("the box was asked to detach %d times, want 2", b.detached)
		}
	})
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

// エージェントが答えなくても、デバッガを外すのは30秒でやめる（待つあいだ、ほかのブレークポイントの操作も待つため）。追跡を外すのと同じ長さ
// （15分）は待たない。
func TestDetachDoesNotWaitLongForASilentAgent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, err := attach(t, &brokenBox{silent: true})
		if err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		if err := s.Detach(t.Context()); !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("Detach = %v, want DeadlineExceeded", err)
		}
		if got, want := time.Since(start), 30*time.Second; got != want {
			t.Errorf("Detach waited %v, want %v", got, want)
		}
		for range s.Stopped() { // 閉じるのを待つ。
		}
	})
}
