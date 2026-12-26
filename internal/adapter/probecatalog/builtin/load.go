package builtin

import (
	_ "embed"
	"errors"
	"fmt"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"sigs.k8s.io/yaml"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	catalogv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/catalog/v1"
)

// probesYAML は、組み込みの観測する箇所（api/catalog/v1/probe.proto の ProbeCatalog を YAML で書いたもの）。
//
//go:embed probes.yaml
var probesYAML []byte

// builtinDefinitions は組み込みの定義を読む。読めないのはプログラムのバグなので（テストで確かめる）、そのときは panic する。
func builtinDefinitions() []definition {
	d, err := load(probesYAML)
	if err != nil {
		panic(fmt.Sprintf("built-in probes (probes.yaml): %v", err))
	}
	return d
}

// load は、ProbeCatalog を YAML か JSON（protojson）で書いたファイルの中身を、ファイルの順の定義に直す。知らない項目、
// ファイルや at のない anchor、anchor のないファイル、分けられない関数の名前、anchor と戻りか generated の両方を書いた
// 定義、型か項目の名前のない requires、requires のない generated の定義の variants はエラーにする。variants の書き方も同じに確かめる。式と観測する位置の確かめは
// domain.Probe の ValidateExprs と ValidatePoint（port.ProbeCatalog の契約テスト）に任せる。
func load(b []byte) ([]definition, error) {
	j, err := yaml.YAMLToJSON(b)
	if err != nil {
		return nil, fmt.Errorf("probes: parse yaml: %w", err)
	}
	var c catalogv1.ProbeCatalog
	if err := protojson.Unmarshal(j, &c); err != nil {
		return nil, fmt.Errorf("probes: %w", err)
	}
	return fromProto(&c)
}

// fromProto は、生成した型から定義への変換。I/O を持たない。
func fromProto(c *catalogv1.ProbeCatalog) ([]definition, error) {
	out := make([]definition, 0, len(c.GetProbes()))
	for _, p := range c.GetProbes() {
		d, err := fromProtoDefinition(p)
		if err != nil {
			return nil, fmt.Errorf("probes: %q: %w", p.GetId(), err)
		}
		out = append(out, d)
	}
	return out, nil
}

// fromProtoDefinition は、1つの定義を、variants の書き方も含めて definition に直す。
func fromProtoDefinition(p *catalogv1.ProbeDefinition) (definition, error) {
	d, err := singleDefinition(p)
	if err != nil {
		return definition{}, err
	}
	if d.generated && len(d.requires) == 0 && len(p.GetVariants()) > 0 {
		return definition{}, errors.New("variants of a generated function need requires on the definition, which is otherwise always placed")
	}
	for i, v := range p.GetVariants() {
		alt, err := singleDefinition(applyVariant(p, v))
		if err != nil {
			return definition{}, fmt.Errorf("variant %d: %w", i+1, err)
		}
		if alt.point != d.point {
			return definition{}, fmt.Errorf("variant %d: observes the %s, not the %s of the definition", i+1, alt.point, d.point)
		}
		d.variants = append(d.variants, alt)
	}
	return d, nil
}

// applyVariant は、定義 p の項目を、v に書いた項目と入れ替えた定義を返す。p は書き換えない。
func applyVariant(p *catalogv1.ProbeDefinition, v *catalogv1.ProbeVariant) *catalogv1.ProbeDefinition {
	out := proto.CloneOf(p)
	out.Variants, out.Requires = nil, v.GetRequires()
	if v.GetFunction() != "" {
		out.Function = v.GetFunction()
	}
	if v.GetFile() != "" {
		out.File = v.GetFile()
	}
	if v.GetAnchor() != nil {
		out.Anchor = v.GetAnchor()
	}
	if v.Condition != nil {
		out.Condition = v.GetCondition()
	}
	if len(v.GetExtract()) > 0 {
		out.Extract = v.GetExtract()
	}
	return out
}

// singleDefinition は、定義の1つの書き方を definition に直す。variants は見ない。
func singleDefinition(p *catalogv1.ProbeDefinition) (definition, error) {
	probe := fromProtoProbe(p)
	pkg, recv, fn, ok := splitSymbol(probe.Function)
	if !ok {
		return definition{}, fmt.Errorf("cannot split the function %q into its package, receiver and name", probe.Function)
	}
	requires, err := fromProtoRequires(p.GetRequires())
	if err != nil {
		return definition{}, err
	}
	d := definition{probe: probe, point: domain.ProbeEntry, pkg: pkg, recv: recv, fn: fn, generated: p.GetGenerated(), requires: requires}
	if probe.Return {
		d.point = domain.ProbeReturn
	}
	a := p.GetAnchor()
	if a == nil {
		if probe.File != "" {
			return definition{}, errors.New("a file needs an anchor")
		}
		return d, nil
	}
	if probe.File == "" || probe.Return || a.GetAt() == "" || d.generated {
		return definition{}, errors.New("an anchor needs a file and its at, and cannot be combined with return or generated")
	}
	d.point = domain.ProbeLine
	d.anchor = lineAnchor{At: a.GetAt(), Before: a.GetBefore()}
	return d, nil
}

func fromProtoRequires(rs []*catalogv1.TypeRequirement) ([]requirement, error) {
	var out []requirement
	for _, r := range rs {
		pkg, recv, name, ok := splitSymbol(r.GetType())
		if !ok || recv != "" || r.GetField() == "" {
			return nil, fmt.Errorf("a requirement needs a type with its package and a field, got type %q and field %q", r.GetType(), r.GetField())
		}
		out = append(out, requirement{pkg: pkg, typ: name, field: r.GetField(), absent: r.GetAbsent()})
	}
	return out, nil
}

func fromProtoProbe(p *catalogv1.ProbeDefinition) domain.Probe {
	out := domain.Probe{
		ID:        domain.ProbeID(p.GetId()),
		Component: domain.ComponentName(p.GetComponent()),
		Function:  p.GetFunction(),
		File:      p.GetFile(),
		Return:    p.GetReturn(),
		// 詳しく記録する関数は利用者が UI で選ぶ（要件の「詳しく記録する関数を UI で指定できます」）。デフォルトはステップだけ。
		Detail:    domain.DetailStep,
		Condition: p.GetCondition(),
		StepKind:  p.GetStepKind(),
		// Description は、サブゴールの下書きの説明（docs/decisions/0023-goal-driven-reading.md）。
		Description: p.GetDescription(),
		CarryTo:     domain.ProbeID(p.GetCarryTo()),
	}
	for _, x := range p.GetExtract() {
		out.Extract = append(out.Extract, domain.Extraction{Name: x.GetName(), Expr: x.GetExpr()})
	}
	return out
}
