// Package probes は、port.FactSource の、観測する箇所の定義を参照先のソースに置けたかを調べる実装。置けたかは
// port.ProbeCatalog が決める。
package probes

import (
	"context"
	"fmt"
	"strings"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// Name は登録名。
const Name = "probes"

// Source は port.FactSource の実装。
type Source struct {
	catalog port.ProbeCatalog
}

var _ port.FactSource = Source{}

// New は、catalog の定義を調べる Source を返す。
func New(catalog port.ProbeCatalog) (Source, error) {
	if catalog == nil {
		return Source{}, fmt.Errorf("probe facts: no catalog: %w", domain.ErrInvalidArgument)
	}
	return Source{catalog: catalog}, nil
}

// Kinds は port.FactSource を満たす。
func (s Source) Kinds() []domain.FactKind { return []domain.FactKind{domain.FactProbes} }

// Facts は port.FactSource を満たす。ソースを読めなかった定義があれば、どの事実も「分からなかった」にする。
func (s Source) Facts(ctx context.Context, target domain.FactTarget, keys []domain.FactKey) (domain.Facts, error) {
	if err := ctx.Err(); err != nil {
		return domain.Facts{}, err
	}
	if len(keys) == 0 {
		return domain.Facts{}, nil
	}
	if target.Source.Commit == "" {
		return domain.Facts{}, fmt.Errorf("probe facts: %s has no commit: %w", target.Component, domain.ErrNotReady)
	}
	placed, err := s.catalog.ProbesFor(ctx, target.Component, target.Source)
	if err != nil {
		return domain.Facts{}, fmt.Errorf("probe facts: %w", err)
	}
	unplaced, err := s.catalog.UnplacedFor(ctx, target.Component, target.Source)
	if err != nil {
		return domain.Facts{}, fmt.Errorf("probe facts: %w", err)
	}
	placedIDs := make([]string, len(placed))
	for i, p := range placed {
		placedIDs[i] = string(p.ID)
	}
	unplacedIDs := make([]string, len(unplaced))
	for i, u := range unplaced {
		if u.Reason == domain.UnplacedSourceUnreadable {
			return domain.Facts{}, fmt.Errorf("probe facts: the source of %s cannot be read", target.Component)
		}
		unplacedIDs[i] = string(u.Probe.ID)
	}
	return factsOf(keys, map[domain.FactKey][]string{domain.FactProbesPlaced: placedIDs, domain.FactProbesUnplaced: unplacedIDs}), nil
}

// factsOf は、事実の名前ごとの観測する箇所の ID から、keys の事実を作る。
func factsOf(keys []domain.FactKey, ids map[domain.FactKey][]string) domain.Facts {
	var out domain.Facts
	for _, k := range keys {
		list, known := ids[k]
		switch {
		case !known:
			out.SetUnknown(k, fmt.Sprintf("%q is not a fact of the probes", k))
		case len(list) == 0:
			out.SetAbsent(k)
		default:
			out.Set(k, strings.Join(list, " "))
		}
	}
	return out
}
