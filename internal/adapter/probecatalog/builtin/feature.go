package builtin

import "github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"

// FeatureCandidates は、観測する箇所を置く候補を返す。1つでも置ければ使え、置けなかったものは足りない事実に出す。probes は、
// コンポーネントの観測する箇所の定義。その式が読む runtime.curg の項目（domain.GoroutineFacts）がバイナリになければ、記録は
// できるがその値を取り出さないので（domain.FitProbes）、これも足りない事実に出す。
func FeatureCandidates(probes []domain.Probe) domain.FeatureCandidates {
	wants := []domain.Condition{{Fact: domain.FactProbesUnplaced, Op: domain.OpAbsent}}
	for _, k := range domain.GoroutineFacts(probes) {
		wants = append(wants, domain.Condition{Fact: k, Op: domain.OpPresent})
	}
	return domain.FeatureCandidates{Feature: domain.FeatureProbes, Candidates: []domain.Candidate[domain.FeatureUse]{{
		ID:    "source-check",
		When:  []domain.Condition{{Fact: domain.FactProbesPlaced, Op: domain.OpPresent}},
		Value: domain.FeatureUse{Description: "参照先のソースにある関数と行にだけ付けます。", Wants: wants},
	}}}
}
