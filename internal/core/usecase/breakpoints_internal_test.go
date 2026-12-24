package usecase

import (
	"errors"
	"fmt"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func TestEntryState(t *testing.T) {
	failure := errors.New("could not find statement")
	cases := []struct {
		name    string
		local   domain.BreakpointID
		failure error
		want    BreakpointState
	}{
		{name: "placed", local: "1", want: BreakpointSet},
		{name: "placed after a failure", local: "1", failure: failure, want: BreakpointSet},
		{name: "failed", failure: failure, want: BreakpointFailed},
		{name: "not placed yet", want: BreakpointPending},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := entryState(c.local, c.failure); got != c.want {
				t.Errorf("got %s, want %s", got, c.want)
			}
		})
	}
}

func TestBreakpointFailureReasonOf(t *testing.T) {
	for want, err := range map[BreakpointFailureReason]error{
		FunctionNotInBinary: fmt.Errorf("set breakpoint: %w", domain.ErrFunctionNotInBinary),
		FileNotInBinary:     domain.ErrFileNotInBinary,
		LineNotInBinary:     domain.ErrLineNotInBinary,
		"":                  domain.ErrNotFound,
	} {
		if got := BreakpointFailureReasonOf(err); got != want {
			t.Errorf("BreakpointFailureReasonOf(%v) = %q, want %q", err, got, want)
		}
	}
}
