package docsformat_test

import (
	"slices"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/docsformat"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// ブランチは、リリース、リリース前、最新の順に探す。
func TestBuiltinBranches(t *testing.T) {
	got := docsformat.Builtin().BranchesFor(domain.KubeVersion{Major: 1, Minor: 37})
	if want := []string{"release-1.37", "dev-1.37", "main"}; !slices.Equal(got, want) {
		t.Errorf("BranchesFor = %q, want %q", got, want)
	}
}

func TestLoadRejectsInvalidFiles(t *testing.T) {
	for name, b := range map[string]string{
		"unknown field":   "branches: [main]\nbranch: main\n",
		"duplicate field": "branches: [main]\nbranches: [dev]\n",
		"invalid format":  "branches: [main]\nshortcodes:\n  - {name: note, render: shell}\n",
		"empty":           "",
		"not yaml":        "branches: [",
	} {
		t.Run(name, func(t *testing.T) {
			if f, err := docsformat.Load([]byte(b)); err == nil {
				t.Errorf("Load = %+v, want an error", f)
			}
		})
	}
}
