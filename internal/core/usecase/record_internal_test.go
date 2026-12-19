package usecase

import (
	"slices"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// keysRule は、決まったキーを返す関連付けのルール。Keys のほかは使わない。
type keysRule struct {
	port.CorrelationRule
	keys []domain.CorrelationKey
}

func (r keysRule) Keys(domain.Observation) []domain.CorrelationKey { return r.keys }

// nameIdentifier は、イベントの関数の名前を Name にしたオブジェクトを1つ返す。
type nameIdentifier struct{}

func (nameIdentifier) Objects(e domain.Event) []domain.ObjectRef {
	return []domain.ObjectRef{{Name: e.Function}}
}

func (nameIdentifier) Created(domain.Event) (domain.ObjectRef, bool) {
	return domain.ObjectRef{}, false
}

func TestCorrelationKeys(t *testing.T) {
	a := domain.CorrelationKey{Kind: domain.KeyResourceVersion, Value: "1"}
	b := domain.CorrelationKey{Kind: domain.KeyWorkqueueKey, Value: "default/p"}
	rules := []port.CorrelationRule{keysRule{keys: []domain.CorrelationKey{a, b}}, keysRule{keys: []domain.CorrelationKey{b, a}}}
	if got := correlationKeys(rules, domain.Event{}); !slices.Equal(got, []domain.CorrelationKey{a, b}) {
		t.Errorf("correlationKeys = %v, want [%v %v]", got, a, b)
	}
	if got := correlationKeys(nil, domain.Event{}); got != nil {
		t.Errorf("correlationKeys without rules = %v, want nil", got)
	}
}

func TestNewStepLeavesLostEventsOutOfRules(t *testing.T) {
	rules := []port.CorrelationRule{keysRule{keys: []domain.CorrelationKey{{Kind: domain.KeyResourceVersion, Value: "1"}}}}
	step, values := newStep(rules, "s1", domain.Event{Component: "kube-apiserver", Lost: 3}, "watch")
	if step.Lost != 3 || step.Keys != nil || step.Kind != "" || values.Frames != nil {
		t.Errorf("newStep of a lost event = %+v, %+v", step, values)
	}
	step, _ = newStep(rules, "s2", domain.Event{Component: "kube-apiserver", Function: "f"}, "watch")
	if step.ID != "s2" || step.Kind != "watch" || step.Function != "f" || len(step.Keys) != 1 {
		t.Errorf("newStep = %+v", step)
	}
}

func TestEventObjectsSkipsLostEvents(t *testing.T) {
	got := observedObjects(nameIdentifier{}, []domain.Observation{
		domain.ObservedEvent(domain.Event{Function: "f"}),
		domain.ObservedEvent(domain.Event{Function: "g", Lost: 1}),
		domain.ObservedAccess(domain.Access{Component: "kube-proxy"}),
	})
	if len(got) != 3 || len(got[0]) != 1 || got[0][0].Name != "f" || got[1] != nil || got[2] != nil {
		t.Errorf("observedObjects = %v", got)
	}
}
