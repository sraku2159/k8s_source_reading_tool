package usecase

import (
	"context"
	"testing"
	"testing/synctest"
	"time"
)

// attachedTo は、エージェント1つへのアタッチ。answers が false のエージェントは、ctx が終わるまで応えない。
type attachedTo struct{ answers bool }

func (a attachedTo) Detach(ctx context.Context) error {
	if !a.answers {
		<-ctx.Done()
	}
	return ctx.Err()
}

// 応えないエージェントが1つあっても、ほかのエージェントに残ったものは外し、応えないものだけを次に残す。
func TestLeftAttachmentsDetachTheOthers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var l leftAttachments
		stuck := attachedTo{answers: false}
		l.add(stuck)
		l.add(attachedTo{answers: true})
		began := time.Now()
		if err := l.detach(t.Context()); err == nil {
			t.Error("detach returned nil though an agent did not answer")
		}
		if d := time.Since(began); d != leftDetachLimit {
			t.Errorf("detach took %s, want %s", d, leftDetachLimit)
		}
		if len(l.list) != 1 || l.list[0] != stuck {
			t.Errorf("left %v, want only the one that did not answer", l.list)
		}
	})
}
