package probes_test

import (
	"errors"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/factsource/probes"
	probefake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/probecatalog/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

var target = domain.FactTarget{Component: "kube-scheduler", Source: domain.ResolvedSource{Commit: "c1"}}

func probe(id string) domain.Probe {
	return domain.Probe{ID: domain.ProbeID(id), Component: target.Component}
}

func newSource(t *testing.T, c *probefake.Catalog) probes.Source {
	t.Helper()
	s, err := probes.New(c)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestFactSourceContract(t *testing.T) {
	contract.RunFactSource(t, func(t *testing.T) contract.FactSourceFixture {
		return contract.FactSourceFixture{
			Source:  newSource(t, probefake.New(probe("a"), probe("b"))),
			Target:  target,
			Present: map[domain.FactKey]string{domain.FactProbesPlaced: "a b"},
			Absent:  []domain.FactKey{domain.FactProbesUnplaced},
		}
	})
}

func TestUnplacedProbes(t *testing.T) {
	unplaced := func(id string, r domain.UnplacedReason) domain.UnplacedProbe {
		return domain.UnplacedProbe{Probe: probe(id), Reason: r}
	}
	keys := []domain.FactKey{domain.FactProbesPlaced, domain.FactProbesUnplaced}
	facts, err := newSource(t, probefake.New().WithUnplaced(unplaced("x", domain.UnplacedFunctionMissing), unplaced("y", domain.UnplacedLineNotFound))).
		Facts(t.Context(), target, keys)
	if err != nil {
		t.Fatal(err)
	}
	if state, _ := facts.State(domain.FactProbesPlaced); state != domain.FactAbsent {
		t.Errorf("placed = %s, want absent", state)
	}
	if got, _ := facts.Get(domain.FactProbesUnplaced); got != "x y" {
		t.Errorf("unplaced = %q, want %q", got, "x y")
	}
	if _, err := newSource(t, probefake.New().WithUnplaced(unplaced("x", domain.UnplacedSourceUnreadable))).Facts(t.Context(), target, keys); err == nil {
		t.Error("Facts of an unreadable source succeeded, want an error")
	}
	if _, err := newSource(t, probefake.New()).Facts(t.Context(), domain.FactTarget{}, keys); !errors.Is(err, domain.ErrNotReady) {
		t.Errorf("Facts without a commit = %v, want ErrNotReady", err)
	}
}
