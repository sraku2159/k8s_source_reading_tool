package usecase

import (
	"reflect"
	"slices"
	"testing"
	"time"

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

func TestNewStep(t *testing.T) {
	rules := []port.CorrelationRule{keysRule{keys: []domain.CorrelationKey{{Kind: domain.KeyResourceVersion, Value: "1"}}}}
	step, _ := newStep(rules, "s2", domain.Event{Component: "kube-apiserver", Function: "f"}, "watch")
	if step.ID != "s2" || step.Kind != "watch" || step.Function != "f" || len(step.Keys) != 1 {
		t.Errorf("newStep = %+v", step)
	}
}

func TestObservedObjectsSkipsAccesses(t *testing.T) {
	got := observedObjects(nameIdentifier{}, []domain.Observation{
		domain.ObservedEvent(domain.Event{Function: "f"}),
		domain.ObservedAccess(domain.Access{Component: "kube-proxy"}),
	})
	if len(got) != 2 || len(got[0]) != 1 || got[0][0].Name != "f" || got[1] != nil {
		t.Errorf("observedObjects = %v", got)
	}
}

// 詳しく記録する関数の中を観測する定義だけを DetailFull にする（#598）。コンポーネントが違えば変えない。元の定義は
// 書き換えない。
func TestWithDetailedFunctions(t *testing.T) {
	probes := []domain.Probe{
		{ID: "entry", Function: "p.sync", Detail: domain.DetailStep},
		{ID: "line", Function: "p.sync", File: "p/sync.go", Line: 10, Detail: domain.DetailStep},
		{ID: "other", Function: "p.other", Detail: domain.DetailStep},
	}
	detailed := []domain.DetailedFunction{{Component: "kcm", Function: "p.sync"}, {Component: "sched", Function: "p.other"}}
	got := withDetailedFunctions(probes, "kcm", detailed)
	want := []domain.DetailLevel{domain.DetailFull, domain.DetailFull, domain.DetailStep}
	for i, p := range got {
		if p.Detail != want[i] {
			t.Errorf("probe %s: Detail = %q, want %q", p.ID, p.Detail, want[i])
		}
	}
	if probes[0].Detail != domain.DetailStep {
		t.Error("withDetailedFunctions changed its input")
	}
	if got := withDetailedFunctions(probes, "kcm", nil); got[0].Detail != domain.DetailStep {
		t.Errorf("without detailed functions: Detail = %q, want step", got[0].Detail)
	}
}

// 追跡と接続の観測が流したものを、観測か捨てた数の知らせのどちらか1つにする。決まりを満たさないものは、黙って
// 捨てずに1件の知らせにする。
func TestRecordsFromSessions(t *testing.T) {
	at := time.Unix(5, 0)
	lost := domain.LostEvents{Component: "kube-proxy", Time: at, Count: 3}
	cases := []struct {
		name string
		got  recorded
		want recorded
	}{
		{"tracer event", tracerRecord(domain.TracedEvent(domain.Event{Function: "f"}), "kcm"), observedRecord(domain.ObservedEvent(domain.Event{Function: "f"}))},
		{"tracer lost", tracerRecord(domain.TracerLost(lost), "kcm"), lostRecord(lost)},
		{"tracer empty", tracerRecord(domain.TracerEvent{}, "kcm"), lostRecord(domain.LostEvents{Component: "kcm", Count: 1})},
		{"tracer zero count", tracerRecord(domain.TracerLost(domain.LostEvents{Component: "kcm", Time: at}), "kcm"), lostRecord(domain.LostEvents{Component: "kcm", Count: 1})},
		{"net lost", netRecord(domain.NetEvent{Lost: &lost}), lostRecord(lost)},
		{"net empty", netRecord(domain.NetEvent{}), lostRecord(domain.LostEvents{Count: 1})},
		{"net access without a flow", netRecord(domain.NetEvent{Access: &domain.Access{Component: "kube-proxy", Time: at}}), lostRecord(domain.LostEvents{Component: "kube-proxy", Time: at, Count: 1})},
		{"net zero count", netRecord(domain.NetEvent{Lost: &domain.LostEvents{Component: "kube-proxy", Time: at}}), lostRecord(domain.LostEvents{Component: "kube-proxy", Time: at, Count: 1})},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if !reflect.DeepEqual(c.got, c.want) {
				t.Errorf("got %+v, want %+v", c.got, c.want)
			}
		})
	}
}
