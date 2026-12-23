package domain_test

import (
	"errors"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// movedTarget は、ソースに plugin/cmd/x があれば、そちらをビルドする定義。
func movedTarget() domain.ComponentDefinition {
	return domain.ComponentDefinition{Name: "x", BuildTarget: "cmd/x", BuildTargets: []domain.Candidate[string]{
		{ID: "plugin", When: []domain.Condition{{Fact: "file:plugin/cmd/x", Op: domain.OpPresent}}, Value: "plugin/cmd/x"},
	}}
}

func TestChooseBuildTarget(t *testing.T) {
	key := domain.FactKey("file:plugin/cmd/x")
	for name, c := range map[string]struct {
		set  func(*domain.Facts)
		want string
		err  error
	}{
		"the directory exists": {set: func(f *domain.Facts) { f.Set(key, "") }, want: "plugin/cmd/x"},
		"no directory":         {set: func(f *domain.Facts) { f.SetAbsent(key) }, want: "cmd/x"},
		"unreadable":           {set: func(f *domain.Facts) { f.SetUnknown(key, "permission denied") }, err: domain.ErrNotReady},
	} {
		t.Run(name, func(t *testing.T) {
			var facts domain.Facts
			c.set(&facts)
			got, err := domain.ChooseBuildTarget(movedTarget(), facts)
			if got != c.want || !errors.Is(err, c.err) {
				t.Errorf("ChooseBuildTarget = %q, %v, want %q, %v", got, err, c.want, c.err)
			}
		})
	}
	if got := domain.BuildTargetFactKeys(movedTarget()); len(got) != 1 || got[0] != key {
		t.Errorf("BuildTargetFactKeys = %q, want %q", got, key)
	}
}

func TestValidateCatalogBuildTargets(t *testing.T) {
	if err := domain.ValidateCatalog([]domain.ComponentDefinition{movedTarget()}); err != nil {
		t.Errorf("ValidateCatalog: %v", err)
	}
	for name, change := range map[string]func(*domain.Candidate[string]){
		"no target":                  func(c *domain.Candidate[string]) { c.Value = "" },
		"no ID":                      func(c *domain.Candidate[string]) { c.ID = "" },
		"fact known after the build": func(c *domain.Candidate[string]) { c.When[0].Fact = "flag:--a" },
	} {
		def := movedTarget()
		change(&def.BuildTargets[0])
		if err := domain.ValidateCatalog([]domain.ComponentDefinition{def}); !errors.Is(err, domain.ErrInvalidArgument) {
			t.Errorf("%s: error = %v, want ErrInvalidArgument", name, err)
		}
	}
}
