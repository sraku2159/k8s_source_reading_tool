// Package fake は port.ProbeCatalog のフェイク実装。参照先によらず、渡された定義と、置けなかった定義を返す。
package fake

import (
	"context"
	"slices"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// Catalog は port.ProbeCatalog のフェイク実装。
type Catalog struct {
	probes   []domain.Probe
	unplaced []domain.UnplacedProbe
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

// IDs は port.ProbeCatalog を満たす。
func (c *Catalog) IDs(_ context.Context, component domain.ComponentName) ([]domain.ProbeID, error) {
	var out []domain.ProbeID
	for _, p := range c.probes {
		if p.Component == component {
			out = append(out, p.ID)
		}
	}
	for _, u := range c.unplaced {
		if u.Probe.Component == component {
			out = append(out, u.Probe.ID)
		}
	}
	return out, nil
}

// Check は port.ProbeCatalog を満たす。ソースは読まず、WithUnplaced で渡した「関数がない」定義と同じ関数を観測する定義だけを、
// 置けないとみなす。
func (c *Catalog) Check(_ context.Context, p domain.Probe, _ domain.ResolvedSource) (domain.UnplacedProbe, bool, error) {
	for _, u := range c.unplaced {
		if u.Reason == domain.UnplacedFunctionMissing && u.Probe.Component == p.Component && u.Probe.Function == p.Function {
			return domain.UnplacedProbe{Probe: p, Point: p.Point(), Reason: u.Reason}, true, nil
		}
	}
	return domain.UnplacedProbe{}, false, nil
}

// WithUnplaced は、UnplacedFor が置けなかった定義として unplaced も返す Catalog を返す。c は変えない。unplaced の ID は、
// New に渡した定義の ID と重ねない（port.ProbeCatalog の決まり）。
func (c *Catalog) WithUnplaced(unplaced ...domain.UnplacedProbe) *Catalog {
	return &Catalog{probes: slices.Clone(c.probes), unplaced: append(slices.Clone(c.unplaced), unplaced...)}
}

// UnplacedFor は port.ProbeCatalog を満たす。参照先によらず、WithUnplaced で渡したもののうち component のものを返す。
func (c *Catalog) UnplacedFor(_ context.Context, component domain.ComponentName, _ domain.ResolvedSource) ([]domain.UnplacedProbe, error) {
	var out []domain.UnplacedProbe
	for _, u := range c.unplaced {
		if u.Probe.Component == component {
			out = append(out, u)
		}
	}
	return out, nil
}
