// Package fake は port.EventPublisher のフェイク実装。ブラウザへは届けず、メモリの中で購読者に渡す。
package fake

import (
	"context"
	"slices"
	"sync"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

const bufferSize = 4096

// Publisher は port.EventPublisher のフェイク実装。配信したイベントをすべて覚えておく。
type Publisher struct {
	mu     sync.Mutex
	events []domain.UIEvent
	subs   map[chan domain.UIEvent]struct{}
}

var _ port.EventPublisher = (*Publisher)(nil)

// New は Publisher を返す。
func New() *Publisher { return &Publisher{subs: map[chan domain.UIEvent]struct{}{}} }

// Publish は port.EventPublisher を満たす。
func (p *Publisher) Publish(_ context.Context, kind domain.UIEventKind, data []byte) (domain.UIEventID, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	e := domain.UIEvent{ID: domain.UIEventID(len(p.events) + 1), Kind: kind, Time: time.Now(), Data: slices.Clone(data)}
	p.events = append(p.events, e)
	for ch := range p.subs {
		select {
		case ch <- e:
		default:
			panic("fake publisher: subscriber buffer is full; read the subscription in the test")
		}
	}
	return e.ID, nil
}

// Events は、これまでに配信したイベントを返す。
func (p *Publisher) Events() []domain.UIEvent {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.events)
}

// Subscribe は、after より大きい番号のイベントを順に流す。ctx が終わると閉じる。
func (p *Publisher) Subscribe(ctx context.Context, after domain.UIEventID) (<-chan domain.UIEvent, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	ch := make(chan domain.UIEvent, len(p.events)+bufferSize)
	for _, e := range p.events {
		if e.ID > after {
			ch <- e
		}
	}
	p.subs[ch] = struct{}{}
	go func() {
		<-ctx.Done()
		p.mu.Lock()
		defer p.mu.Unlock()
		delete(p.subs, ch)
		close(ch)
	}()
	return ch, nil
}
