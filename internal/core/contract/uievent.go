package contract

import (
	"bytes"
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// DeliveryDeadline は、Publish してからブラウザ側に届くまでの上限（要件の「リアルタイム」）。
const DeliveryDeadline = time.Second

// EventPublisherFixture は EventPublisher の契約テストの入力。
type EventPublisherFixture struct {
	Publisher port.EventPublisher
	// Subscribe は、配信の方式のクライアント（SSE なら EventSource と同じ受け取り方）で購読する。
	// after より大きい番号のイベントを順に流し、ctx が終わると閉じる。
	Subscribe func(ctx context.Context, after domain.UIEventID) (<-chan domain.UIEvent, error)
}

// RunEventPublisher は EventPublisher の契約テスト。
func RunEventPublisher(t *testing.T, newFixture func(t *testing.T) EventPublisherFixture) {
	t.Run("OrderAndDeadline", func(t *testing.T) {
		f := newFixture(t)
		ctx := testContext(t)
		events, err := f.Subscribe(ctx, 0)
		must(t, err, "Subscribe")
		kinds := []domain.UIEventKind{domain.UIEventComponentState, domain.UIEventLog, domain.UIEventTraceStep}
		var last domain.UIEventID
		for i, kind := range kinds {
			data := []byte(fmt.Sprintf(`{"n":%d}`, i))
			id, err := f.Publisher.Publish(ctx, kind, data)
			must(t, err, "Publish")
			if id <= last {
				t.Errorf("Publish returned %d after %d", id, last)
			}
			last = id
			e := receive(t, events, DeliveryDeadline, "event delivered within the deadline")
			if e.ID != id || e.Kind != kind || !bytes.Equal(e.Data, data) || e.Time.IsZero() {
				t.Errorf("received %+v, want ID %d kind %s data %s and a time", e, id, kind, data)
			}
		}
	})

	t.Run("ResumeAfterID", func(t *testing.T) {
		f := newFixture(t)
		ctx := testContext(t)
		ids := make([]domain.UIEventID, 5)
		for i := range ids {
			id, err := f.Publisher.Publish(ctx, domain.UIEventLog, []byte(fmt.Sprintf(`{"line":%d}`, i)))
			must(t, err, "Publish")
			ids[i] = id
		}
		events, err := f.Subscribe(ctx, ids[1])
		must(t, err, "Subscribe")
		for _, want := range ids[2:] {
			e := receive(t, events, DeliveryDeadline, "missed event")
			if e.ID != want {
				t.Fatalf("resumed with ID %d, want %d", e.ID, want)
			}
		}
		expectQuiet(t, events, "event after the published ones")
	})

	t.Run("ConcurrentPublishHasUniqueIDs", func(t *testing.T) {
		f := newFixture(t)
		ctx := testContext(t)
		const n = 20
		var (
			mu   sync.Mutex
			seen = map[domain.UIEventID]bool{}
			wg   sync.WaitGroup
		)
		for i := range n {
			wg.Go(func() {
				id, err := f.Publisher.Publish(ctx, domain.UIEventLog, []byte(fmt.Sprintf(`{"line":%d}`, i)))
				if err != nil {
					t.Errorf("Publish: %v", err)
					return
				}
				mu.Lock()
				defer mu.Unlock()
				if seen[id] {
					t.Errorf("ID %d was returned twice", id)
				}
				seen[id] = true
			})
		}
		wg.Wait()
		if len(seen) != n {
			t.Errorf("got %d unique IDs, want %d", len(seen), n)
		}
	})
}
