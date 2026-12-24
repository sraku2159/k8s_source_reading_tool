package usecase

import (
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func TestNextUnfinishedStop(t *testing.T) {
	stopping := domain.StateChange{State: domain.StateShuttingDown}
	stuck := domain.StateChange{State: domain.StateShuttingDown, Reason: "process 7 is traced"}
	cases := []struct {
		name    string
		changes []domain.StateChange
		want    string
	}{
		{"stopping", []domain.StateChange{stopping}, ""},
		{"cannot finish", []domain.StateChange{stopping, stuck}, stuck.Reason},
		{"stopping again", []domain.StateChange{stuck, stopping}, stuck.Reason},
		{"another reason", []domain.StateChange{stuck, {State: domain.StateShuttingDown, Reason: "process 7 remains"}}, "process 7 remains"},
		{"a failed build meanwhile", []domain.StateChange{stuck, {State: domain.StateShuttingDown, Reason: "exit 1",
			Build: domain.BuildStatus{Phase: domain.BuildFailed, Reason: "exit 1"}}}, stuck.Reason},
		{"stopped at last", []domain.StateChange{stuck, {State: domain.StateStopped}}, ""},
		{"stopping after it ran again", []domain.StateChange{stuck, {State: domain.StateRunning}, stopping}, ""},
		{"a failed process", []domain.StateChange{{State: domain.StateFailed, Reason: "exited"}}, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ""
			for _, c := range tc.changes {
				got = nextUnfinishedStop(got, c)
			}
			if got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}
