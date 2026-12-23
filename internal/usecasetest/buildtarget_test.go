package usecasetest_test

import (
	"errors"
	"testing"

	factfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/factsource/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

// TestStartChoosesTheBuildTarget は、ビルドの対象を、参照先のソースの事実から選ぶことを確かめる。Rebuild でも同じ対象にする。
// 事実が分からなければ、違うものをビルドせずに失敗にする。
func TestStartChoosesTheBuildTarget(t *testing.T) {
	const key, old = "file:plugin/cmd/kube-scheduler", "plugin/cmd/kube-scheduler"
	scheduler := domain.ComponentName("kube-scheduler")
	for name, c := range map[string]struct {
		set  func(*factfake.Source)
		want string
		err  error
	}{
		"old source":        {set: func(s *factfake.Source) { s.Set(scheduler, key, "") }, want: old},
		"new source":        {set: func(*factfake.Source) {}, want: "cmd/kube-scheduler"},
		"unreadable source": {set: func(s *factfake.Source) { s.Fail(errors.New("no such disk")) }, err: domain.ErrNotReady},
	} {
		t.Run(name, func(t *testing.T) {
			files := factfake.New(domain.FactFile)
			c.set(files)
			facts, err := usecase.NewFactCollector(files)
			if err != nil {
				t.Fatal(err)
			}
			h := newHarness(t, upstreamDefault(), withFacts(facts), withDefinitions(func(def *domain.ComponentDefinition) {
				if def.Name == scheduler {
					def.BuildTargets = []domain.Candidate[string]{{ID: "plugin", When: []domain.Condition{{Fact: key, Op: domain.OpPresent}}, Value: old}}
				}
			}))
			ctx := testContext(t)
			if _, err := h.cluster.Start(ctx, domain.StartSpec{}); !errors.Is(err, c.err) {
				t.Fatalf("Start: %v, want %v", err, c.err)
			}
			if c.err != nil {
				if got := h.observed.planList(scheduler); len(got) != 0 {
					t.Errorf("built %q without knowing the target", got[0].Target)
				}
				return
			}
			if _, err := h.cluster.Rebuild(ctx, scheduler, domain.Settings{}); err != nil {
				t.Fatal(err)
			}
			plans := h.observed.planList(scheduler)
			if len(plans) != 2 {
				t.Fatalf("got %d builds, want 2", len(plans))
			}
			for _, p := range plans {
				if p.Target != c.want {
					t.Errorf("target = %q, want %q", p.Target, c.want)
				}
			}
		})
	}
}
