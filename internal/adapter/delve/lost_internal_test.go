package delve

import (
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// 先に送った Lost のイベントがバッファに残ったまま、もう一度溢れて閉じても、捨てた数が減らない。
func TestFlushLostKeepsEarlierLost(t *testing.T) {
	s := &session{process: domain.Process{Component: "target"}, events: make(chan domain.Event, 4)}
	fill := func(n int) {
		for range n {
			s.emit(domain.Event{Probe: "p"})
		}
	}
	fill(7) // 4 件溜まり、3 件捨てる
	for range 4 {
		<-s.events
	}
	fill(5) // 先頭に Lost: 3 が入り、3 件溜まり、2 件捨てる
	s.flushLost(true)
	close(s.events)
	observed, lost := 4, 0
	for e := range s.events {
		if e.Lost > 0 {
			lost += e.Lost
		} else {
			observed++
		}
	}
	if observed+lost != 12 {
		t.Errorf("observed %d + lost %d = %d, want 12", observed, lost, observed+lost)
	}
}
