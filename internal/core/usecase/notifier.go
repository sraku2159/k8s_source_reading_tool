package usecase

import (
	"context"
	"sync"
)

// notifier は、値が変わったことを、待っている受信側すべてに知らせる。変わった値は運ばない（受信側が読み直す）。
// ゼロ値で使える。
type notifier struct {
	mu       sync.Mutex
	watchers map[chan struct{}]struct{}
}

// watch は、notify のたびに知らせるチャネルを返す。受け取っていない通知は1つにまとめる。ctx が終わると閉じる。
func (n *notifier) watch(ctx context.Context) <-chan struct{} {
	ch := make(chan struct{}, 1)
	n.mu.Lock()
	if n.watchers == nil {
		n.watchers = map[chan struct{}]struct{}{}
	}
	n.watchers[ch] = struct{}{}
	n.mu.Unlock()
	go func() {
		<-ctx.Done()
		n.mu.Lock()
		defer n.mu.Unlock()
		delete(n.watchers, ch)
		close(ch)
	}()
	return ch
}

// notify は、watch のすべての受信側に知らせる。受信側が遅れても待たない。
func (n *notifier) notify() {
	n.mu.Lock()
	defer n.mu.Unlock()
	for ch := range n.watchers {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}
