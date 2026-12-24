package builtin_test

import (
	"reflect"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/correlationrule/builtin"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// 組み込みの定義（rules.yaml）は読めて、どれも New を通る。
func TestDefinitionsLoad(t *testing.T) {
	defs := builtin.Definitions()
	if len(defs) == 0 {
		t.Fatal("Definitions() is empty")
	}
	for _, d := range defs {
		if _, err := builtin.New(d); err != nil {
			t.Errorf("New(%q) = %v, want nil", d.Name, err)
		}
	}
}

// 組み込みの定義（rules.yaml）が etcd のキーと revision のルールに付ける種類は、KeyEtcdKeyRevision と同じ。
func TestAdapterKeyKinds(t *testing.T) {
	kinds := map[domain.CorrelationKeyKind]bool{}
	for _, d := range builtin.Definitions() {
		kinds[d.Kind] = true
	}
	for _, k := range []domain.CorrelationKeyKind{builtin.KeyEtcdKeyRevision, builtin.KeyPodName} {
		if !kinds[k] {
			t.Errorf("no rule in Definitions() has the kind %q", k)
		}
	}
}

// 呼ぶたびに新しい値を返すので、返した値を書き換えても次の呼び出しは変わらない。
func TestDefinitionsFresh(t *testing.T) {
	a := builtin.Definitions()
	a[0].Edges[0].From.Fields[0] = "changed"
	a[0].Name = "changed"
	if b := builtin.Definitions(); b[0].Name == "changed" || b[0].Edges[0].From.Fields[0] == "changed" {
		t.Errorf("Definitions() shares values between calls: %+v", b[0])
	}
}

func TestLoad(t *testing.T) {
	yamlDef := `
rules:
  - name: r
    kind: goroutine
    require: {succeeded: "true"}
    sameComponent: true
    ordered: true
    edges:
      - {from: {probe: a, fields: [key, "$goroutine"]}, to: {probe: b, fields: [key], sep: "/"}, unlessNext: [c], unlessObserved: [d], latest: true}
      - from: {probe: a, fields: [g]}
        to: {probe: b, fields: [g]}
        next: true
        via: {field: owner, match: uid, to: {probe: b, fields: [key]}, lookup: [{probe: e, fields: [ns, name], sep: "/"}]}
    merge:
      add: [{probe: a, fields: [key]}]
      drain: [{probe: b, fields: [key]}]
`
	want := []builtin.Definition{{
		Name:          "r",
		Kind:          domain.KeyGoroutine,
		Require:       map[string]string{"succeeded": "true"},
		SameComponent: true,
		Ordered:       true,
		Edges: []builtin.Edge{
			{
				From:           builtin.Endpoint{Probe: "a", Fields: []string{"key", builtin.FieldGoroutine}},
				To:             builtin.Endpoint{Probe: "b", Fields: []string{"key"}, Sep: "/"},
				UnlessNext:     []domain.ProbeID{"c"},
				UnlessObserved: []domain.ProbeID{"d"},
				Latest:         true,
			},
			{
				From: builtin.Endpoint{Probe: "a", Fields: []string{"g"}},
				To:   builtin.Endpoint{Probe: "b", Fields: []string{"g"}},
				Next: true,
				Via: &builtin.Via{
					Field: "owner", Match: "uid",
					To:     builtin.Endpoint{Probe: "b", Fields: []string{"key"}},
					Lookup: []builtin.Endpoint{{Probe: "e", Fields: []string{"ns", "name"}, Sep: "/"}},
				},
			},
		},
		Merge: &builtin.Merge{
			Add:   []builtin.Endpoint{{Probe: "a", Fields: []string{"key"}}},
			Drain: []builtin.Endpoint{{Probe: "b", Fields: []string{"key"}}},
		},
	}}
	got, err := builtin.Load([]byte(yamlDef))
	if err != nil {
		t.Fatalf("Load() = %v", err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Load() = %+v, want %+v", got, want)
	}

	// JSON（protojson）でも読める。
	got, err = builtin.Load([]byte(`{"rules":[{"name":"r","kind":"uid","edges":[{"from":{"probe":"a","fields":["uid"]},"to":{"probe":"b","fields":["uid"]}}]}]}`))
	if err != nil || len(got) != 1 || got[0].Edges[0].To.Probe != "b" {
		t.Errorf("Load(json) = %+v, %v", got, err)
	}
}

func TestLoadRejects(t *testing.T) {
	cases := map[string]string{
		"unknown field":   "rules:\n  - name: r\n    kind: uid\n    unknown: 1\n",
		"wrong type":      "rules:\n  - name: r\n    ordered: yes-please\n",
		"not yaml":        "rules: [\n",
		"require not str": "rules:\n  - name: r\n    require: {succeeded: true}\n",
	}
	for name, in := range cases {
		if _, err := builtin.Load([]byte(in)); err == nil {
			t.Errorf("%s: Load() = nil error, want an error", name)
		}
	}
}
