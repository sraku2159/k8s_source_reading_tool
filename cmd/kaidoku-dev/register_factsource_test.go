package main

import (
	"maps"
	"slices"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

// 登録した出どころは、事実の種類が重ならず、1つの FactCollector にまとめられる。まだ何もビルドしていなければ、どの事実も
// 理由つきの「分からない」になる。
func TestFactSourceRegistration(t *testing.T) {
	sources, err := factSources.All(Env{WorkDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	c, err := usecase.NewFactCollector(slices.Collect(maps.Values(sources))...)
	if err != nil {
		t.Fatal(err)
	}
	keys := []domain.FactKey{"flag:--secure-port", "flag-default:--secure-port", "flag-accepted:--secure-port", domain.FactHelpOutput, domain.FactGoVersion, "dwarf-type:runtime.g", "dwarf-field:runtime.g#goid", "api:v1"}
	target := domain.FactTarget{Component: "kube-apiserver", Source: domain.ResolvedSource{Commit: "0123456789012345678901234567890123456789"}}
	facts, err := c.Collect(t.Context(), target, keys)
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range keys {
		if state, reason := facts.State(k); state != domain.FactUnknown || reason == "" {
			t.Errorf("%s = %s %q, want unknown with a reason before the first build", k, state, reason)
		}
	}
}
