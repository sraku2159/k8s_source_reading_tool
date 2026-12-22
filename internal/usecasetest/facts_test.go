package usecasetest_test

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	factfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/factsource/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

// lockCandidates は、leader election のロックの候補の例（docs/decisions/0036-dynamic-capabilities.md の「機能ごとの決め方」）。
var lockCandidates = []domain.Candidate[string]{
	{ID: "leases", Value: "lease", When: []domain.Condition{
		{Fact: "flag-default:--leader-elect-resource-lock", Op: domain.OpEquals, Value: "leases"},
		{Fact: "api:coordination.k8s.io/v1", Op: domain.OpContains, Value: "leases"},
	}},
	{ID: "endpoints", Value: "endpoints", When: []domain.Condition{
		{Fact: "flag-default:--leader-elect-resource-lock", Op: domain.OpEquals, Value: "endpoints"},
	}},
}

func newFactCollector(t *testing.T) (*usecase.FactCollector, *factfake.Source, *factfake.Source, *factfake.Source) {
	t.Helper()
	flags, binary, api := factfake.New(domain.FactFlag, domain.FactFlagDefault), factfake.New(domain.FactGo), factfake.New(domain.FactAPI)
	c, err := usecase.NewFactCollector(flags, binary, api)
	if err != nil {
		t.Fatal(err)
	}
	return c, flags, binary, api
}

// 候補の条件が見る事実だけを集め、その事実で候補を選べる。同じクラスタでも、コンポーネントごとに答えが違ってよい。
func TestFactCollectorFeedsSelectCandidate(t *testing.T) {
	c, flags, binary, api := newFactCollector(t)
	const newer, older domain.ComponentName = "kube-controller-manager", "kube-scheduler"
	flags.Set(newer, "flag-default:--leader-elect-resource-lock", "leases")
	flags.Set(older, "flag-default:--leader-elect-resource-lock", "endpoints")
	for _, name := range []domain.ComponentName{newer, older} {
		api.Set(name, "api:coordination.k8s.io/v1", "leases")
	}
	keys := domain.CandidateFactKeys(lockCandidates)
	for name, want := range map[domain.ComponentName]string{newer: "leases", older: "endpoints"} {
		facts, err := c.Collect(testContext(t), domain.FactTarget{Component: name}, keys)
		if err != nil {
			t.Fatal(err)
		}
		if s := domain.SelectCandidate(lockCandidates, facts); s.Chosen == nil || s.Chosen.ID != want {
			t.Errorf("%s: Chosen = %+v (%s), want %s", name, s.Chosen, s.Reason(), want)
		}
	}
	if asked := binary.Asked(); len(asked) != 0 {
		t.Errorf("the binary was read for %q, want no read", asked)
	}
}

// 1つの出どころの失敗は、その出どころの事実だけを「分からなかった」にする。
func TestFactCollectorSourceFailure(t *testing.T) {
	c, flags, _, api := newFactCollector(t)
	flags.Set("kube-scheduler", "flag-default:--leader-elect-resource-lock", "leases")
	api.Fail(errors.New("connection refused"))
	facts, err := c.Collect(testContext(t), domain.FactTarget{Component: "kube-scheduler"}, domain.CandidateFactKeys(lockCandidates))
	if err != nil {
		t.Fatal(err)
	}
	s := domain.SelectCandidate(lockCandidates, facts)
	if s.Chosen != nil || !strings.Contains(s.Reason(), "connection refused") {
		t.Errorf("Chosen = %+v, Reason = %q, want no choice because of the refused connection", s.Chosen, s.Reason())
	}
	if v, ok := facts.Get("flag-default:--leader-elect-resource-lock"); !ok || v != "leases" {
		t.Errorf("the flag default = %q, %v, want leases", v, ok)
	}
}

func TestFactCollectorKeys(t *testing.T) {
	c, _, binary, _ := newFactCollector(t)
	binary.Set("etcd", domain.FactGoVersion, "go1.24.13")
	facts, err := c.Collect(testContext(t), domain.FactTarget{Component: "etcd"},
		[]domain.FactKey{domain.FactGoVersion, "moon:phase", domain.FactGoVersion})
	if err != nil {
		t.Fatal(err)
	}
	if want := [][]domain.FactKey{{domain.FactGoVersion}}; !reflect.DeepEqual(binary.Asked(), want) {
		t.Errorf("asked %q, want %q once", binary.Asked(), want)
	}
	if state, reason := facts.State("moon:phase"); state != domain.FactUnknown || !strings.Contains(reason, `"moon"`) {
		t.Errorf("moon:phase = %s %q, want unknown with the kind", state, reason)
	}
}

func TestFactCollectorCanceled(t *testing.T) {
	c, _, _, _ := newFactCollector(t)
	ctx, cancel := context.WithCancel(testContext(t))
	cancel()
	if _, err := c.Collect(ctx, domain.FactTarget{Component: "etcd"}, []domain.FactKey{domain.FactGoVersion}); !errors.Is(err, context.Canceled) {
		t.Errorf("Collect = %v, want context.Canceled", err)
	}
}

func TestNewFactCollectorErrors(t *testing.T) {
	if _, err := usecase.NewFactCollector(factfake.New(domain.FactFlag), factfake.New(domain.FactAPI, domain.FactFlag)); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Errorf("two sources of a kind: %v, want ErrInvalidArgument", err)
	}
	if _, err := usecase.NewFactCollector(nil); err == nil {
		t.Error("a nil source: no error")
	}
}
