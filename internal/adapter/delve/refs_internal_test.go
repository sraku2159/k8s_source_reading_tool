package delve

import (
	"testing"

	"github.com/go-delve/delve/service/api"
)

// ダンプを開き直したあと、前に渡した参照は、同じ順に付けた別の値を指さない（#981）。
func TestValueRefsAreNotSharedBetweenOpens(t *testing.T) {
	first, second := newValueRefs(), newValueRefs()
	before := first.of(1)(&api.Variable{Name: "a"}, "a")
	after := second.of(2)(&api.Variable{Name: "b"}, "b")
	if got, ok := second.get(before); ok {
		t.Errorf("a reference of the first open reads %+v of the second", got)
	}
	if got, ok := second.get(after); !ok || got != (valueRef{name: "b", expr: "b", goroutine: 2}) {
		t.Errorf("get(%q) = %+v, %v", after, got, ok)
	}
	second.clear()
	if _, ok := second.get(after); ok {
		t.Errorf("%q is still known after clear", after)
	}
}
