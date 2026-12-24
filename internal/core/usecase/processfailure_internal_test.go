package usecase

import (
	"reflect"
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func TestNextFailure(t *testing.T) {
	code := func(n int) *int { return &n }
	succeeded := domain.BuildStatus{Phase: domain.BuildSucceeded, StartedAfter: true}
	exited := domain.StateChange{State: domain.StateFailed, Build: succeeded, Reason: "exited: exit status 1", Exit: &domain.ProcessExit{Code: 1}}
	notReady := domain.StateChange{State: domain.StateFailed, Build: succeeded, Reason: "start: exited before it became ready"}
	buildFailed := domain.BuildStatus{Phase: domain.BuildFailed}
	cases := []struct {
		name    string
		changes []domain.StateChange
		want    *ProcessFailure
	}{
		{"exit", []domain.StateChange{exited}, &ProcessFailure{Reason: exited.Reason, ExitCode: code(1)}},
		{"exit before ready keeps the exit code", []domain.StateChange{exited, notReady}, &ProcessFailure{Reason: notReady.Reason, ExitCode: code(1)}},
		{"stopped waiting", []domain.StateChange{{State: domain.StateInitializing, Build: succeeded}, notReady}, &ProcessFailure{Reason: notReady.Reason}},
		{"starting again forgets the exit code", []domain.StateChange{exited, {State: domain.StateInitializing, Build: succeeded}, notReady}, &ProcessFailure{Reason: notReady.Reason}},
		{"running again", []domain.StateChange{exited, {State: domain.StateRunning, Build: succeeded}}, nil},
		{"failed build of a stopped component", []domain.StateChange{{State: domain.StateFailed, Build: buildFailed, Reason: "build"}}, nil},
		{"failure of the previous build started after a failed build",
			[]domain.StateChange{{State: domain.StateFailed, Build: domain.BuildStatus{Phase: domain.BuildFailed, StartedAfter: true}, Exit: &domain.ProcessExit{Code: -1}}},
			&ProcessFailure{ExitCode: code(-1)}},
		{"exit of the previous build after a failed build",
			[]domain.StateChange{{State: domain.StateRunning, Build: buildFailed}, {State: domain.StateFailed, Build: buildFailed, Reason: exited.Reason, Exit: exited.Exit}},
			&ProcessFailure{Reason: exited.Reason, ExitCode: code(1)}},
		{"exit during a build that fails", []domain.StateChange{exited, {State: domain.StateFailed, Build: buildFailed, Reason: "build"}},
			&ProcessFailure{Reason: exited.Reason, ExitCode: code(1)}},
		{"exit during a build that succeeds", []domain.StateChange{exited, {State: domain.StateFailed, Build: domain.BuildStatus{Phase: domain.BuildSucceeded}}},
			&ProcessFailure{Reason: exited.Reason, ExitCode: code(1)}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var got *ProcessFailure
			for _, c := range tc.changes {
				got = nextFailure(got, c)
			}
			if (got == nil) != (tc.want == nil) {
				t.Fatalf("got %+v, want %+v", got, tc.want)
			}
			if got == nil {
				return
			}
			if got.Reason != tc.want.Reason {
				t.Errorf("got reason %q, want %q", got.Reason, tc.want.Reason)
			}
			if (got.ExitCode == nil) != (tc.want.ExitCode == nil) || (got.ExitCode != nil && *got.ExitCode != *tc.want.ExitCode) {
				t.Errorf("got exit code %v, want %v", got.ExitCode, tc.want.ExitCode)
			}
		})
	}
}

func TestCurrentFailure(t *testing.T) {
	known := &ProcessFailure{Reason: "exited: exit status 1"}
	unknown := &ProcessFailure{}
	buildFailed := domain.BuildStatus{Phase: domain.BuildFailed}
	for _, tt := range []struct {
		name  string
		known *ProcessFailure
		state domain.ComponentState
		build domain.BuildStatus
		want  *ProcessFailure
	}{
		{"running", known, domain.StateRunning, domain.BuildStatus{}, nil},
		{"heard", known, domain.StateFailed, domain.BuildStatus{}, known},
		{"heard before a failed build", known, domain.StateFailed, buildFailed, known},
		{"not heard", nil, domain.StateFailed, domain.BuildStatus{Phase: domain.BuildSucceeded, StartedAfter: true}, unknown},
		{"not heard, started after a failed build", nil, domain.StateFailed, domain.BuildStatus{Phase: domain.BuildFailed, StartedAfter: true}, unknown},
		{"failed build of a stopped component", nil, domain.StateFailed, buildFailed, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := currentFailure(tt.known, tt.state, tt.build); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("got %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestNextLaunch(t *testing.T) {
	at := func(s int) time.Time { return time.Date(2026, 12, 24, 0, 0, s, 0, time.UTC) }
	change := func(state domain.ComponentState, s int) domain.StateChange {
		return domain.StateChange{State: state, Time: at(s)}
	}
	for _, tc := range []struct {
		name    string
		changes []domain.StateChange
		want    time.Time
	}{
		{"nobody heard the start", []domain.StateChange{change(domain.StateRunning, 1), change(domain.StateFailed, 2)}, time.Time{}},
		{"started", []domain.StateChange{change(domain.StateInitializing, 1), change(domain.StateFailed, 2)}, at(1)},
		{"a build changes while it starts", []domain.StateChange{change(domain.StateInitializing, 1), change(domain.StateInitializing, 2)}, at(1)},
		{"started again", []domain.StateChange{change(domain.StateInitializing, 1), change(domain.StateFailed, 2), change(domain.StateInitializing, 3)}, at(3)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var got launch
			for _, c := range tc.changes {
				got = nextLaunch(got, c)
			}
			if !got.At.Equal(tc.want) {
				t.Errorf("got %v, want %v", got.At, tc.want)
			}
		})
	}
}
