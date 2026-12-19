package fake_test

import (
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/correlationrule/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func event(probe domain.ProbeID, key string) domain.Observation {
	return timed(probe, key, 0)
}

func timed(probe domain.ProbeID, key string, sec int64) domain.Observation {
	e := domain.Event{Probe: probe, Component: "kube-controller-manager", Time: time.Unix(sec, 0)}
	if key != "" {
		e.Extracted = map[string]string{"key": key}
	}
	return domain.ObservedEvent(e)
}

// access は、ルールが扱わない変種の観測。
func access(sec int64) domain.Observation {
	return domain.ObservedAccess(domain.Access{Component: "kube-controller-manager", Time: time.Unix(sec, 0)})
}

func TestContract(t *testing.T) {
	for _, inOrder := range []bool{false, true} {
		t.Run(map[bool]string{false: "Unordered", true: "Ordered"}[inOrder], func(t *testing.T) {
			runContract(t, inOrder)
		})
	}
}

func runContract(t *testing.T, inOrder bool) {
	contract.RunCorrelationRule(t, func(t *testing.T) contract.CorrelationRuleFixture {
		return contract.CorrelationRuleFixture{
			Rule: fake.Rule{RuleName: "workqueue-key", Kind: domain.KeyWorkqueueKey, Field: "key", MergeProbe: "add", InOrder: inOrder},
			Linked: []contract.ObservationPair{
				{From: event("add", "default/web"), To: event("get", "default/web")},
			},
			Unlinked: []contract.ObservationPair{
				{From: event("add", "default/web"), To: event("get", "default/db")},
				{From: event("add", ""), To: event("get", "")},
				{From: event("add", "default/web"), To: access(0)},
			},
			MergeObservations: []domain.Observation{
				event("add", "default/web"),
				access(0),
				event("add", "default/db"),
				event("add", "default/web"),
				event("get", "default/web"),
				event("add", "default/db"),
				event("add", "default/cache"),
			},
			WantMerges: [][]int{{0, 3}, {2, 5}},
			// 追加の後の同じキーの取り出しが2回ある。前後を表すときは、近い1回だけに結ぶ。
			SelectObservations: []domain.Observation{
				timed("add", "default/web", 1),
				timed("get", "default/web", 2),
				timed("get", "default/web", 3),
				access(2),
			},
			WantSelected: map[bool][][2]int{
				false: {{0, 1}, {0, 2}, {1, 0}, {1, 2}, {2, 0}, {2, 1}},
				true:  {{0, 1}, {1, 2}},
			}[inOrder],
		}
	})
}
