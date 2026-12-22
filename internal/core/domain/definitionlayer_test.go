package domain_test

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// def は、重ね方を確かめるための定義。ID と値だけを持つ。
type def struct{ id, value string }

func defID(d def) string { return d.id }

func values(ds []def) []string {
	out := make([]string, len(ds))
	for i, d := range ds {
		out[i] = d.id + "=" + d.value
	}
	return out
}

func TestOverlayDefinitions(t *testing.T) {
	builtin := []def{{"a", "1"}, {"b", "1"}, {"c", "1"}}
	noEmpty := func(ds []def) error {
		for _, d := range ds {
			if d.value == "" {
				return errors.New("value of " + d.id + " is empty")
			}
		}
		return nil
	}
	for _, tc := range []struct {
		name         string
		external     domain.DefinitionLayer[def]
		want         []string
		usedExternal bool
		replaced     []string
		added        []string
		errs         []string
	}{
		{
			name: "no external definitions",
			want: []string{"a=1", "b=1", "c=1"},
		},
		{
			name:         "replace and add",
			external:     domain.DefinitionLayer[def]{Files: []string{"components/x.yaml"}, Items: []def{{"d", "2"}, {"b", "2"}}},
			want:         []string{"a=1", "b=2", "c=1", "d=2"},
			usedExternal: true,
			replaced:     []string{"b"},
			added:        []string{"d"},
		},
		{
			name:         "an empty file changes nothing but is still used",
			external:     domain.DefinitionLayer[def]{Files: []string{"components/empty.yaml"}},
			want:         []string{"a=1", "b=1", "c=1"},
			usedExternal: true,
		},
		{
			name: "read errors keep the builtin definitions",
			external: domain.DefinitionLayer[def]{
				Files:  []string{"components/x.yaml"},
				Items:  []def{{"b", "2"}},
				Errors: []domain.DefinitionError{{File: "components/x.yaml", Field: "components[0].nme", Reason: "unknown field"}},
			},
			want: []string{"a=1", "b=1", "c=1"},
			errs: []string{"components components/x.yaml components[0].nme: unknown field"},
		},
		{
			name:     "duplicate external IDs keep the builtin definitions",
			external: domain.DefinitionLayer[def]{Files: []string{"x.yaml", "y.yaml"}, Items: []def{{"b", "2"}, {"b", "3"}}},
			want:     []string{"a=1", "b=1", "c=1"},
			errs:     []string{"duplicate IDs b"},
		},
		{
			name:     "an external definition without an ID keeps the builtin definitions",
			external: domain.DefinitionLayer[def]{Files: []string{"x.yaml"}, Items: []def{{"", "2"}}},
			want:     []string{"a=1", "b=1", "c=1"},
			errs:     []string{"has no ID"},
		},
		{
			name:     "combined definitions that fail validation keep the builtin definitions",
			external: domain.DefinitionLayer[def]{Files: []string{"x.yaml"}, Items: []def{{"a", ""}}},
			want:     []string{"a=1", "b=1", "c=1"},
			errs:     []string{"value of a is empty"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := domain.OverlayDefinitions("components", builtin, tc.external, defID, noEmpty)
			if err != nil {
				t.Fatalf("OverlayDefinitions: %v", err)
			}
			if !slices.Equal(values(got.Items), tc.want) {
				t.Errorf("Items = %v, want %v", values(got.Items), tc.want)
			}
			if got.UsedExternal != tc.usedExternal {
				t.Errorf("UsedExternal = %v, want %v", got.UsedExternal, tc.usedExternal)
			}
			if !slices.Equal(got.Replaced, tc.replaced) || !slices.Equal(got.Added, tc.added) {
				t.Errorf("Replaced, Added = %v, %v, want %v, %v", got.Replaced, got.Added, tc.replaced, tc.added)
			}
			if len(got.Errors) != len(tc.errs) {
				t.Fatalf("Errors = %v, want %d errors", got.Errors, len(tc.errs))
			}
			for i, e := range got.Errors {
				if e.Kind != "components" {
					t.Errorf("Errors[%d].Kind = %q, want components", i, e.Kind)
				}
				if !strings.Contains(e.Error(), tc.errs[i]) {
					t.Errorf("Errors[%d] = %q, want it to contain %q", i, e.Error(), tc.errs[i])
				}
			}
		})
	}
}

func TestOverlayDefinitionsDoesNotChangeTheBuiltinSlice(t *testing.T) {
	builtin := []def{{"a", "1"}}
	got, err := domain.OverlayDefinitions("probes", builtin, domain.DefinitionLayer[def]{}, defID, nil)
	if err != nil {
		t.Fatal(err)
	}
	got.Items[0].value = "changed"
	if builtin[0].value != "1" {
		t.Errorf("the builtin slice was changed: %v", builtin)
	}
}

func TestOverlayDefinitionsRejectsInvalidBuiltinDefinitions(t *testing.T) {
	for _, tc := range []struct {
		name     string
		builtin  []def
		validate func([]def) error
	}{
		{name: "duplicate IDs", builtin: []def{{"a", "1"}, {"a", "2"}}},
		{name: "fails validation", builtin: []def{{"a", "1"}}, validate: func([]def) error { return errors.New("bad") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := domain.OverlayDefinitions("rules", tc.builtin, domain.DefinitionLayer[def]{}, defID, tc.validate); err == nil {
				t.Error("OverlayDefinitions returned no error for invalid builtin definitions")
			}
		})
	}
}
