// Package fake は port.ProbeCatalog の偽の実装。参照先によらず、渡された定義を返す。
package fake

import (
	"context"
	"slices"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// Catalog は port.ProbeCatalog の偽の実装。
type Catalog struct {
	probes []domain.Probe
}

var _ port.ProbeCatalog = (*Catalog)(nil)

// New は probes を持つ Catalog を返す。
func New(probes ...domain.Probe) *Catalog {
	return &Catalog{probes: slices.Clone(probes)}
}

// ProbesFor は port.ProbeCatalog を満たす。
func (c *Catalog) ProbesFor(_ context.Context, component domain.ComponentName, _ domain.ResolvedSource) ([]domain.Probe, error) {
	var out []domain.Probe
	for _, p := range c.probes {
		if p.Component == component {
			out = append(out, p)
		}
	}
	return out, nil
}
