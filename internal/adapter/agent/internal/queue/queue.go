// Package queue は、送る側を待たせず、捨てもしない、上限のない待ち行列。スナップショットの仕組み（forksnap、forkcapture）が、
// 受け取る側が遅くても、対象のスレッドやコアダンプを待たせないために使う。溜まる数は、スナップショットを取る回数の上限で決まる。
package queue

import "sync"

// Queue は、Push した順に Out へ渡す待ち行列。New で作る。
type Queue[T any] struct {
	out    chan T
	mu     sync.Mutex
	items  []T
	wake   chan struct{}
	closed bool
}

// New は、空の Queue を返す。Close し、Out が閉じるまで受け取ると、中の goroutine が終わる。読み手が
// いなくなったら、閉じるまで読み捨てる（agent.discardEvents）。
func New[T any]() *Queue[T] {
	q := &Queue[T]{out: make(chan T), wake: make(chan struct{}, 1)}
	go q.forward()
	return q
}

// Out は、Push したものが順に届くチャネル。Close したあと、残りをすべて渡してから閉じる。
func (q *Queue[T]) Out() <-chan T { return q.out }

// Push は v を末尾に足す。待たない。Close したあとは何もしない。
func (q *Queue[T]) Push(v T) {
	q.mu.Lock()
	if !q.closed {
		q.items = append(q.items, v)
	}
	q.mu.Unlock()
	q.signal()
}

// Close は、残りを渡し終えたら Out を閉じさせる。何度呼んでもよい。
func (q *Queue[T]) Close() {
	q.mu.Lock()
	q.closed = true
	q.mu.Unlock()
	q.signal()
}

func (q *Queue[T]) signal() {
	select {
	case q.wake <- struct{}{}:
	default:
	}
}

func (q *Queue[T]) forward() {
	for {
		q.mu.Lock()
		items, closed := q.items, q.closed
		q.items = nil
		q.mu.Unlock()
		for _, v := range items {
			q.out <- v
		}
		if closed && len(items) == 0 {
			close(q.out)
			return
		}
		if len(items) == 0 {
			<-q.wake
		}
	}
}
