package agent

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

const (
	// defaultDetachTimeout は、Attachment.DetachTimeout のデフォルト。いちばん時間のかかる uprobe に合わせる。uprobe を外すのはカーネルの中で1か所ずつ進み、時間がかかる（2026-12-27 に Linux 6.18 の VM で、100 か所が 14 秒、200 か所が
	// 28 秒）。1つのプロセスに置ける 4096 か所でも、途中で打ち切らない長さにする。
	defaultDetachTimeout = 15 * time.Minute
	// drainTimeout は、デタッチに失敗したあと、残っているものを読む上限。アタッチが残っていれば、ストリームは閉じない。
	drainTimeout = 3 * time.Second
)

// Attachment は、OpenStream が読む、エージェントのアタッチ1つ。
type Attachment[T any] struct {
	// Open は、アタッチのストリームを開く（TraceEvents など）。
	Open func(context.Context) (Feed[T], error)
	// Detach は、エージェントにデタッチさせる。
	Detach func(context.Context) error
	// DetachTimeout は、エージェントがデタッチを終えるのを待つ上限。答えないエージェントを待ち続けると、記録の停止やブレークポイントの
	// 操作が終わらない。0 なら defaultDetachTimeout。
	DetachTimeout time.Duration
	// Buffer は、エージェントから受け取って、まだ読まれていないものを溜める数。溢れたら捨てずに、エージェントから読むのを待つ。
	// 捨てるのは Box の中の実装で、その数を Lost などで知らせる（docs/decisions/0010-agent-api.md の「イベントの流し方」）。
	Buffer int
	// Lost は、すべて届いたかを確かめられないこと（ストリームが途中で切れた、読むのをやめた）の通知を作る。nil なら知らせない
	// （T に通知がないもの）。
	Lost func() T
}

// Stream は、バックエンドの側から見た、エージェントのアタッチ1つ。アタッチのストリーム（追跡のイベントなど）を読み手に渡し、
// 外したかどうかを覚える。バックエンドの側の実装（tracer/agent、debugger/agent など）のセッションが持つ。OpenStream で作り、
// ゼロ値の Detach は domain.ErrNotReady を返す。
type Stream[T any] struct {
	at     Attachment[T]
	events chan T
	cancel context.CancelFunc

	// mu は、Detach を1つずつにし、gone と unsure を守る。
	mu sync.Mutex
	// gone は、エージェントにアタッチが残っていないと確かめたこと。
	gone bool
	// unsure は、デタッチに失敗し、残っているものがすべて届くかが分からないこと。
	unsure bool
}

// OpenStream は、エージェントのアタッチ at のストリームを開き、Events に流し続ける。ctx が終わっても止めない。通信が
// 切れたら開き直し、開き直せなければ Events を閉じる（Follow）。すべて届いたかを確かめられないときは、開き直した続きを流す前か、
// 閉じる前に、at.Lost の通知を流す。初めから開けなければ、デタッチしてから、at.Open のエラーを返す。
func OpenStream[T any](ctx context.Context, at Attachment[T]) (*Stream[T], error) {
	streamCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	s := &Stream[T]{at: at, events: make(chan T, at.Buffer), cancel: cancel}
	in, err := at.Open(streamCtx)
	if err != nil {
		cancel()
		_ = s.askDetach(context.WithoutCancel(ctx)) // 呼び出し側がいなくなっていても、アタッチを残さない。
		return nil, err
	}
	go s.run(streamCtx, in)
	return s, nil
}

// run は、ストリームを終わりまで流し、Events を閉じる。
func (s *Stream[T]) run(ctx context.Context, in Feed[T]) {
	defer close(s.events)
	err := Follow(ctx, in, s.events, s.at.Open, s.detachedCleanly, s.at.Lost)
	s.cancel()
	if (err != nil || s.detachUnsure()) && s.at.Lost != nil {
		// 読み手は閉じるまで読む（残ったものを流すときと同じ）ので、空くのを待つ。
		s.events <- s.at.Lost()
	}
}

// Events はストリームを返す。デタッチするか、エージェントの中でアタッチが終わったら、残ったものを流してから閉じる。
func (s *Stream[T]) Events() <-chan T { return s.events }

// Detached は、Detach を呼んだかを返す（失敗したときも true）。Detach の途中なら、終わるのを待つ。
func (s *Stream[T]) Detached() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.gone || s.unsure
}

// detachedCleanly は、エージェントがデタッチしたと答えたか。このあとに閉じたストリームは、残りを流し終えている。
func (s *Stream[T]) detachedCleanly() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.gone && !s.unsure
}

func (s *Stream[T]) detachUnsure() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.unsure
}

// Detach はエージェントにデタッチさせ、返ってきたエラーをそのまま返す。デタッチしたあとは、残っているものを読み手が
// 読み終えるまで送り、それから Events を閉じる。
//
// 失敗したら、残っているものを drainTimeout まで送り、すべて届いたかを確かめられないことを Lost で知らせてから、必ず閉じる。
// もう一度呼ぶと、エージェントにもう一度デタッチさせる（前の呼び出しで外れていて、答えだけが届かなかったなら nil を返す）。
// 外れたあとは、何度呼んでも何もせずに nil を返す。
func (s *Stream[T]) Detach(ctx context.Context) error {
	if s.at.Detach == nil {
		return fmt.Errorf("agent: stream is not open: %w", domain.ErrNotReady)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.gone {
		return nil
	}
	retry := s.unsure
	err := s.askDetach(ctx)
	switch {
	case err == nil:
		s.gone, s.unsure = true, false
	case retry && errors.Is(err, domain.ErrNotFound):
		s.gone, err = true, nil
	default:
		s.unsure = true
		if !retry {
			time.AfterFunc(drainTimeout, s.giveUp)
		}
	}
	return err
}

// askDetach は、エージェントに1回デタッチさせる。Attachment.DetachTimeout より長くは待たない。
func (s *Stream[T]) askDetach(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, cmp.Or(s.at.DetachTimeout, defaultDetachTimeout))
	defer cancel()
	return s.at.Detach(ctx)
}

// giveUp は、デタッチに失敗したまま時間が来たら、ストリームを読むのをやめる。そのあいだにもう一度の Detach で外れていれば、残りを
// 流し終えて自分で閉じるので、やめない。
func (s *Stream[T]) giveUp() {
	if !s.detachedCleanly() {
		s.cancel()
	}
}
