package kubernetes

import (
	"strings"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// BuildCandidates は、使える機能の一覧に出す、デバッグ用のビルドの候補を返す。Plan と同じ表（debugVariants）から作る。
func BuildCandidates() []domain.Candidate[domain.FeatureUse] {
	out := make([]domain.Candidate[domain.FeatureUse], len(debugVariants))
	for i, v := range debugVariants {
		quoted := make([]string, len(v.vars))
		for j, kv := range v.vars {
			quoted[j] = "'" + kv + "'"
		}
		vars := strings.Join(quoted, " ")
		out[i] = domain.Candidate[domain.FeatureUse]{
			ID:    "make " + vars,
			When:  []domain.Condition{{Fact: domain.NewFactKey(domain.FactFile, buildScript), Op: domain.OpContains, Value: v.marker}},
			Value: domain.FeatureUse{Description: "make に " + vars + " を渡して、デバッグ情報を残します。"},
		}
	}
	return out
}
