package usecase

import (
	"maps"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func TestCarriedValues(t *testing.T) {
	event := func(p domain.ProbeID, g domain.GoroutineID, extracted map[string]string) domain.Event {
		return domain.Event{Component: "api", Probe: p, Goroutine: g, Extracted: extracted}
	}
	first, restarted := &boundSession{}, &boundSession{}
	key := map[string]string{"key": "a"}
	var c carriedValues
	give := func(name string, s *boundSession, e domain.Event, want map[string]string) {
		t.Helper()
		before := maps.Clone(e.Extracted)
		if got := c.give(s, e).Extracted; !maps.Equal(got, want) {
			t.Errorf("%s: extracted = %v, want %v", name, got, want)
		}
		if !maps.Equal(e.Extracted, before) {
			t.Errorf("%s: give changed the event to %v, want %v", name, e.Extracted, before)
		}
	}
	give("nothing held", first, event("write", 1, key), key)

	c.hold(first, event("user", 1, map[string]string{"requester": "old"}), "write")
	c.hold(first, event("user", 1, map[string]string{"requester": "admin", "key": "x"}), "write")
	give("another goroutine", first, event("write", 2, key), key)
	give("the same goroutine ID in another process", restarted, event("write", 1, key), key)
	give("another probe in between", first, event("create", 1, key), key)
	give("the last value, without replacing its own", first, event("write", 1, key), map[string]string{"key": "a", "requester": "admin"})
	give("only the next event", first, event("write", 1, key), key)
}
