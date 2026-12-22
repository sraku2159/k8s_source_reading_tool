package fake_test

import (
	"context"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// 先に送った Lost のイベントがバッファに残ったまま、もう一度溢れて Detach しても、捨てた数が減らない。
func TestDetachKeepsEarlierLost(t *testing.T) {
	ctx := context.Background()
	target := domain.Process{Component: "c", PID: 1}
	tracer := fake.New(target)
	s, err := tracer.Attach(ctx, target)
	if err != nil {
		t.Fatal(err)
	}
	if err := contract.SetProbes(ctx, s, []domain.Probe{{ID: "p", Component: "c", Function: "f"}}); err != nil {
		t.Fatal(err)
	}
	const buffer = 4096
	run := func(n int) {
		for range n {
			tracer.Run(target, fake.Call{Function: "f"})
		}
	}
	run(buffer + 3)
	for range buffer {
		<-s.Events()
	}
	run(buffer + 1) // 先頭に Lost: 3 が入り、残りで満杯になり、2 件捨てる
	if err := s.Detach(ctx); err != nil {
		t.Fatal(err)
	}
	observed, lost := buffer, 0
	for e := range s.Events() {
		if e.Lost != nil {
			lost += e.Lost.Count
		} else {
			observed++
		}
	}
	if want := 2*buffer + 4; observed+lost != want {
		t.Errorf("observed %d + lost %d = %d, want %d", observed, lost, observed+lost, want)
	}
}
