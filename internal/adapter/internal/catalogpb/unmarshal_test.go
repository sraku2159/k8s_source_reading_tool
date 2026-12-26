package catalogpb_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/catalogpb"
	catalogv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/catalog/v1"
)

func TestUnmarshal(t *testing.T) {
	for name, tc := range map[string]struct {
		in   string
		want int
	}{
		"yaml":                   {"# comment\n---\nsources:\n  - name: a\n  - name: b\n", 2},
		"json":                   {`{"sources": [{"name": "a", "follow": {"refPrefix": "v"}}]}`, 1},
		"directive and end mark": {"%YAML 1.1\n---\nsources:\n  - name: a\n...\n# end\n", 1},
		"empty file":             {"", 0},
		"only comments":          {"# sources:\n#   - name: a\n", 0},
		"dashes inside a string": {"sources:\n  - name: |\n      a\n      ---\n      b\n", 1},
	} {
		t.Run(name, func(t *testing.T) {
			c := catalogv1.SourceCatalog{Sources: []*catalogv1.SourceDefinition{{Name: "stale"}, {}, {}}}
			if err := catalogpb.Unmarshal([]byte(tc.in), &c); err != nil {
				t.Fatal(err)
			}
			if got := len(c.GetSources()); got != tc.want {
				t.Errorf("got %d sources, want %d", got, tc.want)
			}
		})
	}
}

// エラーには、YAML を書いた人が探せる項目の場所を付け、JSON に直したあとの行番号は出さない。
func TestUnmarshalLocatesTheError(t *testing.T) {
	for name, tc := range map[string]struct {
		in, field, reason string
	}{
		"unknown field in an item": {"sources:\n  - name: a\n  - nme: b\n", "sources[1]", `"nme"`},
		"wrong type in an item":    {"sources:\n  - name: [a]\n", "sources[0]", "name"},
		"unknown top-level field":  {"source:\n  - name: a\n", "source", `"source"`},
		"not a list":               {"sources: a\n", "sources", "a"},
		"duplicate key":            {"sources:\n  - name: a\n    name: b\n", "", `"name"`},
		"second document":          {"sources:\n  - name: a\n---\nsources: []\n", "", "one document"},
		"after an empty document":  {"---\r\n# note\r\n---\r\nsources:\r\n  - name: a\r\n", "", "one document"},
		"after an end mark":        {"sources: []\n...\nsources:\n  - name: b\n", "", "one document"},
		"not a mapping":            {"- name: a\n", "", ""},
		"broken yaml":              {"sources: [", "", "yaml"},
	} {
		t.Run(name, func(t *testing.T) {
			err := catalogpb.Unmarshal([]byte(tc.in), &catalogv1.SourceCatalog{})
			if err == nil {
				t.Fatal("got no error")
			}
			var fe *catalogpb.FieldError
			field := ""
			if errors.As(err, &fe) {
				field = fe.Field
			}
			if field != tc.field {
				t.Errorf("got field %q, want %q (%v)", field, tc.field, err)
			}
			if !strings.Contains(err.Error(), tc.reason) || strings.Contains(err.Error(), "proto:") || strings.Contains(err.Error(), "(line 1") {
				t.Errorf("got %q, want the reason %q without the position in the JSON", err, tc.reason)
			}
		})
	}
}
