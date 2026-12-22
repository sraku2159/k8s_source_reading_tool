package fake

import (
	"context"
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// 入口、行、戻りのイベントは、それぞれ観測した時刻を持つ（戻りに入口の時刻を使い回さない）。
// 行の Probe は合う行を通るたびに発火し、合わない行では発火しない。
func TestPointsHaveTheirOwnTime(t *testing.T) {
	ctx := context.Background()
	target := domain.Process{Component: "c", PID: 1}
	tr := New(target)
	base := time.Unix(1000, 0)
	tick := 0
	tr.now = func() time.Time {
		tick++
		return base.Add(time.Duration(tick) * time.Second)
	}
	s, err := tr.Attach(ctx, target)
	if err != nil {
		t.Fatal(err)
	}
	probes := []domain.Probe{
		{ID: "return", Component: "c", Function: "f", Return: true},
		{ID: "line", Component: "c", Function: "f", File: "a.go", Line: 3},
		{ID: "entry", Component: "c", Function: "f"},
	}
	if err := contract.SetProbes(ctx, s, probes); err != nil {
		t.Fatal(err)
	}
	tr.Run(target, Call{Function: "f", Lines: []Line{{"a.go", 3}, {"a.go", 4}, {"a.go", 3}}})
	if err := s.Detach(ctx); err != nil {
		t.Fatal(err)
	}
	type got struct {
		id   domain.ProbeID
		sec  int64
		line int
	}
	var events []got
	for te := range s.Events() {
		e := te.Event
		if e == nil {
			t.Fatalf("got %+v, want an event", te)
		}
		events = append(events, got{e.Probe, e.Time.Unix() - base.Unix(), e.Stack[0].Line})
	}
	want := []got{{"entry", 1, 0}, {"line", 2, 3}, {"line", 3, 3}, {"return", 4, 0}}
	if len(events) != len(want) {
		t.Fatalf("events = %+v, want %+v", events, want)
	}
	for i := range want {
		if events[i] != want[i] {
			t.Errorf("event %d = %+v, want %+v", i, events[i], want[i])
		}
	}
}
