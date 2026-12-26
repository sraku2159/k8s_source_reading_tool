package usecase

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// FactCollector は、候補を選ぶのに要る事実を、出どころ（port.FactSource）から集める
// （docs/decisions/0036-dynamic-capabilities.md の案B）。要る事実の名前は domain.CandidateFactKeys で決め、集めた事実は
// domain.SelectCandidate に渡す。状態を持たないので、並行に使ってよい。
type FactCollector struct {
	sources []port.FactSource
	// byKind は、種類から sources の添え字へ。
	byKind map[domain.FactKind]int
}

// NewFactCollector は FactCollector を返す。同じ種類を2つの出どころが受け持っていれば domain.ErrInvalidArgument を返す。
func NewFactCollector(sources ...port.FactSource) (*FactCollector, error) {
	c := &FactCollector{sources: slices.Clone(sources), byKind: map[domain.FactKind]int{}}
	for i, s := range sources {
		if s == nil {
			return nil, errors.New("facts: a source is nil")
		}
		for _, kind := range s.Kinds() {
			if _, dup := c.byKind[kind]; dup {
				return nil, fmt.Errorf("facts: two sources collect %q: %w", kind, domain.ErrInvalidArgument)
			}
			c.byKind[kind] = i
		}
	}
	return c, nil
}

// Collect は、target について keys の事実を集める。要る出どころだけに聞く（起動オプションの条件だけなら、バイナリの DWARF
// は読まない）。1つの出どころが失敗しても、ほかの出どころの事実は返し、失敗した出どころの事実は理由を付けて
// domain.FactUnknown にする。受け持つ出どころがない種類の事実も同じにする。error を返すのは ctx が終わったときだけ。
func (c *FactCollector) Collect(ctx context.Context, target domain.FactTarget, keys []domain.FactKey) (domain.Facts, error) {
	var out domain.Facts
	perSource := make([][]domain.FactKey, len(c.sources))
	for _, k := range slices.Compact(slices.Sorted(slices.Values(keys))) {
		kind, _ := k.Split()
		i, ok := c.byKind[kind]
		if !ok {
			out.SetUnknown(k, fmt.Sprintf("nothing collects facts of kind %q", kind))
			continue
		}
		perSource[i] = append(perSource[i], k)
	}
	for i, wanted := range perSource {
		if len(wanted) == 0 {
			continue
		}
		facts, err := c.sources[i].Facts(ctx, target, wanted)
		if ctxErr := ctx.Err(); ctxErr != nil {
			return domain.Facts{}, fmt.Errorf("facts of %s: %w", target.Component, ctxErr)
		}
		if err != nil {
			facts = failedFacts(wanted, err)
		}
		out = out.Merge(facts)
	}
	return out, nil
}

// failedFacts は、keys をすべて、出どころのエラー err のために分からなかったことにした事実を返す。
func failedFacts(keys []domain.FactKey, err error) domain.Facts {
	var f domain.Facts
	for _, k := range keys {
		f.SetUnknownError(k, err)
	}
	return f
}

// unknownFacts は、keys をすべて、理由 reason で分からなかったことにした事実を返す。
func unknownFacts(keys []domain.FactKey, reason string) domain.Facts {
	var f domain.Facts
	for _, k := range keys {
		f.SetUnknown(k, reason)
	}
	return f
}
