package queue_test

import (
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent/internal/queue"
)

// 受け取る側がまだいなくても、Push は待たず、すべてが順に届いてから閉じる。Close のあとの Push は届かない。
func TestQueue(t *testing.T) {
	const n = 1000
	q := queue.New[int]()
	for i := range n {
		q.Push(i)
	}
	q.Close()
	q.Close()
	q.Push(n)
	want := 0
	for got := range q.Out() {
		if got != want {
			t.Fatalf("got %d, want %d", got, want)
		}
		want++
	}
	if want != n {
		t.Errorf("got %d items, want %d", want, n)
	}
}
