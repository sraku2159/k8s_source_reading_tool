package usecase

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// 変更を流すチャネルは、ctx が終わったときにも、見続けられなくなったときにも閉じる（port.ObjectWatcher）。どちらで閉じたかで、
// 落ち着くのを待つのをやめた理由を分ける。select は受け取れるものからどれかを選ぶので、何度も確かめる。
func TestWaitSettledTellsWhyTheChangesEnded(t *testing.T) {
	ended := make(chan domain.ObjectChange)
	close(ended)
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	for name, tc := range map[string]struct {
		ctx      context.Context
		canceled bool
	}{
		"canceled":       {ctx: canceled, canceled: true},
		"watching ended": {ctx: t.Context()},
	} {
		t.Run(name, func(t *testing.T) {
			for range 100 {
				_, err := waitSettled(tc.ctx, ended, newRelatedObjects(domain.ObjectRef{}), time.Minute, time.Minute)
				if err == nil || errors.Is(err, context.Canceled) != tc.canceled {
					t.Fatalf("waitSettled = %v, want canceled = %t", err, tc.canceled)
				}
			}
		})
	}
}
