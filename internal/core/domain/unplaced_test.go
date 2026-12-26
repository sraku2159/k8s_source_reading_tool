package domain

import (
	"errors"
	"fmt"
	"reflect"
	"testing"
	"time"
)

func TestFollowUnplaced(t *testing.T) {
	at := func(s int) time.Time { return time.Date(2026, 12, 23, 0, 0, s, 0, time.UTC) }
	un := func(id ProbeID, detail string) UnplacedProbe {
		return UnplacedProbe{Probe: Probe{ID: id}, Reason: UnplacedRejected, Detail: detail}
	}
	since := func(u UnplacedProbe, s int) UnplacedProbe { u.Since = at(s); return u }
	until := func(u UnplacedProbe, s int, removed bool) UnplacedProbe {
		u.Until, u.Removed = at(s), removed
		return u
	}
	for name, tc := range map[string]struct {
		prev, now []UnplacedProbe
		observed  []Probe
		want      []UnplacedProbe
	}{
		"nothing":            {want: []UnplacedProbe{}},
		"unchanged":          {prev: []UnplacedProbe{un("a", "x")}, now: []UnplacedProbe{un("a", "x")}, want: []UnplacedProbe{un("a", "x")}},
		"newly unobserved":   {now: []UnplacedProbe{un("a", "x")}, want: []UnplacedProbe{since(un("a", "x"), 9)}},
		"observed from now":  {prev: []UnplacedProbe{un("a", "x")}, observed: []Probe{{ID: "a"}}, want: []UnplacedProbe{until(un("a", "x"), 9, false)}},
		"removed":            {prev: []UnplacedProbe{un("a", "x")}, observed: []Probe{{ID: "b"}}, want: []UnplacedProbe{until(un("a", "x"), 9, true)}},
		"another reason":     {prev: []UnplacedProbe{since(un("a", "x"), 1)}, now: []UnplacedProbe{un("a", "y")}, want: []UnplacedProbe{since(un("a", "y"), 1)}},
		"unobserved again":   {prev: []UnplacedProbe{until(un("a", "x"), 1, false)}, now: []UnplacedProbe{un("a", "y")}, want: []UnplacedProbe{until(un("a", "x"), 1, false), since(un("a", "y"), 9)}},
		"stays removed":      {prev: []UnplacedProbe{until(un("a", "x"), 1, true)}, want: []UnplacedProbe{until(un("a", "x"), 1, true)}},
		"added again":        {prev: []UnplacedProbe{until(since(un("a", "x"), 1), 2, true)}, observed: []Probe{{ID: "a"}}, want: []UnplacedProbe{until(since(un("a", "x"), 1), 9, false)}},
		"rejected again":     {prev: []UnplacedProbe{until(since(un("a", "x"), 1), 2, true)}, now: []UnplacedProbe{un("a", "y")}, want: []UnplacedProbe{since(un("a", "y"), 1)}},
		"removed once fixed": {prev: []UnplacedProbe{until(un("a", "x"), 1, false)}, want: []UnplacedProbe{until(un("a", "x"), 1, false)}},
		"an ended one stays": {prev: []UnplacedProbe{until(un("a", "x"), 1, false)}, observed: []Probe{{ID: "a"}}, want: []UnplacedProbe{until(un("a", "x"), 1, false)}},
	} {
		if got := FollowUnplaced(tc.prev, tc.now, tc.observed, at(9)); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: got %+v, want %+v", name, got, tc.want)
		}
	}
}

// 原因は、いちばん内側で付けたものを残し、エラーの文は外側まで包んだものにする。
func TestRejectCause(t *testing.T) {
	inner := &RejectError{Cause: RejectVariableMissing, Variables: []string{"kye"}, Err: fmt.Errorf("no variable kye: %w", ErrInvalidArgument)}
	err := WithRejectCause(fmt.Errorf("extraction: %w", inner), RejectBadExpression)
	got := NewRejectedProbe("p", err)
	want := RejectedProbe{ID: "p", Reason: "extraction: no variable kye: " + ErrInvalidArgument.Error(), Cause: RejectVariableMissing, Variables: []string{"kye"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
	if !errors.Is(err, ErrInvalidArgument) {
		t.Errorf("%v does not wrap ErrInvalidArgument", err)
	}
	if got := NewRejectedProbe("p", errors.New("x")); got.Cause != "" {
		t.Errorf("cause of an unknown error = %q, want empty", got.Cause)
	}
	if WithRejectCause(nil, RejectBadExpression) != nil {
		t.Error("WithRejectCause(nil) is not nil")
	}
}
