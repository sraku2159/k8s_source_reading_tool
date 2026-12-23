package httpapi

import (
	"context"
	"errors"
	"testing"
)

// 先の送信を待っているあいだに取り消されたら、順番を取らずに戻る。先の送信が終われば、次が順番を取れる。
func TestSubmissionsWaitStopsWhenCanceled(t *testing.T) {
	s := newSubmissions(nil)
	done, err := s.wait(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := s.wait(canceled); !errors.Is(err, context.Canceled) {
		t.Errorf("wait with a canceled context = %v, want canceled", err)
	}
	done()
	next, err := s.wait(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	next()
}
