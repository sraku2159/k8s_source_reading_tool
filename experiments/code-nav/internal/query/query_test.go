package query

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestCompareReportsMissingAndExtra(t *testing.T) {
	q := Query{Want: []string{"a.go:1", "b.go:2", "c_test.go:3"}}
	got := []string{"a.go:1", "c_test.go:3", "d.go:4", "a.go:1"}
	r := q.Compare(got)
	if !reflect.DeepEqual(r.Missing, []string{"b.go:2"}) {
		t.Errorf("missing = %v", r.Missing)
	}
	if !reflect.DeepEqual(r.Extra, []string{"d.go:4"}) {
		t.Errorf("extra = %v", r.Extra)
	}
	if r.Found != 2 || r.Got != 3 {
		t.Errorf("found = %d, got = %d", r.Found, r.Got)
	}
}

func TestReachableFollowsViaToFollowUp(t *testing.T) {
	q := Query{Name: "callers", Want: []string{"c.go:508", "t.go:228"}, Via: []string{"c.go:152"}, FollowUp: "field-refs"}
	answers := []string{"c.go:152", "t.go:228"}
	cases := []struct {
		name    string
		answers []string
		results map[string][]string
		want    bool
	}{
		{"reached through the follow-up", answers, map[string][]string{"field-refs": {"c.go:152", "c.go:508"}}, true},
		{"follow-up does not reach", answers, map[string][]string{"field-refs": {"c.go:152"}}, false},
		{"via is not in the answers", []string{"t.go:228"}, map[string][]string{"field-refs": {"c.go:508"}}, false},
		{"follow-up has no result", answers, map[string][]string{}, false},
		{"all found without following", []string{"c.go:508", "t.go:228"}, nil, true},
	}
	for _, c := range cases {
		if got, why := Reachable(q, c.answers, c.results); got != c.want {
			t.Errorf("%s: got %v (%s)", c.name, got, why)
		}
	}
}

func TestLocRelativizesPathsUnderRoot(t *testing.T) {
	if got := Loc("/k/pkg/a.go", "/k", 9); got != "pkg/a.go:10" {
		t.Errorf("got %q", got)
	}
	if got := Loc("/goroot/src/fmt/print.go", "/k", 0); got != "/goroot/src/fmt/print.go:1" {
		t.Errorf("got %q", got)
	}
}

// 受入条件の問い合わせが、下調べで決めた期待する答えを持っていることを確かめる。
func TestQueriesFileCoversAcceptanceQueries(t *testing.T) {
	qs, err := Load(filepath.Join("..", "..", "queries.json"))
	if err != nil {
		t.Fatal(err)
	}
	kinds := map[string]bool{}
	for _, q := range qs {
		kinds[q.Kind] = true
		if len(q.Want) == 0 {
			t.Errorf("%s: no expected answer", q.Name)
		}
	}
	for _, k := range []string{KindDefinition, KindImplementation, KindReferences, KindIncomingCalls} {
		if !kinds[k] {
			t.Errorf("no query of kind %s", k)
		}
	}
	if _, err := os.Stat(filepath.Join("..", "..", "queries.json")); err != nil {
		t.Fatal(err)
	}
}
