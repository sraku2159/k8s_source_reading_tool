package contract

import (
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// NetObserverFixture は NetObserver の契約テストの入力。
type NetObserverFixture struct {
	Observer port.NetObserver
	// Component はアタッチするコンポーネント。
	Component domain.ComponentName
	// Missing は存在しないコンポーネント。
	Missing domain.ComponentName
	// Trigger は、Component の network namespace で、宛先が書き換わる新しい接続を1つ起こし、観測されるはずの組を返す。
	Trigger func(t *testing.T) domain.FlowFacts
	// Overflow は、Events を読まないまま、実装が溜められる数より多く接続を起こし、起こした数を返す。
	// nil なら溢れたときの確かめを飛ばす。
	Overflow func(t *testing.T) int
}

// RunNetObserver は NetObserver と NetSession の契約テスト。
func RunNetObserver(t *testing.T, newFixture func(t *testing.T) NetObserverFixture) {
	attach := func(t *testing.T, f NetObserverFixture) port.NetSession {
		t.Helper()
		ctx := testContext(t)
		s, err := f.Observer.Attach(ctx, f.Component)
		must(t, err, "Attach")
		t.Cleanup(func() { _ = s.Detach(ctx) })
		return s
	}

	t.Run("AttachToMissingComponent", func(t *testing.T) {
		f := newFixture(t)
		_, err := f.Observer.Attach(testContext(t), f.Missing)
		expectErrorIs(t, err, domain.ErrNotFound, "Attach to a missing component")
	})

	t.Run("AccessForConnection", func(t *testing.T) {
		f := newFixture(t)
		s := attach(t, f)
		if s.Events() != s.Events() {
			t.Fatal("Events must return the same channel every time")
		}
		expectQuiet(t, s.Events(), "event before any connection")
		want := f.Trigger(t)
		e := receive(t, s.Events(), WaitTimeout, "access for the connection")
		if err := e.Validate(); err != nil {
			t.Fatalf("event %+v: %v", e, err)
		}
		if e.Access == nil {
			t.Fatalf("got Lost %+v, want an access", *e.Lost)
		}
		if e.Access.Component != f.Component {
			t.Errorf("Component = %q, want %q", e.Access.Component, f.Component)
		}
		if e.Access.Time.IsZero() {
			t.Error("Time is zero")
		}
		if e.Access.Flow != want {
			t.Errorf("Flow = %+v, want %+v", e.Access.Flow, want)
		}
	})

	t.Run("AccessesInTimeOrder", func(t *testing.T) {
		f := newFixture(t)
		s := attach(t, f)
		f.Trigger(t)
		f.Trigger(t)
		first := receive(t, s.Events(), WaitTimeout, "first access")
		second := receive(t, s.Events(), WaitTimeout, "second access")
		if first.Access == nil || second.Access == nil {
			t.Fatalf("want two accesses, got %+v and %+v", first, second)
		}
		if second.Access.Time.Before(first.Access.Time) {
			t.Errorf("second Time %v is before first Time %v", second.Access.Time, first.Access.Time)
		}
	})

	t.Run("OverflowReportsLost", func(t *testing.T) {
		f := newFixture(t)
		if f.Overflow == nil {
			t.Skip("the fixture has no Overflow")
		}
		ctx := testContext(t)
		s := attach(t, f)
		made := f.Overflow(t)
		var observed, lost int
		count := func(e domain.NetEvent) {
			if err := e.Validate(); err != nil {
				t.Errorf("event %+v: %v", e, err)
				return
			}
			if e.Lost != nil {
				lost += e.Lost.Count
				return
			}
			observed++
		}
		drain(s.Events(), count)
		must(t, s.Detach(ctx), "Detach")
		drain(s.Events(), count)
		if lost == 0 {
			t.Errorf("no Lost after making %d connections without reading", made)
		}
		if observed+lost != made {
			t.Errorf("observed %d + lost %d = %d, want %d made", observed, lost, observed+lost, made)
		}
	})

	t.Run("DetachClosesEvents", func(t *testing.T) {
		f := newFixture(t)
		ctx := testContext(t)
		s, err := f.Observer.Attach(ctx, f.Component)
		must(t, err, "Attach")
		must(t, s.Detach(ctx), "Detach")
		expectClosed(t, s.Events(), "Events after Detach")
		must(t, s.Detach(ctx), "second Detach")
	})
}
