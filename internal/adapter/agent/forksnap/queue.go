package forksnap

import "sync"

// queue は、ptrace のループから受け取る側へ Hit を渡す、上限のない待ち行列。ループは受け取る側を待たない（待つと、
// 当たったほかのスレッドが止まったままになる）。
type queue struct {
	out    chan Hit
	mu     sync.Mutex
	items  []Hit
	wake   chan struct{}
	closed bool
}

func newQueue() *queue {
	q := &queue{out: make(chan Hit), wake: make(chan struct{}, 1)}
	go q.forward()
	return q
}

func (q *queue) push(h Hit) {
	q.mu.Lock()
	q.items = append(q.items, h)
	q.mu.Unlock()
	q.signal()
}

// close は、残りを渡し終えたら out を閉じさせる。
func (q *queue) close() {
	q.mu.Lock()
	q.closed = true
	q.mu.Unlock()
	q.signal()
}

func (q *queue) signal() {
	select {
	case q.wake <- struct{}{}:
	default:
	}
}

func (q *queue) forward() {
	for {
		q.mu.Lock()
		items, closed := q.items, q.closed
		q.items = nil
		q.mu.Unlock()
		for _, h := range items {
			q.out <- h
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
