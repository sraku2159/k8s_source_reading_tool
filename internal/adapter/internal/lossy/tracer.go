package lossy

import (
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// ForTracer は、追跡が流すもの（domain.TracerEvent）を out に送る Sender を返す。捨てた数の通知は、アタッチした
// プロセスのコンポーネント component と、now で読んだ時刻で作る（port.TraceSession.Events の決まり）。
func ForTracer(out chan domain.TracerEvent, component domain.ComponentName, now func() time.Time) *Sender[domain.TracerEvent] {
	lostOf := func(n int) domain.TracerEvent {
		return domain.TracerLost(domain.LostEvents{Component: component, Time: now(), Count: n})
	}
	return New(out, lostOf, tracerWeight)
}

// tracerWeight は、追跡が流したものが何件分かを返す（捨てた数の知らせなら、その数）。
func tracerWeight(e domain.TracerEvent) int {
	if e.Lost != nil {
		return e.Lost.Count
	}
	return 1
}
