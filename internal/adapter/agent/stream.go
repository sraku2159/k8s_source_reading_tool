package agent

import (
	"context"
	"fmt"
	"sync"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// Stream は、バックエンドの側から見た、エージェントのアタッチ1つ。アタッチのストリーム（追跡のイベントなど）を読み手に渡し、
// 外したかどうかを覚える。バックエンドの側の実装（tracer/agent、debugger/agent など）のセッションが持つ。OpenStream で作り、
// ゼロ値の Detach は domain.ErrNotReady を返す。
type Stream[T any] struct {
	events chan T
	cancel context.CancelFunc
	// detach は、エージェントにデタッチさせる。
	detach func(context.Context) error

	mu       sync.Mutex
	detached bool
}

// OpenStream は、エージェントにアタッチしたもののストリームを open で開き、Events に流し続ける。ctx が終わっても止めない。通信が
// 切れたら open で開き直し、開き直せなければ（アタッチがもうない）Events を閉じる（Follow）。初めから開けなければ、detach で
// デタッチしてから、open のエラーを返す。
//
// buffer は、エージェントから受け取って、まだ読まれていないものを溜める数。溢れたら捨てずに、エージェントから読むのを待つ。
// 捨てるのは Box の中の実装で、その数を Lost などで知らせる（docs/decisions/0010-agent-api.md の「イベントの流し方」）。
func OpenStream[T any](ctx context.Context, buffer int, open func(context.Context) (<-chan T, error), detach func(context.Context) error) (*Stream[T], error) {
	streamCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	in, err := open(streamCtx)
	if err != nil {
		cancel()
		_ = detach(ctx)
		return nil, err
	}
	s := &Stream[T]{events: make(chan T, buffer), cancel: cancel, detach: detach}
	go func() {
		defer cancel()
		Follow(streamCtx, in, s.events, open, s.Detached)
	}()
	return s, nil
}

// Events はストリームを返す。デタッチするか、エージェントの中でアタッチが終わったら、残ったものを流してから閉じる。
func (s *Stream[T]) Events() <-chan T { return s.events }

// Detached は、Detach を呼んだかを返す。
func (s *Stream[T]) Detached() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.detached
}

// Detach はエージェントにデタッチさせ、返ってきたエラーをそのまま返す。デタッチしたあとは、残っているイベントを受信側が
// 読み終えるまで送り、それから Events を閉じる。デタッチに失敗したら、残っているイベントを待たずに閉じる。2回目以降の
// 呼び出しでは何もしない。
func (s *Stream[T]) Detach(ctx context.Context) error {
	if s.detach == nil {
		return fmt.Errorf("agent: stream is not open: %w", domain.ErrNotReady)
	}
	s.mu.Lock()
	if s.detached {
		s.mu.Unlock()
		return nil
	}
	s.detached = true
	s.mu.Unlock()
	err := s.detach(ctx)
	if err != nil {
		// ストリームが閉じないことがあるので、待たずに閉じる。
		s.cancel()
	}
	return err
}
