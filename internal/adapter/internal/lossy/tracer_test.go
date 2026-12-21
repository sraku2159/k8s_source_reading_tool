package lossy_test

import (
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/lossy"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// 追跡の送り手は、捨てた数の知らせを取り付けたコンポーネントと読んだ時刻で作り、Flush で取り出した知らせは
// その数ごと数え直す。
func TestForTracer(t *testing.T) {
	at := time.Unix(7, 0)
	out := make(chan domain.TracerEvent, 2)
	s := lossy.ForTracer(out, "kcm", func() time.Time { return at })
	for range 5 {
		s.Send(domain.TracedEvent(domain.Event{Probe: "p"}))
	}
	<-out
	<-out
	s.Send(domain.TracedEvent(domain.Event{Probe: "p"})) // 先に「3 件」の知らせを送り、このイベントも入る
	s.Send(domain.TracedEvent(domain.Event{Probe: "p"})) // 満杯で捨てる
	s.Flush()                                            // 満杯なので先頭の「3 件」を取り出し、「4 件」にして送る
	close(out)
	observed, lost := 2, 0
	for e := range out {
		if err := e.Validate(); err != nil {
			t.Fatalf("sent %+v: %v", e, err)
		}
		if e.Lost == nil {
			observed++
			continue
		}
		if e.Lost.Component != "kcm" || !e.Lost.Time.Equal(at) {
			t.Errorf("Lost = %+v, want component kcm at %v", *e.Lost, at)
		}
		lost += e.Lost.Count
	}
	if observed+lost != 7 {
		t.Errorf("observed %d + lost %d = %d, want 7", observed, lost, observed+lost)
	}
}
