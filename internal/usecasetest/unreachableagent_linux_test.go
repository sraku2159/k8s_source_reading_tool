//go:build linux

package usecasetest_test

import (
	"strings"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// 1つのコンテナのエージェントにつながらなくなっても、Status は、ほかのコンポーネントの状態をいつもどおり返し、つながらない
// コンポーネントの行には、状態の代わりに読めなかった理由を入れる。kube-controller-manager だけを、エージェントの API（mTLS）の
// 向こうの本物のプロセスにして、その待ち受けを閉じる。
func TestStatusWhileAnAgentIsUnreachable(t *testing.T) {
	ctx := testContext(t)
	h := newHarness(t, upstreamDefault())
	f := recordStarts(t, h)
	if _, err := h.start(ctx, tag("v1.37.0")); err != nil {
		t.Fatal(err)
	}
	a, _ := startSleeping(t, kcm)
	h.config.Processes = oneProcess{ProcessSupervisor: h.runtime, name: kcm, real: a.client}
	restartAndRestore(t, h, f)
	running := func(agentDown bool) {
		t.Helper()
		states, err := h.cluster.Status(ctx)
		if err != nil {
			t.Fatalf("Status (agent down: %t) = %v", agentDown, err)
		}
		if len(states) < 2 {
			t.Fatalf("Status = %+v, want every component", states)
		}
		for _, s := range states {
			if agentDown && s.Component == string(kcm) {
				if s.State != "" || s.Process != "" || !strings.Contains(s.StateError, domain.ErrAgentUnreachable.Error()) {
					t.Errorf("the row of %s = %+v, want no state and why it cannot be read", kcm, s)
				}
			} else if s.Process != string(domain.StateRunning) || s.StateError != "" {
				t.Errorf("the row of %s (agent down: %t) = %+v, want it to be running", s.Component, agentDown, s)
			}
		}
	}
	running(false)
	if err := a.server.Close(); err != nil {
		t.Fatal(err)
	}
	running(true)
}
