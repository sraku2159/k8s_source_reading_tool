package domain_test

import (
	"errors"
	"fmt"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// 組み込みの観測箇所が使う書き方（docs/decisions/0008-probe-expressions.md の「組み込みの式の棚卸し」）は
// どれも文法に収まる。
func TestValidateExtraction(t *testing.T) {
	valid := []string{
		"item",
		"pod.ObjectMeta.UID",
		"podInfo.PodInfo.Pod.ObjectMeta.ResourceVersion",
		"status.code",
		"pod.ObjectMeta.OwnerReferences[0].UID",
		"runtime.curg.parentGoid",
		"string(e.Kv.Key)",
		"string(r.Compare[0].Key)",
		"string(evs[i].Kv.Key)",
		"evs[i].Kv.ModRevision",
		"tw.beginRev+1",
		"tw.beginRev - 1 + n",
		"resp.(*etcdserverpb.TxnResponse).Header.Revision",
		"resp.(T).X",
		"len(r.Compare)",
		"a[b.c[0]].d",
		"42",
		`"literal"`,
	}
	for _, expr := range valid {
		if err := domain.ValidateExtraction(expr); err != nil {
			t.Errorf("ValidateExtraction(%q) = %v, want nil", expr, err)
		}
	}
	invalid := []string{
		"",
		"x == 1",
		"x && y",
		"f(x)",
		"x.String()",
		"len(x, y)",
		"len(f(x))",
		"string(x + 1)",
		`m["k"]`,
		"s[1:2]",
		"&x",
		"*p",
		"-x",
		"!x",
		"x * 2",
		"x / 2",
		"x % 2",
		"x << 1",
		"x | y",
		"(x + 1)",
		"x + (y)",
		"x[1.5]",
		"1.5",
		"'c'",
		"[]int{1}",
		"func() {}",
		"x.([]int)",
		"x.(a.b.C)",
		"nil.x",
		"len.x",
		"_",
		"x +",
		"x; y",
	}
	for _, expr := range invalid {
		err := domain.ValidateExtraction(expr)
		if !errors.Is(err, domain.ErrInvalidArgument) {
			t.Errorf("ValidateExtraction(%q) = %v, want ErrInvalidArgument", expr, err)
		}
	}
}

func TestValidateCondition(t *testing.T) {
	valid := []string{
		"",
		"len(r.Compare) > 0",
		"err == nil",
		"resp.Succeeded",
		"x != 1 && (y < 2 || z >= 3)",
		`name == "web-1"`,
		"a.b <= c.d - 1",
		"ok == true",
	}
	for _, expr := range valid {
		if err := domain.ValidateCondition(expr); err != nil {
			t.Errorf("ValidateCondition(%q) = %v, want nil", expr, err)
		}
	}
	invalid := []string{
		"f(x) == 1",
		"x == y == z",
		"!ok",
		"x = 1",
		"(x == 1",
		"x * 2 > 1",
		"m[\"k\"] != nil",
	}
	for _, expr := range invalid {
		err := domain.ValidateCondition(expr)
		if !errors.Is(err, domain.ErrInvalidArgument) {
			t.Errorf("ValidateCondition(%q) = %v, want ErrInvalidArgument", expr, err)
		}
	}
}

func TestProbeValidateExprs(t *testing.T) {
	ok := domain.Probe{
		ID: "p", Condition: "len(r.Compare) > 0",
		Extract: []domain.Extraction{{Name: "key", Expr: "string(r.Compare[0].Key)"}},
	}
	if err := ok.ValidateExprs(); err != nil {
		t.Fatalf("ValidateExprs() = %v, want nil", err)
	}
	if err := (domain.Probe{ID: "empty"}).ValidateExprs(); err != nil {
		t.Errorf("ValidateExprs() on a probe without expressions = %v, want nil", err)
	}
	many := make([]domain.Extraction, domain.MaxExtractions)
	for i := range many {
		many[i] = domain.Extraction{Name: fmt.Sprintf("v%d", i), Expr: "x"}
	}
	if err := (domain.Probe{ID: "max", Extract: many}).ValidateExprs(); err != nil {
		t.Errorf("ValidateExprs() with %d extractions = %v, want nil", len(many), err)
	}
	cases := map[string]domain.Probe{
		"bad condition":        {ID: "c", Condition: "f()"},
		"bad extraction":       {ID: "x", Extract: []domain.Extraction{{Name: "v", Expr: "x.f()"}}},
		"too many extractions": {ID: "n", Extract: append(many, domain.Extraction{Name: "extra", Expr: "x"})},
	}
	for name, p := range cases {
		if err := p.ValidateExprs(); !errors.Is(err, domain.ErrInvalidArgument) {
			t.Errorf("%s: ValidateExprs() = %v, want ErrInvalidArgument", name, err)
		}
	}
}
