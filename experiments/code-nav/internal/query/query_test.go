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
