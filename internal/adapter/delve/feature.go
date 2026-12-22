package delve

import (
	"fmt"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// FeatureCandidates は、使える機能の一覧に出す、Delve の候補を返す。delveFor と同じ表（delveVersions）から、バイナリを
// ビルドした Go のバージョンで選ぶ。
func FeatureCandidates() []domain.Candidate[domain.FeatureUse] {
	out := make([]domain.Candidate[domain.FeatureUse], len(delveVersions))
	for i, v := range delveVersions {
		out[i] = domain.Candidate[domain.FeatureUse]{
			ID: v.Version,
			When: []domain.Condition{
				{Fact: domain.FactGoVersion, Op: domain.OpGoAtLeast, Value: goMinorFloor(v.MinGo)},
				{Fact: domain.FactGoVersion, Op: domain.OpGoBelow, Value: goMinorFloor(v.MaxGo + 1)},
			},
			Value: domain.FeatureUse{Description: fmt.Sprintf("Delve %s を使います（Go 1.%d から 1.%d まで）。", v.Version, v.MinGo, v.MaxGo)},
		}
	}
	return out
}

// goMinorFloor は、domain.CompareGoVersions の順序で Go 1.<minor> の最初のものを返す。Go 1.20 以前の 1.N は最初の
// リリースを指し、リリース候補（1.NrcR）より新しいので、ベータ版の前の値にする。
func goMinorFloor(minor int) string {
	if minor < 21 {
		return fmt.Sprintf("1.%dbeta0", minor)
	}
	return fmt.Sprintf("1.%d", minor)
}
