package delve

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// FeatureCandidates は、使える機能の一覧に出す、Delve の候補を返す。delveFor と同じ表（versions）から、バイナリを
// ビルドした Go のバージョンで選ぶ。
func (d Definition) FeatureCandidates() []domain.Candidate[domain.FeatureUse] {
	out := make([]domain.Candidate[domain.FeatureUse], len(d.versions))
	for i, v := range d.versions {
		when := make([]domain.Condition, len(v.When))
		ranges := make([]string, len(v.When))
		for j, w := range v.When {
			when[j] = domain.Condition{Fact: w.Fact, Op: w.Op, Value: goMinorFloor(w.Value)}
			ranges[j] = goRange(w)
		}
		out[i] = domain.Candidate[domain.FeatureUse]{ID: v.ID, When: when, Value: domain.FeatureUse{
			Description: fmt.Sprintf("Delve %s を使います（追える Go は %s）。", v.ID, strings.Join(ranges, "、")),
		}}
	}
	return out
}

// goRange は、Go のバージョンの条件 w を文にする。
func goRange(w domain.Condition) string {
	if w.Op == domain.OpGoAtLeast {
		return w.Value + " 以上"
	}
	return w.Value + " より前"
}

// goMinorFloor は、domain.CompareGoVersions の順序で、Go のマイナーバージョン version（例: 1.20）の最初のものを返す。
// delveFor はマイナーバージョンだけを見るが、Go 1.20 以前の 1.N は最初のリリースを指し、リリース候補（1.NrcR）より新しいので、
// ベータ版の前の値にする。
func goMinorFloor(version string) string {
	const firstWithZeroPatch = 21 // Go 1.21 からは、1.N がリリース候補より前を指す
	if minor, err := strconv.Atoi(strings.TrimPrefix(version, "1.")); err == nil && minor < firstWithZeroPatch {
		return version + "beta0"
	}
	return version
}
