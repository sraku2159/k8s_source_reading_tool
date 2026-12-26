package agent

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// 置いたものは振った ID で引け、外すと引けなくなる。知らない ID のエラーは種類の名前を含む domain.ErrNotFound。
func TestRegistry(t *testing.T) {
	r := newRegistry[TraceID, int]("trace")
	a, b := r.add(1), r.add(2)
	if a == b || a == "" {
		t.Fatalf("ids = %q, %q, want distinct non-empty ids", a, b)
	}
	if got, err := r.get(a); err != nil || got != 1 {
		t.Errorf("get(a) = %d, %v, want 1", got, err)
	}
	if got := r.filter(func(e int) bool { return e > 1 }); !slices.Equal(got, []int{2}) {
		t.Errorf("filter(>1) = %v, want [2]", got)
	}
	if got, err := r.take(a); err != nil || got != 1 {
		t.Errorf("take(a) = %d, %v, want 1", got, err)
	}
	for name, err := range map[string]error{"get": func() error { _, err := r.get(a); return err }(), "take": func() error { _, err := r.take(a); return err }()} {
		if !errors.Is(err, domain.ErrNotFound) || !strings.Contains(err.Error(), "trace") {
			t.Errorf("%s after take = %v, want a not-found error naming the trace", name, err)
		}
	}
	if got := r.drain(); !slices.Equal(got, []int{2}) {
		t.Errorf("drain = %v, want [2]", got)
	}
	if got := r.drain(); len(got) != 0 {
		t.Errorf("drain again = %v, want empty", got)
	}
	if _, err := r.get(b); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("get(b) after drain = %v, want not found", err)
	}
}
