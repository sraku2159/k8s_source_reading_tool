package main

import (
	"testing"

	correlationbuiltin "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/correlationrule/builtin"
	probebuiltin "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/probecatalog/builtin"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// 組み込みの関連付けのルールが読む値は、組み込みの観測する箇所の定義が取り出す値と合っている。
// 2つは別のアダプタなので、両方を組み立てるここで確かめる。定義にまだない観測箇所（予約した ID）は飛ばす。
func TestBuiltinCorrelationRulesMatchProbeCatalog(t *testing.T) {
	extracted := map[domain.ProbeID]map[string]bool{}
	for _, p := range probebuiltin.Probes() {
		names := map[string]bool{}
		for _, x := range p.Extract {
			names[x.Name] = true
		}
		extracted[p.ID] = names
	}
	check := func(rule string, ep correlationbuiltin.Endpoint) {
		names, ok := extracted[ep.Probe]
		if !ok {
			return
		}
		for _, f := range ep.Fields {
			if f != correlationbuiltin.FieldGoroutine && !names[f] {
				t.Errorf("rule %s reads %q from probe %s, which the probe catalog does not extract", rule, f, ep.Probe)
			}
		}
	}
	found := 0
	for _, d := range correlationbuiltin.Definitions() {
		var eps []correlationbuiltin.Endpoint
		for _, e := range d.Edges {
			eps = append(eps, e.From, e.To)
		}
		if d.Merge != nil {
			eps = append(eps, d.Merge.Add...)
			eps = append(eps, d.Merge.Drain...)
		}
		for _, ep := range eps {
			if _, ok := extracted[ep.Probe]; ok {
				found++
			}
			check(d.Name, ep)
		}
	}
	if found == 0 {
		t.Fatal("no rule endpoint matches a probe in the catalog")
	}
}
