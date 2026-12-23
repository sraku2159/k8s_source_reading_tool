package usecase

import (
	"strings"
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// TestLeaderRun は、状態の変化とログの行がどの順に届いても、そのプロセスがリーダーを失って終わったときだけ
// 見分けることを確かめる。
func TestLeaderRun(t *testing.T) {
	t0 := time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)
	at := func(s int) time.Time { return t0.Add(time.Duration(s) * time.Second) }
	initializing := domain.StateChange{State: domain.StateInitializing, Time: at(1)}
	exit := func(code int) domain.StateChange {
		return domain.StateChange{State: domain.StateFailed, Time: at(5), Exit: &domain.ProcessExit{Code: code}}
	}
	lost := func(s int) domain.LogLine { return domain.LogLine{Time: at(s), Text: `"Leaderelection lost"`} }
	other := domain.LogLine{Time: at(3), Text: "something else"}
	type event struct {
		state *domain.StateChange
		line  *domain.LogLine
	}
	st := func(c domain.StateChange) event { return event{state: &c} }
	ln := func(l domain.LogLine) event { return event{line: &l} }

	cases := []struct {
		name   string
		events []event
		want   bool
	}{
		{"log before the exit", []event{st(initializing), ln(lost(4)), st(exit(1))}, true},
		{"log after the exit", []event{st(initializing), st(exit(1)), ln(lost(6))}, true},
		{"log of an earlier run", []event{ln(lost(0)), st(initializing), st(exit(1))}, false},
		{"exit code of klog.Fatalf", []event{st(initializing), ln(lost(4)), st(exit(255))}, true},
		{"another exit code", []event{st(initializing), ln(lost(4)), st(exit(2))}, false},
		{"another text for the same loss", []event{st(initializing), ln(domain.LogLine{Time: at(4), Text: "E1223 server.go:252] Lost master"}), st(exit(1))}, true},
		{"another log line", []event{st(initializing), ln(other), st(exit(1))}, false},
		{"started again after the exit", []event{st(initializing), ln(lost(4)), st(exit(1)), st(domain.StateChange{State: domain.StateInitializing, Time: at(6)})}, false},
		{"stopped after the exit", []event{st(initializing), ln(lost(4)), st(exit(1)), st(domain.StateChange{State: domain.StateStopped, Time: at(6)})}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := leaderRun{signs: lossSigns{logs: []string{"leaderelection lost", "lost master"}, exitCodes: []int{1, 255}}}
			for _, e := range tc.events {
				if e.state != nil {
					r = r.withState(*e.state)
				} else {
					r = r.withLog(*e.line)
				}
			}
			if got := r.lostLeadership(); got != tc.want {
				t.Errorf("lostLeadership = %v, want %v (run %+v)", got, tc.want, r)
			}
		})
	}
}

// TestLeaderRunAllowRestart は、窓の中で上限まで起動し直したら許さず、窓の外の記録は数えないことを確かめる。
func TestLeaderRunAllowRestart(t *testing.T) {
	t0 := time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)
	r := leaderRun{restarts: []time.Time{t0, t0.Add(30 * time.Second)}}
	if _, ok := r.allowRestart(t0.Add(40*time.Second), 2, time.Minute); ok {
		t.Error("allowed a third restart within the window")
	}
	got, ok := r.allowRestart(t0.Add(70*time.Second), 2, time.Minute)
	if !ok || len(got.restarts) != 1 {
		t.Errorf("allowRestart after the first fell out of the window = %v with %v, want true with one restart kept", ok, got.restarts)
	}
	if len(r.restarts) != 2 {
		t.Errorf("allowRestart changed the original restarts to %v", r.restarts)
	}
}

// TestLeaderRunWithRestartDone は、起動し直さなかった（ほかの操作がもう起動していた）ときだけ、その起動し直しを
// 上限の数から外すことを確かめる。
func TestLeaderRunWithRestartDone(t *testing.T) {
	t0 := time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)
	r := leaderRun{restarting: true, restarts: []time.Time{t0, t0.Add(time.Second)}}
	got := r.withRestartDone(restartDone{name: "a", at: t0.Add(time.Second), skipped: true})
	if got.restarting || len(got.restarts) != 1 || !got.restarts[0].Equal(t0) {
		t.Errorf("after a skipped restart = %+v, want not restarting with only the first restart", got)
	}
	if len(r.restarts) != 2 {
		t.Errorf("withRestartDone changed the original restarts to %v", r.restarts)
	}
	if got := r.withRestartDone(restartDone{name: "a", at: t0.Add(time.Second)}); got.restarting || len(got.restarts) != 2 {
		t.Errorf("after a restart = %+v, want not restarting with both restarts", got)
	}
}

// TestNewLeaderLossRequiresDependencies は、欠けた入力を名前で知らせることを確かめる。
func TestNewLeaderLossRequiresDependencies(t *testing.T) {
	_, err := NewLeaderLoss(LeaderLossConfig{})
	if err == nil {
		t.Fatal("NewLeaderLoss with nothing = nil, want an error")
	}
	for _, name := range []string{"Catalog", "Processes", "Logs", "Restarter", "Targets"} {
		if !strings.Contains(err.Error(), name) {
			t.Errorf("error %q does not name %s", err, name)
		}
	}
}
