package usecase

import (
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func TestEntryState(t *testing.T) {
	cases := []struct {
		name      string
		local     string
		failure   string
		want      BreakpointState
		wantError string
	}{
		{name: "placed", local: "1", want: BreakpointSet},
		{name: "placed after a failure", local: "1", failure: "old", want: BreakpointSet},
		{name: "failed", failure: "could not find statement", want: BreakpointFailed, wantError: "could not find statement"},
		{name: "not placed yet", want: BreakpointPending},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, gotError := entryState(domain.BreakpointID(c.local), c.failure)
			if got != c.want || gotError != c.wantError {
				t.Errorf("got %s %q, want %s %q", got, gotError, c.want, c.wantError)
			}
		})
	}
}
