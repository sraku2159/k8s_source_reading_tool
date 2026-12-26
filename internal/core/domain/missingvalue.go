package domain

import (
	"go/ast"
	"go/parser"
	"slices"
	"strings"
)

// このファイルは、観測する箇所の式が読む今の goroutine（runtime.curg）の項目が、ビルドしたバイナリにあるかで、定義を
// 直す。runtime.g の項目は、ビルドに使った Go で変わる（parentGoid は Go 1.21 から）ので、Go のバージョンの番号ではなく、
// デバッグ情報の事実（FactDWARFField）で決める（docs/decisions/0036-dynamic-capabilities.md の「DWARF の読み方」）。

// goroutineType は、runtime.curg が指す構造体の型の、デバッグ情報での名前。
const goroutineType = "runtime.g"

// MissingValue は、観測する箇所は付けるが、読む項目がビルドしたバイナリにないので取り出さない値。
type MissingValue struct {
	Probe ProbeID
	// Name と Expr は、取り出さない値の名前と式（Extraction の Name と Expr）。
	Name, Expr string
	// Fact は、バイナリになかった事実（例: dwarf-field:runtime.g#parentGoid）。
	Fact FactKey
}

// GoroutineFacts は、probes の条件と取り出す式が読む runtime.curg の項目の事実の名前を、最初に出てきた順に、重ならない
// ように返す。解析できない式は飛ばす（式のエラーは Probe.ValidateExprs と追跡の実装が知らせる）。
func GoroutineFacts(probes []Probe) []FactKey {
	var out []FactKey
	add := func(expr string) {
		for _, k := range goroutineFacts(expr) {
			if !slices.Contains(out, k) {
				out = append(out, k)
			}
		}
	}
	for _, p := range probes {
		add(p.Condition)
		for _, x := range p.Extract {
			add(x.Expr)
		}
	}
	return out
}

// goroutineFacts は、式 expr が読む runtime.curg の項目の事実の名前を返す。
func goroutineFacts(expr string) []FactKey {
	if expr == "" {
		return nil
	}
	root, err := parser.ParseExpr(expr)
	if err != nil {
		return nil
	}
	var out []FactKey
	ast.Inspect(root, func(n ast.Node) bool {
		field, ok := n.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		curg, ok := field.X.(*ast.SelectorExpr)
		if !ok || curg.Sel.Name != "curg" {
			return true
		}
		if x, ok := curg.X.(*ast.Ident); ok && x.Name == "runtime" {
			out = append(out, NewFactKey(FactDWARFField, goroutineType+"#"+field.Sel.Name))
		}
		return true
	})
	return out
}

// FittedProbes は、FitProbes の結果。
type FittedProbes struct {
	// Probes は、記録に使う定義。取り出せない値は Extract から除いてある。
	Probes []Probe
	// Missing は、Probes の定義から除いた値。
	Missing []MissingValue
	// Unplaced は、条件が読む項目がないので使わない定義。条件を外すと、観測する処理が変わるため。
	Unplaced []UnplacedProbe
}

// FitProbes は、GoroutineFacts(probes) を調べた事実 f で「なかった」項目を読む式を、probes から除く。分からなかった事実は
// 「なかった」とみなさない。probes は書き換えない。
func FitProbes(probes []Probe, f Facts) FittedProbes {
	var out FittedProbes
	for _, p := range probes {
		if fact, ok := absentGoroutineFact(p.Condition, f); ok {
			_, subject := fact.Split()
			field := strings.TrimPrefix(subject, goroutineType+"#")
			out.Unplaced = append(out.Unplaced, UnplacedProbe{
				Probe: p, Point: p.Point(), Reason: UnplacedVariableMissing, Variables: []string{"runtime.curg." + field},
			})
			continue
		}
		var kept []Extraction
		for _, x := range p.Extract {
			if fact, ok := absentGoroutineFact(x.Expr, f); ok {
				out.Missing = append(out.Missing, MissingValue{Probe: p.ID, Name: x.Name, Expr: x.Expr, Fact: fact})
				continue
			}
			kept = append(kept, x)
		}
		p.Extract = kept
		out.Probes = append(out.Probes, p)
	}
	return out
}

// absentGoroutineFact は、式 expr が読む runtime.curg の項目のうち、f で「なかった」最初のものを返す。
func absentGoroutineFact(expr string, f Facts) (FactKey, bool) {
	for _, k := range goroutineFacts(expr) {
		if state, _ := f.State(k); state == FactAbsent {
			return k, true
		}
	}
	return "", false
}
