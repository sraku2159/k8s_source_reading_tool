package builtin

import (
	_ "embed"
	"fmt"

	"google.golang.org/protobuf/encoding/protojson"
	"sigs.k8s.io/yaml"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	catalogv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/catalog/v1"
)

// rulesYAML は、組み込みのルールの定義（api/catalog/v1/correlation.proto の CorrelationRuleSet を YAML で書いたもの）。
//
//go:embed rules.yaml
var rulesYAML []byte

// Definitions は組み込みのルールの定義を返す。呼ぶたびに新しい値を返す。組み込みの定義が読めないのはプログラムのバグ
// なので（テストで確かめる）、そのときは panic する。
func Definitions() []Definition {
	defs, err := Load(rulesYAML)
	if err != nil {
		panic(fmt.Sprintf("built-in correlation rules (rules.yaml): %v", err))
	}
	return defs
}

// Load は、CorrelationRuleSet を YAML か JSON（protojson）で書いたファイルの中身を、定義に直す。知らない項目があれば
// エラーを返す。定義の中身の確かめは New がする。
func Load(b []byte) ([]Definition, error) {
	j, err := yaml.YAMLToJSON(b)
	if err != nil {
		return nil, fmt.Errorf("correlation rules: parse yaml: %w", err)
	}
	var set catalogv1.CorrelationRuleSet
	if err := protojson.Unmarshal(j, &set); err != nil {
		return nil, fmt.Errorf("correlation rules: %w", err)
	}
	return fromProtoSet(&set), nil
}

// 以下は、生成した型から定義への変換。I/O を持たず、空のリストと map は nil にする（Go で書いていたときの定義と
// 同じ値にするため）。

func fromProtoSet(s *catalogv1.CorrelationRuleSet) []Definition {
	out := make([]Definition, 0, len(s.GetRules()))
	for _, r := range s.GetRules() {
		out = append(out, fromProtoRule(r))
	}
	return out
}

func fromProtoRule(r *catalogv1.CorrelationRule) Definition {
	d := Definition{
		Name:          r.GetName(),
		Kind:          domain.CorrelationKeyKind(r.GetKind()),
		SameComponent: r.GetSameComponent(),
		Ordered:       r.GetOrdered(),
	}
	for _, e := range r.GetEdges() {
		d.Edges = append(d.Edges, fromProtoEdge(e))
	}
	if len(r.GetRequire()) > 0 {
		d.Require = make(map[string]string, len(r.GetRequire()))
		for k, v := range r.GetRequire() {
			d.Require[k] = v
		}
	}
	if m := r.GetMerge(); m != nil {
		d.Merge = &Merge{Add: fromProtoEndpoints(m.GetAdd()), Drain: fromProtoEndpoints(m.GetDrain())}
	}
	return d
}

func fromProtoEdge(e *catalogv1.CorrelationEdge) Edge {
	out := Edge{
		From:           fromProtoEndpoint(e.GetFrom()),
		To:             fromProtoEndpoint(e.GetTo()),
		Next:           e.GetNext(),
		UnlessNext:     probeIDs(e.GetUnlessNext()),
		UnlessObserved: probeIDs(e.GetUnlessObserved()),
		Latest:         e.GetLatest(),
	}
	if v := e.GetVia(); v != nil {
		out.Via = &Via{
			Field:  v.GetField(),
			Match:  v.GetMatch(),
			Lookup: fromProtoEndpoints(v.GetLookup()),
			To:     fromProtoEndpoint(v.GetTo()),
		}
	}
	return out
}

func fromProtoEndpoints(es []*catalogv1.CorrelationEndpoint) []Endpoint {
	if len(es) == 0 {
		return nil
	}
	out := make([]Endpoint, 0, len(es))
	for _, e := range es {
		out = append(out, fromProtoEndpoint(e))
	}
	return out
}

func fromProtoEndpoint(e *catalogv1.CorrelationEndpoint) Endpoint {
	var fields []string
	if len(e.GetFields()) > 0 {
		fields = append(fields, e.GetFields()...)
	}
	return Endpoint{Probe: domain.ProbeID(e.GetProbe()), Fields: fields, Sep: e.GetSep()}
}

func probeIDs(ps []string) []domain.ProbeID {
	if len(ps) == 0 {
		return nil
	}
	out := make([]domain.ProbeID, 0, len(ps))
	for _, p := range ps {
		out = append(out, domain.ProbeID(p))
	}
	return out
}
