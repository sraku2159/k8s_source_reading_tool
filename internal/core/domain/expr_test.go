package domain_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// exprCasesFile は、観測の式の文法（api/expr/v1/grammar.ebnf）の、言語によらない検査のデータ。
const exprCasesFile = "../../../api/expr/v1/cases.json"

type exprCase struct {
	Rule  string `json:"rule"`
	Input string `json:"input"`
	Valid bool   `json:"valid"`
	Note  string `json:"note"`
}

func readExprCases(t *testing.T) []exprCase {
	t.Helper()
	b, err := os.ReadFile(exprCasesFile)
	if err != nil {
		t.Fatalf("read %s: %v", exprCasesFile, err)
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	var f struct {
		Cases []exprCase `json:"cases"`
	}
	if err := dec.Decode(&f); err != nil {
		t.Fatalf("decode %s: %v", exprCasesFile, err)
	}
	if len(f.Cases) == 0 {
		t.Fatalf("%s has no cases", exprCasesFile)
	}
	return f.Cases
}

// Go の検査は、言語によらない検査のデータのとおりに式を受け付け、断る。断るときは ErrInvalidArgument を包む。
// 組み込みの観測箇所が使う書き方（docs/decisions/0008-probe-expressions.md の「組み込みの式の棚卸し」）も、
// このデータに入れてある。
func TestExprCases(t *testing.T) {
	validate := map[string]func(string) error{
		"condition":  domain.ValidateCondition,
		"extraction": domain.ValidateExtraction,
	}
	for i, c := range readExprCases(t) {
		t.Run(fmt.Sprintf("%d_%s", i, c.Rule), func(t *testing.T) {
			f, ok := validate[c.Rule]
			if !ok {
				t.Fatalf("case %d: unknown rule %q", i, c.Rule)
			}
			err := f(c.Input)
			switch {
			case c.Valid && err != nil:
				t.Errorf("%s(%q) = %v, want nil (%s)", c.Rule, c.Input, err, c.Note)
			case !c.Valid && !errors.Is(err, domain.ErrInvalidArgument):
				t.Errorf("%s(%q) = %v, want ErrInvalidArgument (%s)", c.Rule, c.Input, err, c.Note)
			}
		})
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
