package lossy_test

import (
	"slices"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/lossy"
)

// event は、正なら1件のイベント、負ならその絶対値の件数を捨てた知らせ。
type event int

func newSender(out chan event) *lossy.Sender[event] {
	return lossy.New(out, func(n int) event { return event(-n) }, func(e event) int {
		if e < 0 {
			return int(-e)
		}
		return 1
	})
}

func drain(out chan event) []event {
	var got []event
	for {
		select {
		case e := <-out:
			got = append(got, e)
		default:
			return got
		}
	}
}

func TestSendWhileThereIsRoom(t *testing.T) {
	out := make(chan event, 2)
	s := newSender(out)
	s.Send(1)
	s.Send(2)
	if got := drain(out); !slices.Equal(got, []event{1, 2}) {
		t.Errorf("got %v, want [1 2]", got)
	}
}

func TestLostIsReportedBeforeTheNextEvent(t *testing.T) {
	out := make(chan event, 1)
	s := newSender(out)
	s.Send(1)
	s.Send(2) // 満杯で捨てる
	s.Send(3) // 知らせも送れないので捨てる
	if got := drain(out); !slices.Equal(got, []event{1}) {
		t.Fatalf("got %v, want [1]", got)
	}
	s.Send(4) // 空いたので先に知らせを送り、4 は満杯で捨てる
	if got := drain(out); !slices.Equal(got, []event{-2}) {
		t.Fatalf("got %v, want [-2]", got)
	}
	s.Send(5)
	s.Send(6)
	if got := drain(out); !slices.Equal(got, []event{-1}) {
		t.Fatalf("got %v, want [-1]", got)
	}
}

func TestDropCountsWithoutSending(t *testing.T) {
	out := make(chan event, 2)
	s := newSender(out)
	s.Drop(3)
	s.Drop(0)
	s.Send(1)
	if got := drain(out); !slices.Equal(got, []event{-3, 1}) {
		t.Errorf("got %v, want [-3 1]", got)
	}
}

func TestFlushMakesRoomAndKeepsTheTotal(t *testing.T) {
	out := make(chan event, 2)
	s := newSender(out)
	s.Send(1)
	s.Send(2)
	s.Send(3) // 捨てる
	s.Flush()
	got := drain(out)
	total := 0
	for _, e := range got {
		if e < 0 {
			total += int(-e)
		} else {
			total++
		}
	}
	if total != 3 || got[len(got)-1] >= 0 {
		t.Errorf("got %v, want the last to be a lost report and the total to be 3", got)
	}
}

func TestFlushRecountsAnEarlierReport(t *testing.T) {
	out := make(chan event, 1)
	s := newSender(out)
	s.Drop(2)
	s.Send(1) // 知らせ -2 を送り、1 は満杯で捨てる
	s.Flush() // -2 を取り出して数え直し、-3 を送る
	if got := drain(out); !slices.Equal(got, []event{-3}) {
		t.Errorf("got %v, want [-3]", got)
	}
}
