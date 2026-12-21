package builtin

import (
	_ "embed"
	"errors"
	"fmt"

	"google.golang.org/protobuf/encoding/protojson"
	"sigs.k8s.io/yaml"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	catalogv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/catalog/v1"
)

// probesYAML は、組み込みの観測する箇所（api/catalog/v1/probe.proto の ProbeCatalog を YAML で書いたもの）。
//
//go:embed probes.yaml
var probesYAML []byte

// definitions は、ファイルから読んだ定義。probes は関数の入口と戻り、lines は関数の中の行で、どちらもファイルの順。
type definitions struct {
	probes []domain.Probe
	lines  []lineProbe
}

// builtinDefinitions は組み込みの定義を読む。読めないのはプログラムの誤りなので（テストで確かめる）、そのときは panic する。
func builtinDefinitions() definitions {
	d, err := load(probesYAML)
	if err != nil {
		panic(fmt.Sprintf("built-in probes (probes.yaml): %v", err))
	}
	return d
}

// load は、ProbeCatalog を YAML か JSON（protojson）で書いたファイルの中身を、定義に直す。知らない項目、ファイルや
// at のない anchor、分けられない関数の名前、anchor と戻りの両方を書いた定義は誤りにする。式と観測する位置の確かめは
// domain.Probe の ValidateExprs と ValidatePoint（port.ProbeCatalog の契約テスト）に任せる。
func load(b []byte) (definitions, error) {
	j, err := yaml.YAMLToJSON(b)
	if err != nil {
		return definitions{}, fmt.Errorf("probes: parse yaml: %w", err)
	}
	var c catalogv1.ProbeCatalog
	if err := protojson.Unmarshal(j, &c); err != nil {
		return definitions{}, fmt.Errorf("probes: %w", err)
	}
	return fromProto(&c)
}

// fromProto は、生成した型から定義への変換。I/O を持たない。
func fromProto(c *catalogv1.ProbeCatalog) (definitions, error) {
	var d definitions
	for _, p := range c.GetProbes() {
		probe := fromProtoProbe(p)
		if p.GetAnchor() == nil {
			d.probes = append(d.probes, probe)
			continue
		}
		l, err := fromProtoLine(probe, p.GetAnchor())
		if err != nil {
			return definitions{}, fmt.Errorf("probes: %q: %w", p.GetId(), err)
		}
		d.lines = append(d.lines, l)
	}
	return d, nil
}

// fromProtoLine は、anchor のある定義を lineProbe に直す。
func fromProtoLine(probe domain.Probe, a *catalogv1.LineAnchor) (lineProbe, error) {
	if probe.File == "" || probe.Return || a.GetAt() == "" {
		return lineProbe{}, errors.New("an anchor needs a file and its at, and cannot be combined with return")
	}
	recv, fn, ok := splitSymbol(probe.Function)
	if !ok {
		return lineProbe{}, fmt.Errorf("cannot split the function %q into its receiver and name", probe.Function)
	}
	return lineProbe{probe: probe, recv: recv, fn: fn, anchor: lineAnchor{At: a.GetAt(), Before: a.GetBefore()}}, nil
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
	}
	for _, x := range p.GetExtract() {
		out.Extract = append(out.Extract, domain.Extraction{Name: x.GetName(), Expr: x.GetExpr()})
	}
	return out
}
